package scheduler

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/awanservers/GoWanStream/internal/db"
	"github.com/awanservers/GoWanStream/internal/engine"
)

// ---------- clock palsu + engine stub ----------

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

type startCall struct {
	streamID   int64
	owner      string
	scheduleID int64
	warning    string
}

type stopCall struct {
	streamID int64
	reason   string
}

// stubEngine meniru kontrak engine asli yang dipakai scheduler:
// start membuat run terbuka (owner+schedule+warning tercatat),
// stop menutup run dihentikan+alasan, snapshot status+owner.
// Helper manual*/finish/fail meniru kejadian dari luar scheduler.
type stubEngine struct {
	db    *sql.DB
	clock *fakeClock

	mu       sync.Mutex
	status   map[int64]engine.Status
	owner    map[int64]string
	starts   []startCall
	stops    []stopCall
	startErr error
	// generation/runID meniru engine asli untuk stop kondisional:
	// tiap start/stop/restart menaikkan generasi, runID run terbuka
	// yang sedang jalan (0 = tidak ada).
	generation map[int64]int64
	runID      map[int64]int64
	scheduleID map[int64]*int64
	// beforeStop dipanggil sekali di awal StopWithReason/
	// StopIfCurrent (mu terpegang): meniru restart manual yang
	// selesai selagi perintah stop scheduler antre di belakangnya.
	beforeStop func(e *stubEngine)
}

func newStubEngine(database *sql.DB, clock *fakeClock) *stubEngine {
	return &stubEngine{
		db: database, clock: clock,
		status:     map[int64]engine.Status{},
		owner:      map[int64]string{},
		generation: map[int64]int64{},
		runID:      map[int64]int64{},
		scheduleID: map[int64]*int64{},
	}
}

func (e *stubEngine) insertRun(streamID int64, owner string,
	scheduleID *int64, warning string) int64 {
	var name string
	_ = e.db.QueryRow(`SELECT name FROM streams WHERE id = ?`,
		streamID).Scan(&name)
	var sched any
	if scheduleID != nil {
		sched = *scheduleID
	}
	res, err := e.db.Exec(`INSERT INTO runs
		(stream_id, stream_name, schedule_id, owner, started_at, warning)
		VALUES (?, ?, ?, ?, ?, ?)`,
		streamID, name, sched, owner,
		e.clock.now().UTC().Format(time.RFC3339), warning)
	if err != nil {
		panic(err)
	}
	id, _ := res.LastInsertId()
	e.runID[streamID] = id
	e.scheduleID[streamID] = scheduleID
	return id
}

func (e *stubEngine) closeRun(streamID int64, result, reason string) {
	if _, err := e.db.Exec(`UPDATE runs SET finished_at = ?,
		result = ?, error_message = ?
		WHERE stream_id = ? AND result IS NULL`,
		e.clock.now().UTC().Format(time.RFC3339), result, reason,
		streamID); err != nil {
		panic(err)
	}
	e.runID[streamID] = 0
	e.scheduleID[streamID] = nil
}

func (e *stubEngine) StartWithOptions(streamID int64,
	so engine.StartOptions) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.status[streamID].Active() {
		return engine.ErrAlreadyActive
	}
	if e.startErr != nil {
		return e.startErr
	}
	var schedID int64
	if so.ScheduleID != nil {
		schedID = *so.ScheduleID
	}
	e.starts = append(e.starts, startCall{
		streamID: streamID, owner: so.Owner,
		scheduleID: schedID, warning: so.Warning})
	e.generation[streamID]++
	e.insertRun(streamID, so.Owner, so.ScheduleID, so.Warning)
	e.status[streamID] = engine.StatusLive
	e.owner[streamID] = so.Owner
	return nil
}

func (e *stubEngine) StopWithReason(streamID int64, reason string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.beforeStop != nil {
		hook := e.beforeStop
		e.beforeStop = nil
		hook(e)
	}
	e.stops = append(e.stops, stopCall{streamID, reason})
	if e.status[streamID].Active() {
		e.generation[streamID]++
		e.closeRun(streamID, "dihentikan", reason)
	}
	e.status[streamID] = engine.StatusStopped
	return nil
}

// manualRestartLocked restart manual selagi mu terpegang (hook
// beforeStop): run lama tertutup, run manual baru jalan, generasi
// naik dua kali seperti engine asli.
func (e *stubEngine) manualRestartLocked(streamID int64) {
	e.generation[streamID]++
	e.closeRun(streamID, "dihentikan", "Restart manual")
	e.generation[streamID]++
	e.insertRun(streamID, engine.OwnerManual, nil, "")
	e.status[streamID] = engine.StatusLive
	e.owner[streamID] = engine.OwnerManual
}

// StopIfCurrent meniru engine asli: ekspektasi diperiksa saat
// perintah dieksekusi (sesudah hook beforeStop meniru restart
// manual yang selesai selagi stop antre).
func (e *stubEngine) StopIfCurrent(streamID int64, reason string,
	expect engine.StopExpectation) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.beforeStop != nil {
		hook := e.beforeStop
		e.beforeStop = nil
		hook(e)
	}
	if !e.status[streamID].Active() ||
		e.generation[streamID] != expect.Generation ||
		e.runID[streamID] != expect.RunID ||
		e.owner[streamID] != expect.Owner ||
		(expect.ScheduleID != nil &&
			(e.scheduleID[streamID] == nil ||
				*e.scheduleID[streamID] != *expect.ScheduleID)) {
		return engine.ErrRunChanged
	}
	e.stops = append(e.stops, stopCall{streamID, reason})
	e.generation[streamID]++
	e.closeRun(streamID, "dihentikan", reason)
	e.status[streamID] = engine.StatusStopped
	return nil
}

func (e *stubEngine) Snapshot(streamID int64) (engine.Snapshot, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.status[streamID]
	if st == "" {
		st = engine.StatusStopped
	}
	snap := engine.Snapshot{
		StreamID: streamID, Status: st, Owner: e.owner[streamID],
		Generation: e.generation[streamID],
	}
	if st.Active() {
		snap.RunID = e.runID[streamID]
		snap.ScheduleID = e.scheduleID[streamID]
	}
	return snap, nil
}

// Kejadian dari luar scheduler (halaman Live / engine sendiri).
func (e *stubEngine) manualStart(streamID int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.generation[streamID]++
	e.insertRun(streamID, engine.OwnerManual, nil, "")
	e.status[streamID] = engine.StatusLive
	e.owner[streamID] = engine.OwnerManual
}

func (e *stubEngine) manualStop(streamID int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.generation[streamID]++
	e.closeRun(streamID, "dihentikan", "Dihentikan manual")
	e.status[streamID] = engine.StatusStopped
}

func (e *stubEngine) finishNatural(streamID int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closeRun(streamID, "selesai", "")
	e.status[streamID] = engine.StatusStopped
}

func (e *stubEngine) fail(streamID int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closeRun(streamID, "gagal", "koneksi RTMP putus")
	e.status[streamID] = engine.StatusFailed
}

func (e *stubEngine) serverStop(streamID int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closeRun(streamID, "dihentikan", "Server berhenti")
	e.status[streamID] = engine.StatusStopped
}

// crashOpen server mati mendadak: proses hilang, run masih terbuka.
func (e *stubEngine) crashOpen(streamID int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.status[streamID] = engine.StatusStopped
	// Proses hilang; engine sesudah restart tidak punya run aktif,
	// walau baris runs-nya masih terbuka (zombie).
	e.runID[streamID] = 0
	e.scheduleID[streamID] = nil
}

func (e *stubEngine) startCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.starts)
}

func (e *stubEngine) stopCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.stops)
}

// ---------- lingkungan tes ----------

type testEnv struct {
	db       *sql.DB
	settings *db.Settings
	clock    *fakeClock
	engine   *stubEngine
	svc      *Service
	warnings map[int64][]string
	loc      *time.Location
}

// Senin 21 Des 2026, 08.00 WIB. (22 Des 2026 = Selasa.)
var seninPagi = time.Date(2026, 12, 21, 8, 0, 0, 0,
	time.FixedZone("WIB", 7*3600))

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	settings := db.NewSettings(database)
	if err := settings.SeedTimezone("Asia/Jakarta"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO assets (id, kind, name, path) VALUES (1, 'video', 'ambient.mp4', 'assets/video/ambient.mp4')`,
		`INSERT INTO destinations (id, name, rtmp_url) VALUES (1, 'YouTube', 'rtmp://127.0.0.1/live')`,
		`INSERT INTO streams (id, name, asset_id, destination_id) VALUES (1, 'Ambient', 1, 1)`,
		`INSERT INTO streams (id, name, asset_id, destination_id) VALUES (2, 'Lain', 1, 1)`,
	} {
		if _, err := database.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		t.Fatal(err)
	}
	e := &testEnv{
		db: database, settings: settings,
		clock: &fakeClock{t: seninPagi}, loc: loc,
		warnings: map[int64][]string{},
	}
	e.engine = newStubEngine(database, e.clock)
	e.svc = e.newService()
	return e
}

// newService service baru di atas DB+engine yang sama (simulasi
// restart server: penanda persisten harus cukup).
func (e *testEnv) newService() *Service {
	return New(e.db, e.settings, e.engine,
		func(streamID int64) ([]string, error) {
			return e.warnings[streamID], nil
		},
		Options{Now: e.clock.now})
}

func (e *testEnv) at(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, e.loc)
}

func (e *testEnv) createHarian(t *testing.T, streamID int64, clock string,
	durasi, days int) Schedule {
	t.Helper()
	sch, err := e.svc.Create(Input{
		StreamID: streamID, Kind: KindHarian, Clock: clock,
		DurationMinutes: durasi, Days: days, Enabled: true,
	})
	if err != nil {
		t.Fatalf("Create harian %s: %v", clock, err)
	}
	return sch
}

func (e *testEnv) get(t *testing.T, id int64) Schedule {
	t.Helper()
	sch, err := e.svc.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

type runInfo struct {
	result  string
	reason  string
	warning string
	owner   string
	schedID sql.NullInt64
}

func (e *testEnv) runs(t *testing.T) []runInfo {
	t.Helper()
	rows, err := e.db.Query(`SELECT COALESCE(result, ''),
		error_message, warning, owner, schedule_id
		FROM runs ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []runInfo
	for rows.Next() {
		var r runInfo
		if err := rows.Scan(&r.result, &r.reason, &r.warning,
			&r.owner, &r.schedID); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// ---------- NextRun ----------

func TestNextRunSekaliHarianPolaHariZona(t *testing.T) {
	jakarta, _ := time.LoadLocation("Asia/Jakarta")
	jayapura, _ := time.LoadLocation("Asia/Jayapura")
	newYork, _ := time.LoadLocation("America/New_York")

	sekali := Schedule{Kind: KindSekali,
		StartTime: "2026-12-25T12:00:00Z", DurationMinutes: 60, Days: 127}
	if got, ok := NextRun(sekali, seninPagi, jakarta); !ok ||
		!got.Equal(time.Date(2026, 12, 25, 19, 0, 0, 0, jakarta)) {
		t.Errorf("sekali NextRun = %v, %v; mau 25 Des 19.00 WIB", got, ok)
	}
	if _, ok := NextRun(sekali,
		time.Date(2026, 12, 25, 19, 0, 0, 0, jakarta), jakarta); ok {
		t.Error("sekali yang sudah tiba tidak boleh punya run berikutnya")
	}

	// Harian tiap hari 19.00: sebelum jam = hari ini, sesudah = besok.
	harian := Schedule{Kind: KindHarian, StartTime: "19:00",
		DurationMinutes: 60, Days: 127}
	got, ok := NextRun(harian, seninPagi, jakarta)
	if !ok || !got.Equal(time.Date(2026, 12, 21, 19, 0, 0, 0, jakarta)) {
		t.Errorf("harian sebelum jam = %v", got)
	}
	got, _ = NextRun(harian,
		time.Date(2026, 12, 21, 19, 0, 0, 0, jakarta), jakarta)
	if !got.Equal(time.Date(2026, 12, 22, 19, 0, 0, 0, jakarta)) {
		t.Errorf("harian tepat jam mulai = %v, mau besok", got)
	}
	// Zona beda offset: jam dinding sama, instant beda 2 jam.
	gotJ, _ := NextRun(harian, seninPagi, jakarta)
	gotP, _ := NextRun(harian, seninPagi, jayapura)
	if gotJ.UTC().Hour() != 12 || gotP.UTC().Hour() != 10 {
		t.Errorf("offset zona: Jakarta %v UTC, Jayapura %v UTC; mau 12 dan 10",
			gotJ.UTC(), gotP.UTC())
	}

	// Pola hari Sen+Rab+Jum: Jumat malam -> Senin berikutnya.
	senRabJum := Schedule{Kind: KindHarian, StartTime: "19:00",
		DurationMinutes: 60, Days: 1 | 4 | 16}
	got, _ = NextRun(senRabJum,
		time.Date(2026, 12, 25, 20, 0, 0, 0, jakarta), jakarta)
	if !got.Equal(time.Date(2026, 12, 28, 19, 0, 0, 0, jakarta)) {
		t.Errorf("pola Sen/Rab/Jum sesudah Jumat = %v, mau Senin 28", got)
	}
	// Lintas tengah malam: mulai 23.30 durasi 120, sesudah 23.45
	// run berikutnya besok 23.30 (jendela berjalan menyeberang hari).
	larut := Schedule{Kind: KindHarian, StartTime: "23:30",
		DurationMinutes: 120, Days: 127}
	got, _ = NextRun(larut,
		time.Date(2026, 12, 21, 23, 45, 0, 0, jakarta), jakarta)
	if !got.Equal(time.Date(2026, 12, 22, 23, 30, 0, 0, jakarta)) {
		t.Errorf("larut malam = %v", got)
	}
	// DST America/New_York: 8 Mar 2026 spring forward, 09.00 EDT
	// = 13.00 UTC (hari sebelumnya 09.00 EST = 14.00 UTC).
	pagi := Schedule{Kind: KindHarian, StartTime: "09:00",
		DurationMinutes: 60, Days: 127}
	got, _ = NextRun(pagi,
		time.Date(2026, 3, 7, 10, 0, 0, 0, newYork), newYork)
	if got.UTC().Hour() != 13 || got.Day() != 8 {
		t.Errorf("DST spring = %v (UTC %v), mau 8 Mar 09.00 EDT = 13.00 UTC",
			got, got.UTC())
	}
}

// ---------- validasi + tumpang tindih ----------

func TestValidasiDanTumpangTindih(t *testing.T) {
	e := newTestEnv(t)
	// Sekali sudah lewat, hari kosong, durasi harian kepanjangan.
	if _, err := e.svc.Create(Input{StreamID: 1, Kind: KindSekali,
		OnceAt: e.at(21, 7, 0), DurationMinutes: 60, Enabled: true}); err == nil ||
		!strings.Contains(err.Error(), "sudah lewat") {
		t.Errorf("sekali lewat: err = %v", err)
	}
	if _, err := e.svc.Create(Input{StreamID: 1, Kind: KindHarian,
		Clock: "19:00", DurationMinutes: 60, Days: 0, Enabled: true}); err == nil {
		t.Error("days 0 harus ditolak")
	}
	if _, err := e.svc.Create(Input{StreamID: 1, Kind: KindHarian,
		Clock: "19:00", DurationMinutes: 1441, Days: 127, Enabled: true}); err == nil {
		t.Error("durasi harian >1440 harus ditolak")
	}

	// Senin 23.00 durasi 120 menyeberang ke Selasa 01.00.
	senin := 1
	e.createHarian(t, 1, "23:00", 120, senin)
	// Selasa 00.30 menabrak ekor jendela Senin.
	_, err := e.svc.Create(Input{StreamID: 1, Kind: KindHarian,
		Clock: "00:30", DurationMinutes: 60, Days: 2, Enabled: true})
	if err == nil || !strings.Contains(err.Error(), "bertabrakan") ||
		!strings.Contains(err.Error(), "23.00") {
		t.Errorf("overlap lintas tengah malam: err = %v", err)
	}
	// Selasa 01.00 persis bersentuhan: boleh.
	e.createHarian(t, 1, "01:00", 60, 2)
	// Sekali yang menabrak jendela harian Senin ditolak.
	if _, err := e.svc.Create(Input{StreamID: 1, Kind: KindSekali,
		OnceAt: e.at(21, 23, 30), DurationMinutes: 30, Enabled: true}); err == nil {
		t.Error("sekali menabrak harian harus ditolak")
	}
	// Stream lain satu tujuan jam sama: ditolak menyebut lawannya.
	if _, err := e.svc.Create(Input{StreamID: 2, Kind: KindHarian,
		Clock: "23:30", DurationMinutes: 60, Days: senin,
		Enabled: true}); err == nil ||
		!strings.Contains(err.Error(), "Ambient") {
		t.Errorf("overlap satu tujuan stream lain: err = %v", err)
	}
	// Stream di tujuan berbeda jam sama: boleh.
	if _, err := e.db.Exec(`INSERT INTO destinations
		(id, name, rtmp_url) VALUES (2, 'Lain', 'rtmp://127.0.0.2/live')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO streams
		(id, name, asset_id, destination_id) VALUES (3, 'Beda', 1, 2)`); err != nil {
		t.Fatal(err)
	}
	e.createHarian(t, 3, "23:30", 60, senin)
	// Jadwal nonaktif tidak menghalangi; mengaktifkannya yang
	// bertabrakan ditolak.
	nonaktif, err := e.svc.Create(Input{StreamID: 1, Kind: KindHarian,
		Clock: "23:30", DurationMinutes: 60, Days: senin, Enabled: false})
	if err != nil {
		t.Fatalf("buat nonaktif bertabrakan: %v", err)
	}
	if err := e.svc.SetEnabled(nonaktif.ID, true); err == nil ||
		!strings.Contains(err.Error(), "bertabrakan") {
		t.Errorf("aktifkan bertabrakan: err = %v", err)
	}
	// Edit menjadi bertabrakan ditolak, jadwal lama utuh.
	list, err := e.svc.List()
	if err != nil {
		t.Fatal(err)
	}
	var selasaID int64
	for _, sch := range list {
		if sch.StartTime == "01:00" {
			selasaID = sch.ID
		}
	}
	if _, err := e.svc.Update(selasaID, Input{StreamID: 1,
		Kind: KindHarian, Clock: "00:30", DurationMinutes: 60,
		Days: 2, Enabled: true}); err == nil {
		t.Error("edit menjadi bertabrakan harus ditolak")
	}
	if got := e.get(t, selasaID); got.StartTime != "01:00" {
		t.Errorf("jadwal berubah padahal edit ditolak: %+v", got)
	}
}

// ---------- start + durasi habis ----------

func TestTickMulaiDanDurasiHabis(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 60, 127)
	if sch.NextRunAt == nil || !sch.NextRunAt.Equal(e.at(21, 19, 0)) {
		t.Fatalf("next_run = %v, mau Senin 19.00", sch.NextRunAt)
	}
	e.clock.set(e.at(21, 18, 59))
	e.svc.Tick()
	if e.engine.startCount() != 0 {
		t.Fatal("belum jamnya tapi sudah start")
	}
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatalf("start = %d, mau 1", e.engine.startCount())
	}
	call := e.engine.starts[0]
	if call.owner != engine.OwnerJadwal || call.scheduleID != sch.ID {
		t.Errorf("start call = %+v, mau owner jadwal id %d", call, sch.ID)
	}
	got := e.get(t, sch.ID)
	if got.WindowState != WindowBerjalan ||
		got.WindowEndAt == nil || !got.WindowEndAt.Equal(e.at(21, 20, 0)) ||
		got.NextRunAt == nil || !got.NextRunAt.Equal(e.at(22, 19, 0)) {
		t.Errorf("penanda jendela = %+v", got)
	}
	e.clock.set(e.at(21, 19, 59))
	e.svc.Tick()
	if e.engine.stopCount() != 0 {
		t.Fatal("durasi belum habis tapi sudah stop")
	}
	e.clock.set(e.at(21, 20, 0))
	e.svc.Tick()
	if e.engine.stopCount() != 1 ||
		e.engine.stops[0].reason != "Durasi jadwal selesai" {
		t.Fatalf("stop = %+v", e.engine.stops)
	}
	if got := e.get(t, sch.ID); got.WindowState != WindowSelesai {
		t.Errorf("window_state = %q, mau selesai", got.WindowState)
	}
	runs := e.runs(t)
	if len(runs) != 1 || runs[0].result != "dihentikan" ||
		runs[0].reason != "Durasi jadwal selesai" ||
		runs[0].owner != "jadwal" {
		t.Errorf("runs = %+v", runs)
	}
}

// ---------- keputusan §12 ----------

func TestStopManualMenangTahanRestart(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 120, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	e.engine.manualStop(1)
	e.clock.set(e.at(21, 19, 30))
	e.svc.Tick()
	if got := e.get(t, sch.ID); got.WindowState != WindowDihentikanManual {
		t.Fatalf("window_state = %q, mau dihentikan-manual", got.WindowState)
	}
	// Tick berikutnya + service baru (restart server) tetap tidak
	// menghidupkan lagi dalam jendela yang sama.
	e.clock.set(e.at(21, 20, 0))
	e.svc.Tick()
	e.newService().Tick()
	if e.engine.startCount() != 1 {
		t.Fatalf("start = %d, stop manual harus menang", e.engine.startCount())
	}
	// Run jadwal berikutnya jalan lagi seperti biasa.
	e.clock.set(e.at(22, 19, 0))
	e.svc.Tick()
	if e.engine.startCount() != 2 {
		t.Fatalf("start run berikutnya = %d, mau 2", e.engine.startCount())
	}
}

func TestStartManualSebelumJadwalDilewatiTercatat(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 60, 127)
	e.engine.manualStart(1)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	if e.engine.startCount() != 0 {
		t.Fatal("scheduler start padahal stream live manual")
	}
	got := e.get(t, sch.ID)
	if got.WindowState != WindowDilewati ||
		got.NextRunAt == nil || !got.NextRunAt.Equal(e.at(22, 19, 0)) {
		t.Errorf("penanda = %+v", got)
	}
	runs := e.runs(t)
	if len(runs) != 2 || runs[1].result != "dilewati" ||
		!strings.Contains(runs[1].reason, "live manual") ||
		runs[1].owner != "jadwal" {
		t.Errorf("runs = %+v, mau dilewati tercatat alasan manual", runs)
	}
	// Manual stop di tengah jendela: jadwal tidak menyusul start.
	e.engine.manualStop(1)
	e.clock.set(e.at(21, 19, 30))
	e.svc.Tick()
	if e.engine.startCount() != 0 {
		t.Fatal("jadwal menyusul start sesudah dilewati")
	}
}

func TestFailedDanSelesaiAlamiTidakStartUlang(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 120, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	e.engine.fail(1)
	e.clock.set(e.at(21, 19, 30))
	e.svc.Tick()
	if got := e.get(t, sch.ID); got.WindowState != WindowGagal {
		t.Fatalf("window_state = %q, mau gagal", got.WindowState)
	}
	e.clock.set(e.at(21, 20, 0))
	e.svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatal("failed di-start ulang scheduler")
	}
	// Hari berikutnya: isi habis alami = jadwal selesai, tidak
	// start lagi dalam jendela (tidak memaksa loop).
	e.clock.set(e.at(22, 19, 0))
	e.svc.Tick()
	if e.engine.startCount() != 2 {
		t.Fatalf("start hari berikutnya = %d", e.engine.startCount())
	}
	e.engine.finishNatural(1)
	e.clock.set(e.at(22, 19, 20))
	e.svc.Tick()
	if got := e.get(t, sch.ID); got.WindowState != WindowSelesai {
		t.Fatalf("window_state = %q, mau selesai", got.WindowState)
	}
	e.clock.set(e.at(22, 20, 0))
	e.svc.Tick()
	if e.engine.startCount() != 2 {
		t.Fatal("selesai alami di-start lagi dalam jendela")
	}
}

func TestTerlewatSepuluhMenit(t *testing.T) {
	// ≤10 menit: mulai sisa durasi, berhenti di akhir jendela asal.
	e := newTestEnv(t)
	sch, err := e.svc.Create(Input{StreamID: 1, Kind: KindSekali,
		OnceAt: e.at(21, 19, 0), DurationMinutes: 60, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	e.clock.set(e.at(21, 19, 9))
	e.svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatal("terlewat 9 menit harus mulai sisa durasi")
	}
	if got := e.get(t, sch.ID); got.WindowEndAt == nil ||
		!got.WindowEndAt.Equal(e.at(21, 20, 0)) || got.NextRunAt != nil {
		t.Errorf("penanda sekali = %+v", got)
	}
	e.clock.set(e.at(21, 20, 0))
	e.svc.Tick()
	if e.engine.stopCount() != 1 {
		t.Fatal("sisa durasi harus berhenti di akhir jendela asal")
	}

	// >10 menit: dilewati tercatat, tidak zombie.
	e2 := newTestEnv(t)
	sch2, err := e2.svc.Create(Input{StreamID: 1, Kind: KindSekali,
		OnceAt: e2.at(21, 19, 0), DurationMinutes: 60, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	e2.clock.set(e2.at(21, 19, 11))
	e2.svc.Tick()
	if e2.engine.startCount() != 0 {
		t.Fatal("terlewat 11 menit tidak boleh start")
	}
	if got := e2.get(t, sch2.ID); got.WindowState != WindowDilewati {
		t.Errorf("window_state = %q, mau dilewati", got.WindowState)
	}
	runs := e2.runs(t)
	if len(runs) != 1 || runs[0].result != "dilewati" ||
		!strings.Contains(runs[0].reason, "terlewat") {
		t.Errorf("runs = %+v", runs)
	}
	e2.clock.set(e2.at(21, 19, 30))
	e2.svc.Tick()
	if e2.engine.startCount() != 0 {
		t.Fatal("jadwal dilewati jadi zombie")
	}
}

func TestOccurrenceTerlewatBerurutanTercatat(t *testing.T) {
	e := newTestEnv(t)
	e.createHarian(t, 1, "09:00", 30, 127)
	// Server mati Senin-Rabu, nyala Kamis 09.05: tiga occurrence
	// dilewati tercatat sendiri-sendiri, Kamis mulai sisa durasi.
	e.clock.set(e.at(24, 9, 5))
	e.svc.Tick()
	runs := e.runs(t)
	dilewati := 0
	for _, r := range runs {
		if r.result == "dilewati" {
			dilewati++
		}
	}
	if dilewati != 3 {
		t.Errorf("dilewati = %d, mau 3 (Sen/Sel/Rab); runs %+v", dilewati, runs)
	}
	if e.engine.startCount() != 1 {
		t.Errorf("start Kamis = %d, mau 1", e.engine.startCount())
	}
}

func TestNonaktifHapusSaatLive(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 120, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	if err := e.svc.SetEnabled(sch.ID, false); err != nil {
		t.Fatal(err)
	}
	if e.engine.stopCount() != 1 ||
		e.engine.stops[0].reason != "Jadwal dinonaktifkan" {
		t.Fatalf("stop nonaktif = %+v", e.engine.stops)
	}
	got := e.get(t, sch.ID)
	if got.Enabled || got.NextRunAt != nil ||
		got.WindowState != WindowSelesai {
		t.Errorf("sesudah nonaktif = %+v", got)
	}
	// Aktif lagi malam yang sama: occurrence hari ini tidak
	// dijalankan susulan, run berikutnya besok.
	e.clock.set(e.at(21, 20, 0))
	if err := e.svc.SetEnabled(sch.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := e.get(t, sch.ID); got.NextRunAt == nil ||
		!got.NextRunAt.Equal(e.at(22, 19, 0)) {
		t.Errorf("next sesudah aktif lagi = %v, mau besok 19.00", got.NextRunAt)
	}
	e.svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatal("occurrence lewat dijalankan susulan sesudah aktif lagi")
	}
	// Hapus saat live menghentikan stream; riwayat tetap ada.
	e.clock.set(e.at(22, 19, 0))
	e.svc.Tick()
	if e.engine.startCount() != 2 {
		t.Fatalf("start = %d", e.engine.startCount())
	}
	if err := e.svc.Delete(sch.ID); err != nil {
		t.Fatal(err)
	}
	if e.engine.stopCount() != 2 ||
		e.engine.stops[1].reason != "Jadwal dihapus" {
		t.Fatalf("stop hapus = %+v", e.engine.stops)
	}
	if _, err := e.svc.Get(sch.ID); err == nil {
		t.Error("jadwal harus sudah terhapus")
	}
	runs := e.runs(t)
	if len(runs) != 2 {
		t.Fatalf("riwayat hilang sesudah jadwal dihapus: %+v", runs)
	}
	for _, r := range runs {
		if r.schedID.Valid {
			t.Errorf("runs.schedule_id harus NULL sesudah jadwal dihapus: %+v", r)
		}
	}
}

func TestEditSaatLiveBerlakuRunBerikutnya(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 60, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	// Edit durasi jadi 10 menit + pindah stream saat live.
	e.clock.set(e.at(21, 19, 5))
	updated, err := e.svc.Update(sch.ID, Input{
		StreamID: 2, Kind: KindHarian, Clock: "19:00",
		DurationMinutes: 10, Days: 127, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.WindowEndAt == nil ||
		!updated.WindowEndAt.Equal(e.at(21, 20, 0)) ||
		updated.WindowStreamID != 1 {
		t.Errorf("jendela berjalan berubah karena edit: %+v", updated)
	}
	// 19.30 (lewat durasi baru) stream lama tetap live.
	e.clock.set(e.at(21, 19, 30))
	e.svc.Tick()
	if e.engine.stopCount() != 0 {
		t.Fatal("edit durasi memotong jendela yang sedang berjalan")
	}
	// 20.00 akhir jendela asal: stream lama dihentikan.
	e.clock.set(e.at(21, 20, 0))
	e.svc.Tick()
	if e.engine.stopCount() != 1 || e.engine.stops[0].streamID != 1 {
		t.Fatalf("stop akhir jendela = %+v, mau stream 1", e.engine.stops)
	}
	// Run berikutnya: stream baru, durasi baru 10 menit.
	e.clock.set(e.at(22, 19, 0))
	e.svc.Tick()
	if e.engine.startCount() != 2 || e.engine.starts[1].streamID != 2 {
		t.Fatalf("start run berikutnya = %+v, mau stream 2", e.engine.starts)
	}
	e.clock.set(e.at(22, 19, 10))
	e.svc.Tick()
	if e.engine.stopCount() != 2 || e.engine.stops[1].streamID != 2 {
		t.Fatalf("stop durasi baru = %+v", e.engine.stops)
	}
}

func TestPeringatanTercatatTanpaKonfirmasi(t *testing.T) {
	e := newTestEnv(t)
	e.warnings[1] = []string{"“ambient.mp4” BELUM READY: GOP 4 detik."}
	e.createHarian(t, 1, "19:00", 60, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatal("jadwal berisiko harus tetap start tanpa konfirmasi manual")
	}
	runs := e.runs(t)
	if len(runs) != 1 || !strings.Contains(runs[0].warning, "BELUM READY") {
		t.Errorf("peringatan tidak tercatat di run: %+v", runs)
	}
}

func TestResumeSesudahRestartServer(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 120, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	// Server restart bersih di tengah jendela.
	e.engine.serverStop(1)
	e.clock.set(e.at(21, 19, 40))
	e.newService().Tick()
	if e.engine.startCount() != 2 {
		t.Fatalf("resume start = %d, mau 2", e.engine.startCount())
	}
	if got := e.get(t, sch.ID); got.WindowState != WindowBerjalan ||
		got.WindowEndAt == nil || !got.WindowEndAt.Equal(e.at(21, 21, 0)) {
		t.Errorf("penanda sesudah resume = %+v", got)
	}
	// Crash mendadak (run masih terbuka): run basi ditutup jujur,
	// lalu resume lagi.
	e.engine.crashOpen(1)
	e.clock.set(e.at(21, 20, 0))
	e.newService().Tick()
	if e.engine.startCount() != 3 {
		t.Fatalf("resume crash start = %d, mau 3", e.engine.startCount())
	}
	runs := e.runs(t)
	if len(runs) != 3 || runs[1].result != "dihentikan" ||
		runs[1].reason != "Server berhenti" {
		t.Errorf("run basi tidak ditutup jujur: %+v", runs)
	}
	// Durasi tetap habis di akhir jendela asal.
	e.clock.set(e.at(21, 21, 0))
	e.svc.Tick()
	if e.engine.stopCount() != 1 {
		t.Fatalf("stop akhir jendela sesudah resume = %+v", e.engine.stops)
	}
}

func TestStartGagalBentrokDilewatiTidakDiulang(t *testing.T) {
	e := newTestEnv(t)
	e.engine.startErr = fmt.Errorf(
		"%w: tujuan “YouTube” sedang dipakai stream “Lain”. Stop stream itu dulu atau pilih tujuan lain",
		engine.ErrDestinationBusy)
	sch := e.createHarian(t, 1, "19:00", 60, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	if got := e.get(t, sch.ID); got.WindowState != WindowDilewati {
		t.Fatalf("window_state = %q, mau dilewati", got.WindowState)
	}
	runs := e.runs(t)
	if len(runs) != 1 || runs[0].result != "dilewati" ||
		!strings.Contains(runs[0].reason, "tujuan “YouTube”") {
		t.Errorf("runs = %+v", runs)
	}
	e.engine.startErr = nil
	e.clock.set(e.at(21, 19, 15))
	e.svc.Tick()
	if e.engine.startCount() != 0 {
		t.Fatal("start gagal dicoba ulang dalam jendela yang sama")
	}
}

func TestAmbilAlihManualTengahJendela(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 60, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	// User restart manual: run jadwal tertutup, run manual jalan.
	e.engine.mu.Lock()
	e.engine.closeRun(1, "dihentikan", "Restart manual")
	e.engine.insertRun(1, engine.OwnerManual, nil, "")
	e.engine.owner[1] = engine.OwnerManual
	e.engine.mu.Unlock()
	e.clock.set(e.at(21, 19, 30))
	e.svc.Tick()
	if got := e.get(t, sch.ID); got.WindowState != WindowDihentikanManual {
		t.Fatalf("window_state = %q, mau dihentikan-manual", got.WindowState)
	}
	// Durasi jadwal habis: siaran manual TIDAK dihentikan scheduler.
	e.clock.set(e.at(21, 20, 0))
	e.svc.Tick()
	if e.engine.stopCount() != 0 {
		t.Fatal("scheduler menghentikan siaran manual")
	}
}

func TestStartStopGoroutine(t *testing.T) {
	e := newTestEnv(t)
	e.clock.set(e.at(21, 7, 59))
	e.createHarian(t, 1, "08:00", 60, 127)
	e.clock.set(e.at(21, 8, 0)) // jatuh tempo tepat sekarang
	svc := New(e.db, e.settings, e.engine, nil,
		Options{Now: e.clock.now, TickInterval: 10 * time.Millisecond})
	svc.Start()
	svc.Start() // idempoten
	deadline := time.Now().Add(2 * time.Second)
	for e.engine.startCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if e.engine.startCount() != 1 {
		t.Fatalf("goroutine scheduler start = %d, mau 1", e.engine.startCount())
	}
	svc.Stop()
	svc.Stop() // idempoten, tidak menggantung
}

func TestHarian24JamBersentuhanDanEditSekaliLive(t *testing.T) {
	e := newTestEnv(t)
	e.createHarian(t, 1, "19:00", 1440, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	// Akhir jendela = awal jendela berikutnya: stop lalu start lagi
	// dalam tick yang sama, tanpa celah dan tanpa tabrakan.
	e.clock.set(e.at(22, 19, 0))
	e.svc.Tick()
	if e.engine.stopCount() != 1 || e.engine.startCount() != 2 {
		t.Fatalf("24 jam bersentuhan: stop=%d start=%d, mau 1/2",
			e.engine.stopCount(), e.engine.startCount())
	}

	e2 := newTestEnv(t)
	sch, err := e2.svc.Create(Input{StreamID: 1, Kind: KindSekali,
		OnceAt: e2.at(21, 19, 0), DurationMinutes: 120, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	e2.clock.set(e2.at(21, 19, 0))
	e2.svc.Tick()
	// Edit durasi saat live dengan tanggal+jam asal yang sudah
	// lewat: boleh dipertahankan, jendela berjalan tidak berubah.
	e2.clock.set(e2.at(21, 19, 30))
	updated, err := e2.svc.Update(sch.ID, Input{
		StreamID: 1, Kind: KindSekali, OnceAt: e2.at(21, 19, 0),
		DurationMinutes: 30, Enabled: true,
	})
	if err != nil {
		t.Fatalf("edit sekali live: %v", err)
	}
	if updated.WindowEndAt == nil ||
		!updated.WindowEndAt.Equal(e2.at(21, 21, 0)) ||
		updated.NextRunAt != nil {
		t.Errorf("jendela sekali berubah: %+v", updated)
	}
}
