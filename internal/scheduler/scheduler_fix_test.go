package scheduler

// Tes regresi fixer Task 8: 5 mayor reviewer + minor murah.
// Tiap tes di sini terbukti gagal pada kode sebelum fix.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/awanservers/GoWanStream/internal/db"
	"github.com/awanservers/GoWanStream/internal/engine"
)

// Mayor 1: stop durasi habis yang antre di belakang restart manual
// (ffmpeg lama sedang dibunuh, run lama masih terbuka saat scheduler
// mengecek) tidak boleh membunuh run manual baru. Stop manual menang.
func TestStopDurasiTidakMembunuhRestartManualBalapan(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 60, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	// Durasi habis; selagi stop scheduler antre, restart manual
	// selesai dan run manual baru sudah live.
	e.engine.beforeStop = func(st *stubEngine) {
		st.manualRestartLocked(1)
	}
	e.clock.set(e.at(21, 20, 0))
	e.svc.Tick()
	snap, _ := e.engine.Snapshot(1)
	if !snap.Status.Active() || snap.Owner != engine.OwnerManual {
		t.Fatalf("run manual ikut mati oleh stop durasi: %+v", snap)
	}
	runs := e.runs(t)
	if len(runs) != 2 || runs[0].result != "dihentikan" ||
		runs[0].reason != "Restart manual" || runs[1].result != "" ||
		runs[1].owner != "manual" {
		t.Errorf("runs = %+v, mau run manual tetap terbuka", runs)
	}
	if got := e.get(t, sch.ID); got.WindowState != WindowDihentikanManual {
		t.Errorf("window_state = %q, mau dihentikan-manual", got.WindowState)
	}
}

// Mayor 1 varian nonaktif + hapus: perintah stop-nya sama-sama
// kondisional, run manual hasil restart balapan tidak dibunuh.
func TestNonaktifHapusTidakMembunuhRestartManualBalapan(t *testing.T) {
	for _, mode := range []string{"nonaktif", "hapus"} {
		e := newTestEnv(t)
		sch := e.createHarian(t, 1, "19:00", 120, 127)
		e.clock.set(e.at(21, 19, 0))
		e.svc.Tick()
		e.engine.beforeStop = func(st *stubEngine) {
			st.manualRestartLocked(1)
		}
		e.clock.set(e.at(21, 19, 30))
		var err error
		if mode == "nonaktif" {
			err = e.svc.SetEnabled(sch.ID, false)
		} else {
			err = e.svc.Delete(sch.ID)
		}
		if err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		snap, _ := e.engine.Snapshot(1)
		if !snap.Status.Active() || snap.Owner != engine.OwnerManual {
			t.Errorf("%s membunuh run manual balapan: %+v", mode, snap)
		}
		runs := e.runs(t)
		if len(runs) != 2 || runs[1].result != "" {
			t.Errorf("%s: runs = %+v, mau run manual terbuka", mode, runs)
		}
		if mode == "nonaktif" {
			if got := e.get(t, sch.ID); got.Enabled {
				t.Error("jadwal harus tetap jadi nonaktif")
			}
		}
	}
}

// Mayor 2: harian 00.00 durasi 1440 di America/New_York melewati
// spring-forward 8 Mar 2026. Jendela 8 Mar 00.00 EST berakhir
// 9 Mar 01.00 EDT; occurrence 9 Mar 00.00 EDT jatuh di dalam
// jendela sendiri. Perilaku 24/7: jendela diperpanjang tanpa celah
// dan tanpa restart (occurrence berikutnya menyatu), bukan
// dilewati lalu mati ~23 jam.
func TestHarian24JamDSTSpringForwardTidakMati(t *testing.T) {
	e := newTestEnv(t)
	if err := e.settings.SetTimezone("America/New_York"); err != nil {
		t.Fatal(err)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	e.loc = ny
	// 7 Mar 2026 12.00 EST: buat jadwal 00.00 + 1440.
	e.clock.set(time.Date(2026, 3, 7, 12, 0, 0, 0, ny))
	sch := e.createHarian(t, 1, "00:00", 1440, 127)
	// 8 Mar 00.00 EST mulai; akhir jendela 9 Mar 01.00 EDT.
	e.clock.set(time.Date(2026, 3, 8, 0, 0, 0, 0, ny))
	e.svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatalf("start 8 Mar = %d, mau 1", e.engine.startCount())
	}
	got := e.get(t, sch.ID)
	if got.WindowEndAt == nil ||
		!got.WindowEndAt.Equal(time.Date(2026, 3, 9, 1, 0, 0, 0, ny)) {
		t.Fatalf("akhir jendela 8 Mar = %v, mau 9 Mar 01.00 EDT", got.WindowEndAt)
	}
	// 9 Mar 00.00 EDT occurrence berikutnya jatuh di dalam jendela:
	// perpanjang tanpa celah/restart sampai 10 Mar 00.00 EDT.
	e.clock.set(time.Date(2026, 3, 9, 0, 0, 0, 0, ny))
	e.svc.Tick()
	e.clock.set(time.Date(2026, 3, 9, 1, 0, 0, 0, ny))
	e.svc.Tick()
	if e.engine.stopCount() != 0 || e.engine.startCount() != 1 {
		t.Fatalf("spring-forward: stop=%d start=%d, mau 0/1 (tanpa celah)",
			e.engine.stopCount(), e.engine.startCount())
	}
	got = e.get(t, sch.ID)
	if got.WindowState != WindowBerjalan || got.WindowEndAt == nil ||
		!got.WindowEndAt.Equal(time.Date(2026, 3, 10, 0, 0, 0, 0, ny)) ||
		got.NextRunAt == nil ||
		!got.NextRunAt.Equal(time.Date(2026, 3, 10, 0, 0, 0, 0, ny)) {
		t.Errorf("jendela sesudah perpanjangan = %+v", got)
	}
	for _, r := range e.runs(t) {
		if r.result == "dilewati" {
			t.Errorf("occurrence DST tidak boleh dilewati: %+v", e.runs(t))
		}
	}
	// 10 Mar 00.00 EDT: jendela berakhir bersentuhan occurrence
	// berikutnya, stop+start tick sama seperti 24 jam biasa.
	e.clock.set(time.Date(2026, 3, 10, 0, 0, 0, 0, ny))
	e.svc.Tick()
	if e.engine.stopCount() != 1 || e.engine.startCount() != 2 {
		t.Errorf("10 Mar: stop=%d start=%d, mau 1/2",
			e.engine.stopCount(), e.engine.startCount())
	}
}

// Mayor 2 varian restart server: crash sebelum occurrence di dalam
// jendela, server nyala lagi sesudah occurrence itu tapi masih
// dalam jendela gabungan: resume sisa jendela gabungan, bukan
// dilewati. Stop manual sebelum occurrence: occurrence berikutnya
// tetap mulai normal (tidak ikut tertelan perpanjangan).
func TestHarian24JamDSTResumeDanStopManual(t *testing.T) {
	setup := func(t *testing.T) (*testEnv, Schedule, *time.Location) {
		e := newTestEnv(t)
		if err := e.settings.SetTimezone("America/New_York"); err != nil {
			t.Fatal(err)
		}
		ny, _ := time.LoadLocation("America/New_York")
		e.loc = ny
		e.clock.set(time.Date(2026, 3, 7, 12, 0, 0, 0, ny))
		sch := e.createHarian(t, 1, "00:00", 1440, 127)
		e.clock.set(time.Date(2026, 3, 8, 0, 0, 0, 0, ny))
		e.svc.Tick()
		return e, sch, ny
	}

	e, sch, ny := setup(t)
	e.engine.serverStop(1) // server berhenti 8 Mar malam
	e.clock.set(time.Date(2026, 3, 9, 0, 30, 0, 0, ny))
	e.newService().Tick()
	if e.engine.startCount() != 2 {
		t.Fatalf("resume DST start = %d, mau 2", e.engine.startCount())
	}
	if got := e.get(t, sch.ID); got.WindowEndAt == nil ||
		!got.WindowEndAt.Equal(time.Date(2026, 3, 10, 0, 0, 0, 0, ny)) {
		t.Errorf("akhir jendela resume DST = %v, mau 10 Mar 00.00 EDT",
			got.WindowEndAt)
	}

	e2, _, ny2 := setup(t)
	e2.engine.manualStop(1)
	e2.clock.set(time.Date(2026, 3, 8, 23, 0, 0, 0, ny2))
	e2.svc.Tick() // tandai dihentikan-manual
	e2.clock.set(time.Date(2026, 3, 9, 0, 0, 0, 0, ny2))
	e2.svc.Tick() // occurrence berikutnya mulai normal
	if e2.engine.startCount() != 2 {
		t.Errorf("occurrence sesudah stop manual start = %d, mau 2",
			e2.engine.startCount())
	}
}

// Mayor 3: crash (run terbuka) + server nyala sesudah jendela
// habis: run ditutup jujur dihentikan/"Server berhenti", tidak
// zombie result NULL di riwayat.
func TestCrashRestartLewatJendelaRunDitutupJujur(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 60, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	e.engine.crashOpen(1)
	// Server baru nyala besok pagi, jendela sudah lama habis.
	e.clock.set(e.at(22, 8, 0))
	e.newService().Tick()
	runs := e.runs(t)
	if len(runs) != 1 || runs[0].result != "dihentikan" ||
		runs[0].reason != "Server berhenti" {
		t.Fatalf("run zombie tidak ditutup jujur: %+v", runs)
	}
	if got := e.get(t, sch.ID); got.WindowState != WindowSelesai ||
		got.NextRunAt == nil || !got.NextRunAt.Equal(e.at(22, 19, 0)) {
		t.Errorf("penanda sesudah jendela crash = %+v", got)
	}
	// Tick lagi tidak menghidupkan/mencatat apa pun.
	e.svc.Tick()
	if e.engine.startCount() != 1 || len(e.runs(t)) != 1 {
		t.Error("tick sesudah penutupan zombie tidak boleh berbuat apa-apa")
	}
}

// Mayor 3 varian stream pemilik jendela terhapus: jadwal diedit
// pindah stream saat live, stream lama (pemilik jendela) dihapus,
// crash, tick sesudah jendela: run tetap ditutup jujur.
func TestStreamPemilikJendelaTerhapusRunDitutupJujur(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 60, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	e.clock.set(e.at(21, 19, 5))
	if _, err := e.svc.Update(sch.ID, Input{
		StreamID: 2, Kind: KindHarian, Clock: "19:00",
		DurationMinutes: 60, Days: 127, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	e.engine.crashOpen(1)
	if _, err := e.db.Exec(`DELETE FROM streams WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	e.clock.set(e.at(21, 20, 30)) // jendela habis
	e.newService().Tick()
	runs := e.runs(t)
	if len(runs) != 1 || runs[0].result != "dihentikan" ||
		runs[0].reason != "Server berhenti" {
		t.Fatalf("run stream terhapus zombie: %+v", runs)
	}
}

// Mayor 3 cabang nonaktif/hapus dengan run zombie (crash, stream
// tidak aktif, run masih terbuka): run ditutup jujur juga.
func TestNonaktifHapusCrashRunZombieDitutup(t *testing.T) {
	for _, mode := range []string{"nonaktif", "hapus"} {
		e := newTestEnv(t)
		sch := e.createHarian(t, 1, "19:00", 120, 127)
		e.clock.set(e.at(21, 19, 0))
		e.svc.Tick()
		e.engine.crashOpen(1)
		e.clock.set(e.at(21, 19, 30))
		var err error
		if mode == "nonaktif" {
			err = e.svc.SetEnabled(sch.ID, false)
		} else {
			err = e.svc.Delete(sch.ID)
		}
		if err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		runs := e.runs(t)
		if len(runs) != 1 || runs[0].result != "dihentikan" ||
			runs[0].reason != "Server berhenti" {
			t.Errorf("%s: run zombie = %+v", mode, runs)
		}
	}
}

// Mayor 3 varian ambil alih manual sesudah crash: run jadwal zombie
// terbuka + run manual baru jalan. Tick menandai dihentikan-manual,
// menutup zombie, dan tidak menghentikan siaran manual di akhir
// jendela.
func TestAmbilAlihManualSesudahCrashZombieDitutup(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 60, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	e.engine.crashOpen(1)
	e.engine.manualStart(1) // user start manual sesudah restart
	e.clock.set(e.at(21, 19, 30))
	e.svc.Tick()
	if got := e.get(t, sch.ID); got.WindowState != WindowDihentikanManual {
		t.Fatalf("window_state = %q, mau dihentikan-manual", got.WindowState)
	}
	runs := e.runs(t)
	if len(runs) != 2 || runs[0].result != "dihentikan" ||
		runs[0].reason != "Server berhenti" || runs[1].result != "" {
		t.Fatalf("runs = %+v, mau zombie tertutup + manual terbuka", runs)
	}
	e.clock.set(e.at(21, 20, 0))
	e.svc.Tick()
	if e.engine.stopCount() != 0 {
		t.Error("scheduler menghentikan siaran manual")
	}
}

// Mayor 4: database v3 dengan jadwal aktif (next_run_at NULL,
// belum ada penanda jendela) dimigrasi ke 0004: tick menghitung
// next_run dan jadwal benar-benar jalan pada jamnya.
func TestMigrasiV3JadwalAktifNextRunNullJalan(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "v3.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Exec(`CREATE TABLE schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL,
		applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"0001_init.sql", "0002_aset_upload.sql",
		"0003_riwayat_nama_stream.sql",
	} {
		raw, err := os.ReadFile(filepath.Join(
			"..", "db", "migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec(string(raw)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		version := name[:4]
		if _, err := database.Exec(`INSERT INTO schema_migrations
			(version, name, applied_at) VALUES (?, ?, ?)`,
			version, name, "2026-12-20T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO assets (id, kind, name, path) VALUES (1, 'video', 'a.mp4', 'assets/video/a.mp4')`,
		`INSERT INTO destinations (id, name, rtmp_url) VALUES (1, 'YT', 'rtmp://127.0.0.1/live')`,
		`INSERT INTO streams (id, name, asset_id, destination_id) VALUES (1, 'Ambient', 1, 1)`,
		// Jadwal aktif data v3: next_run_at NULL.
		`INSERT INTO schedules (id, stream_id, kind, start_time, duration_minutes, days, enabled, next_run_at)
		 VALUES (1, 1, 'harian', '19:00', 60, 127, 1, NULL)`,
	} {
		if _, err := database.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Migrate(database); err != nil {
		t.Fatalf("Migrate ke 0004: %v", err)
	}
	settings := db.NewSettings(database)
	if err := settings.SeedTimezone("Asia/Jakarta"); err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Asia/Jakarta")
	clock := &fakeClock{t: time.Date(2026, 12, 21, 18, 0, 0, 0, loc)}
	stub := newStubEngine(database, clock)
	svc := New(database, settings, stub, nil, Options{Now: clock.now})

	svc.Tick() // 18.00: tick memperbaiki next_run_at
	sch, err := svc.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	if sch.NextRunAt == nil ||
		!sch.NextRunAt.Equal(time.Date(2026, 12, 21, 19, 0, 0, 0, loc)) {
		t.Fatalf("next_run sesudah tick perbaikan = %v, mau 21 Des 19.00",
			sch.NextRunAt)
	}
	clock.set(time.Date(2026, 12, 21, 19, 0, 0, 0, loc))
	svc.Tick()
	if stub.startCount() != 1 {
		t.Fatalf("jadwal v3 start = %d, mau 1", stub.startCount())
	}
}

// Mayor 4 sisi aktivasi: SetEnabled(true) pada jadwal yang sudah
// aktif tapi next_run_at NULL memperbaiki, bukan no-op. Sekali
// aktif next NULL yang jamnya baru lewat ≤10 menit mulai sisa.
func TestAktifkanSudahAktifNextRunNullDiperbaiki(t *testing.T) {
	e := newTestEnv(t)
	if _, err := e.db.Exec(`INSERT INTO schedules
		(stream_id, kind, start_time, duration_minutes, days, enabled, next_run_at)
		VALUES (1, 'harian', '19:00', 60, 127, 1, NULL)`); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := e.db.QueryRow(`SELECT id FROM schedules`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetEnabled(id, true); err != nil {
		t.Fatal(err)
	}
	if got := e.get(t, id); got.NextRunAt == nil ||
		!got.NextRunAt.Equal(e.at(21, 19, 0)) {
		t.Fatalf("next_run sesudah aktifkan ulang = %v, mau 19.00", got.NextRunAt)
	}
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatal("jadwal hasil perbaikan tidak jalan")
	}
}

// Mayor 5: edit saat live menjadi sekali di dalam jendela berjalan
// ditolak pesan jelas, jadwal lama utuh. Sekali sesudah akhir
// jendela boleh dan benar-benar jalan.
func TestEditSaatLiveJadiSekaliDalamJendelaDitolak(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 120, 127) // 19.00–21.00
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	e.clock.set(e.at(21, 19, 30))
	_, err := e.svc.Update(sch.ID, Input{
		StreamID: 1, Kind: KindSekali, OnceAt: e.at(21, 20, 0),
		DurationMinutes: 60, Enabled: true,
	})
	if err == nil || !strings.Contains(err.Error(), "jendela") {
		t.Fatalf("edit sekali dalam jendela: err = %v, mau ditolak jelas", err)
	}
	if got := e.get(t, sch.ID); got.Kind != KindHarian ||
		got.NextRunAt == nil || !got.NextRunAt.Equal(e.at(22, 19, 0)) {
		t.Errorf("jadwal berubah padahal edit ditolak: %+v", got)
	}
	// Sekali tepat sesudah jendela berakhir: boleh, jalan 21.00.
	updated, err := e.svc.Update(sch.ID, Input{
		StreamID: 1, Kind: KindSekali, OnceAt: e.at(21, 21, 0),
		DurationMinutes: 60, Enabled: true,
	})
	if err != nil {
		t.Fatalf("edit sekali sesudah jendela: %v", err)
	}
	if updated.NextRunAt == nil || !updated.NextRunAt.Equal(e.at(21, 21, 0)) {
		t.Fatalf("next_run sekali sesudah jendela = %v", updated.NextRunAt)
	}
	e.clock.set(e.at(21, 21, 0))
	e.svc.Tick()
	if e.engine.stopCount() != 1 || e.engine.startCount() != 2 {
		t.Errorf("21.00 stop=%d start=%d, mau 1/2",
			e.engine.stopCount(), e.engine.startCount())
	}
}

// Minor: buat/aktifkan harian ≤10 menit sesudah jam mulai konsisten
// aturan terlewat: mulai sisa durasi hari ini, bukan lompat besok
// diam-diam. Lewat 10 menit run berikutnya besok (terlihat di
// next_run/pesan simpan).
func TestBuatAktifkanHarianBaruLewatJamMulaiSisaDurasi(t *testing.T) {
	e := newTestEnv(t)
	e.clock.set(e.at(21, 19, 5))
	sch := e.createHarian(t, 1, "19:00", 60, 127)
	if sch.NextRunAt == nil || !sch.NextRunAt.Equal(e.at(21, 19, 0)) {
		t.Fatalf("next_run buat 19.05 = %v, mau hari ini 19.00 (sisa durasi)",
			sch.NextRunAt)
	}
	e.svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatal("jadwal baru 5 menit lewat jam mulai harus mulai sisa durasi")
	}
	if got := e.get(t, sch.ID); got.WindowEndAt == nil ||
		!got.WindowEndAt.Equal(e.at(21, 20, 0)) {
		t.Errorf("akhir jendela sisa = %v, mau 20.00", got.WindowEndAt)
	}

	e2 := newTestEnv(t)
	nonaktif, err := e2.svc.Create(Input{
		StreamID: 1, Kind: KindHarian, Clock: "19:00",
		DurationMinutes: 60, Days: 127, Enabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	e2.clock.set(e2.at(21, 19, 9))
	if err := e2.svc.SetEnabled(nonaktif.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := e2.get(t, nonaktif.ID); got.NextRunAt == nil ||
		!got.NextRunAt.Equal(e2.at(21, 19, 0)) {
		t.Fatalf("next_run aktifkan 19.09 = %v, mau hari ini 19.00", got.NextRunAt)
	}
	e2.svc.Tick()
	if e2.engine.startCount() != 1 {
		t.Fatal("aktifkan 9 menit lewat jam mulai harus mulai sisa durasi")
	}

	e3 := newTestEnv(t)
	e3.clock.set(e3.at(21, 19, 11))
	sch3 := e3.createHarian(t, 1, "19:00", 60, 127)
	if sch3.NextRunAt == nil || !sch3.NextRunAt.Equal(e3.at(22, 19, 0)) {
		t.Errorf("next_run buat 19.11 = %v, mau besok 19.00", sch3.NextRunAt)
	}
	e3.svc.Tick()
	if e3.engine.startCount() != 0 {
		t.Error("buat 11 menit lewat jam mulai tidak boleh start hari ini")
	}
}

// Minor: overlap terhadap jendela yang sedang berjalan. Jadwal A
// live 19.00–21.00 lalu pola A diedit menjauh (besok 10.00);
// mengaktifkan/membuat jadwal B stream sama yang jendelanya jatuh
// di dalam jendela berjalan A ditolak, bukan lolos lalu dilewati.
func TestBuatAktifkanDiJendelaBerjalanDitolak(t *testing.T) {
	e := newTestEnv(t)
	a := e.createHarian(t, 1, "19:00", 120, 127)
	b, err := e.svc.Create(Input{
		StreamID: 1, Kind: KindHarian, Clock: "19:30",
		DurationMinutes: 60, Days: 127, Enabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick() // A live 19.00–21.00
	e.clock.set(e.at(21, 19, 10))
	if _, err := e.svc.Update(a.ID, Input{
		StreamID: 1, Kind: KindHarian, Clock: "10:00",
		DurationMinutes: 60, Days: 127, Enabled: true,
	}); err != nil {
		t.Fatalf("edit A menjauh: %v", err)
	}
	if err := e.svc.SetEnabled(b.ID, true); err == nil ||
		!strings.Contains(err.Error(), "sedang berjalan") {
		t.Errorf("aktifkan B di jendela berjalan A: err = %v, mau ditolak", err)
	}
	if _, err := e.svc.Create(Input{
		StreamID: 1, Kind: KindSekali, OnceAt: e.at(21, 20, 30),
		DurationMinutes: 30, Enabled: true,
	}); err == nil || !strings.Contains(err.Error(), "sedang berjalan") {
		t.Errorf("buat sekali di jendela berjalan A: err = %v, mau ditolak", err)
	}
	// Stream lain satu tujuan di jam yang sama juga ditolak.
	if _, err := e.svc.Create(Input{
		StreamID: 2, Kind: KindSekali, OnceAt: e.at(21, 20, 30),
		DurationMinutes: 30, Enabled: true,
	}); err == nil || !strings.Contains(err.Error(), "Ambient") {
		t.Errorf("buat stream lain satu tujuan di jendela berjalan: err = %v, mau ditolak menyebut lawan", err)
	}
	// Tujuan berbeda di jam yang sama tetap boleh.
	if _, err := e.db.Exec(`INSERT INTO destinations
		(id, name, rtmp_url) VALUES (2, 'Lain', 'rtmp://127.0.0.2/live')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO streams
		(id, name, asset_id, destination_id) VALUES (3, 'Beda', 1, 2)`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(Input{
		StreamID: 3, Kind: KindSekali, OnceAt: e.at(21, 20, 30),
		DurationMinutes: 30, Enabled: true,
	}); err != nil {
		t.Errorf("buat stream tujuan beda di jam sama ditolak: %v", err)
	}
}

// Run jadwal yang ternyata sudah jalan (start berhasil tapi penanda
// jendela belum tersimpan, tick berikutnya terlambat >10 menit)
// diadopsi sebagai jendela berjalan, bukan dicatat dilewati
// sementara stream-nya live tanpa pengelola.
func TestAdopsiRunJadwalSudahJalanTickTerlambat(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 60, 127)
	e.clock.set(e.at(21, 19, 0))
	if err := e.engine.StartWithOptions(1, engine.StartOptions{
		Owner: engine.OwnerJadwal, ScheduleID: &sch.ID,
	}); err != nil {
		t.Fatal(err)
	}
	e.clock.set(e.at(21, 19, 30))
	e.svc.Tick()
	got := e.get(t, sch.ID)
	if got.WindowState != WindowBerjalan || got.WindowEndAt == nil ||
		!got.WindowEndAt.Equal(e.at(21, 20, 0)) {
		t.Fatalf("penanda adopsi = %+v, mau berjalan sampai 20.00", got)
	}
	for _, r := range e.runs(t) {
		if r.result == "dilewati" {
			t.Errorf("run yang jalan tidak boleh dicatat dilewati: %+v", e.runs(t))
		}
	}
	e.clock.set(e.at(21, 20, 0))
	e.svc.Tick()
	if e.engine.stopCount() != 1 {
		t.Error("run adopsi harus dihentikan saat durasi habis")
	}
}

// Mayor re-reviewer ronde 2: cek tabrakan hanya atas jendela yang
// benar-benar akan jalan. Jadwal sekali yang sudah selesai (tetap
// enabled, next_run NULL, terminal) tidak boleh selamanya
// menghalangi buat/aktifkan/edit harian stream sama yang jamnya
// tumpang tindih jendela masa lalu itu. Kontrol: sekali masa depan
// (termasuk data lama next_run NULL yang akan jalan) tetap menolak.
func TestSekaliSelesaiTidakMenghalangiHarian(t *testing.T) {
	sekaliSelesai := func(t *testing.T, e *testEnv) Schedule {
		t.Helper()
		sch, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindSekali, OnceAt: e.at(21, 10, 0),
			DurationMinutes: 60, Enabled: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		e.clock.set(e.at(21, 10, 0))
		e.svc.Tick()
		e.clock.set(e.at(21, 11, 0))
		e.svc.Tick()
		got := e.get(t, sch.ID)
		if !got.Enabled || got.NextRunAt != nil ||
			got.WindowState != WindowSelesai {
			t.Fatalf("sekali sesudah jalan = %+v, mau enabled/next NULL/selesai", got)
		}
		e.clock.set(e.at(21, 12, 0))
		return got
	}

	t.Run("buat harian sesudah sekali selesai", func(t *testing.T) {
		e := newTestEnv(t)
		sekaliSelesai(t, e)
		sch, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindHarian, Clock: "10:30",
			DurationMinutes: 60, Days: 127, Enabled: true,
		})
		if err != nil {
			t.Fatalf("buat harian 10.30 sesudah sekali 10.00-11.00 selesai ditolak: %v", err)
		}
		if sch.NextRunAt == nil || !sch.NextRunAt.Equal(e.at(22, 10, 30)) {
			t.Errorf("next_run harian = %v, mau besok 10.30", sch.NextRunAt)
		}
	})

	t.Run("aktifkan harian sesudah sekali selesai", func(t *testing.T) {
		e := newTestEnv(t)
		nonaktif, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindHarian, Clock: "10:15",
			DurationMinutes: 60, Days: 127, Enabled: false,
		})
		if err != nil {
			t.Fatal(err)
		}
		sekaliSelesai(t, e)
		if err := e.svc.SetEnabled(nonaktif.ID, true); err != nil {
			t.Fatalf("aktifkan harian 10.15 sesudah sekali selesai ditolak: %v", err)
		}
		if got := e.get(t, nonaktif.ID); got.NextRunAt == nil ||
			!got.NextRunAt.Equal(e.at(22, 10, 15)) {
			t.Errorf("next_run aktifkan = %v, mau besok 10.15", got.NextRunAt)
		}
	})

	t.Run("edit harian ke jam sekali selesai", func(t *testing.T) {
		e := newTestEnv(t)
		harian := e.createHarian(t, 1, "12:30", 60, 127)
		sekaliSelesai(t, e)
		if _, err := e.svc.Update(harian.ID, Input{
			StreamID: 1, Kind: KindHarian, Clock: "10:30",
			DurationMinutes: 60, Days: 127, Enabled: true,
		}); err != nil {
			t.Fatalf("edit harian ke 10.30 sesudah sekali selesai ditolak: %v", err)
		}
	})

	t.Run("sekali terlewat belum tick tidak menghalangi", func(t *testing.T) {
		e := newTestEnv(t)
		if _, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindSekali, OnceAt: e.at(21, 10, 0),
			DurationMinutes: 60, Enabled: true,
		}); err != nil {
			t.Fatal(err)
		}
		// Server baru nyala jam 12.00, tick belum sempat mencatat
		// sekali 10.00 dilewati: jendela itu tidak akan jalan.
		e.clock.set(e.at(21, 12, 0))
		if _, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindHarian, Clock: "10:30",
			DurationMinutes: 60, Days: 127, Enabled: true,
		}); err != nil {
			t.Fatalf("buat harian ditolak sekali terlewat yang akan dilewati: %v", err)
		}
		e.svc.Tick()
		if e.engine.startCount() != 0 {
			t.Error("tidak boleh ada yang start jam 12.00")
		}
	})

	t.Run("kontrol sekali masa depan tetap ditolak", func(t *testing.T) {
		e := newTestEnv(t)
		if _, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindSekali, OnceAt: e.at(21, 10, 0),
			DurationMinutes: 60, Enabled: true,
		}); err != nil {
			t.Fatal(err)
		}
		nonaktif, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindHarian, Clock: "10:15",
			DurationMinutes: 60, Days: 127, Enabled: false,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindHarian, Clock: "10:30",
			DurationMinutes: 60, Days: 127, Enabled: true,
		}); err == nil || !strings.Contains(err.Error(), "bertabrakan") {
			t.Errorf("buat harian tabrakan sekali masa depan: err = %v, mau ditolak", err)
		}
		if err := e.svc.SetEnabled(nonaktif.ID, true); err == nil ||
			!strings.Contains(err.Error(), "bertabrakan") {
			t.Errorf("aktifkan harian tabrakan sekali masa depan: err = %v, mau ditolak", err)
		}
	})

	t.Run("kontrol sekali masa depan next NULL tetap ditolak", func(t *testing.T) {
		e := newTestEnv(t)
		// Data lama (v3): sekali masa depan aktif, next_run NULL,
		// belum pernah diproses — tick akan menjalankannya.
		if _, err := e.db.Exec(`INSERT INTO schedules
			(stream_id, kind, start_time, duration_minutes, days, enabled)
			VALUES (1, 'sekali', ?, 60, 127, 1)`,
			e.at(21, 10, 0).UTC().Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindHarian, Clock: "10:30",
			DurationMinutes: 60, Days: 127, Enabled: true,
		}); err == nil || !strings.Contains(err.Error(), "bertabrakan") {
			t.Errorf("buat harian tabrakan sekali v3 masa depan: err = %v, mau ditolak", err)
		}
	})
}

// Mayor re-reviewer ronde 2 wujud kedua: checkRunningWindow tidak
// boleh menghitung occurrence pola baru yang sudah lewat >10 menit
// (tidak akan jalan hari ini). Harian 18.00+120 dibuat jam 19.10 di
// jendela berjalan 19.00-21.00 yang pemiliknya sudah diedit menjauh
// harus boleh; occurrence berikutnya besok sesudah jendela berakhir.
// Kontrol: occurrence yang benar-benar akan jalan (masa depan hari
// ini / ≤10 menit lewat) tetap ditolak, begitu juga tabrakan pola
// lawan yang akan jalan.
func TestHarianLewatSepuluhMenitTidakTabrakanJendelaBerjalan(t *testing.T) {
	jendelaBerjalanDieditMenjauh := func(t *testing.T, e *testEnv) Schedule {
		t.Helper()
		a := e.createHarian(t, 1, "19:00", 120, 127)
		e.clock.set(e.at(21, 19, 0))
		e.svc.Tick() // A live 19.00-21.00
		e.clock.set(e.at(21, 19, 10))
		if _, err := e.svc.Update(a.ID, Input{
			StreamID: 1, Kind: KindHarian, Clock: "10:00",
			DurationMinutes: 60, Days: 127, Enabled: true,
		}); err != nil {
			t.Fatalf("edit A menjauh: %v", err)
		}
		return a
	}

	t.Run("buat harian occurrence hari ini sudah lewat", func(t *testing.T) {
		e := newTestEnv(t)
		jendelaBerjalanDieditMenjauh(t, e)
		sch, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindHarian, Clock: "18:00",
			DurationMinutes: 120, Days: 127, Enabled: true,
		})
		if err != nil {
			t.Fatalf("buat harian 18.00+120 jam 19.10 ditolak: %v", err)
		}
		if sch.NextRunAt == nil || !sch.NextRunAt.Equal(e.at(22, 18, 0)) {
			t.Fatalf("next_run = %v, mau besok 18.00", sch.NextRunAt)
		}
		e.svc.Tick()
		if e.engine.startCount() != 1 {
			t.Error("harian baru tidak boleh start/dilewati hari ini")
		}
		for _, r := range e.runs(t) {
			if r.result == "dilewati" {
				t.Errorf("occurrence lewat >10 menit tidak boleh dicatat dilewati: %+v", e.runs(t))
			}
		}
		e.clock.set(e.at(21, 21, 0))
		e.svc.Tick() // jendela A habis
		e.clock.set(e.at(22, 18, 0))
		e.svc.Tick()
		if e.engine.startCount() != 2 {
			t.Error("harian baru harus start besok 18.00")
		}
	})

	t.Run("aktifkan harian occurrence hari ini sudah lewat", func(t *testing.T) {
		e := newTestEnv(t)
		nonaktif, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindHarian, Clock: "18:00",
			DurationMinutes: 120, Days: 127, Enabled: false,
		})
		if err != nil {
			t.Fatal(err)
		}
		jendelaBerjalanDieditMenjauh(t, e)
		if err := e.svc.SetEnabled(nonaktif.ID, true); err != nil {
			t.Fatalf("aktifkan harian 18.00+120 jam 19.10 ditolak: %v", err)
		}
		if got := e.get(t, nonaktif.ID); got.NextRunAt == nil ||
			!got.NextRunAt.Equal(e.at(22, 18, 0)) {
			t.Errorf("next_run aktifkan = %v, mau besok 18.00", got.NextRunAt)
		}
	})

	t.Run("kontrol occurrence akan jalan tetap ditolak", func(t *testing.T) {
		e := newTestEnv(t)
		jendelaBerjalanDieditMenjauh(t, e)
		// Occurrence masa depan hari ini di dalam jendela berjalan.
		if _, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindHarian, Clock: "19:30",
			DurationMinutes: 60, Days: 127, Enabled: true,
		}); err == nil || !strings.Contains(err.Error(), "sedang berjalan") {
			t.Errorf("buat harian 19.30 di jendela berjalan: err = %v, mau ditolak", err)
		}
		// Occurrence ≤10 menit lewat: akan mulai sisa durasi hari
		// ini, menabrak jendela berjalan.
		if _, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindHarian, Clock: "19:05",
			DurationMinutes: 120, Days: 127, Enabled: true,
		}); err == nil || !strings.Contains(err.Error(), "sedang berjalan") {
			t.Errorf("buat harian 19.05 jam 19.10 di jendela berjalan: err = %v, mau ditolak", err)
		}
	})

	t.Run("harian lewat tidak tabrakan sekali hari ini", func(t *testing.T) {
		e := newTestEnv(t)
		if _, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindSekali, OnceAt: e.at(21, 20, 0),
			DurationMinutes: 60, Enabled: true,
		}); err != nil {
			t.Fatal(err)
		}
		// Jam 19.30 buat harian 19.00+120: occurrence hari ini
		// >10 menit lewat, berikutnya besok — tidak menabrak
		// sekali malam ini.
		e.clock.set(e.at(21, 19, 30))
		sch, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindHarian, Clock: "19:00",
			DurationMinutes: 120, Days: 127, Enabled: true,
		})
		if err != nil {
			t.Fatalf("buat harian 19.00 jam 19.30 ditolak sekali 20.00 malam ini: %v", err)
		}
		if sch.NextRunAt == nil || !sch.NextRunAt.Equal(e.at(22, 19, 0)) {
			t.Errorf("next_run = %v, mau besok 19.00", sch.NextRunAt)
		}
	})

	t.Run("kontrol harian akan jalan tabrakan sekali", func(t *testing.T) {
		e := newTestEnv(t)
		if _, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindSekali, OnceAt: e.at(21, 20, 0),
			DurationMinutes: 60, Enabled: true,
		}); err != nil {
			t.Fatal(err)
		}
		e.clock.set(e.at(21, 19, 0))
		if _, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindHarian, Clock: "19:30",
			DurationMinutes: 60, Days: 127, Enabled: true,
		}); err == nil || !strings.Contains(err.Error(), "bertabrakan") {
			t.Errorf("buat harian 19.30 tabrakan sekali 20.00: err = %v, mau ditolak", err)
		}
	})

	t.Run("occurrence lawan terlewat tidak menghalangi sekali", func(t *testing.T) {
		e := newTestEnv(t)
		e.createHarian(t, 1, "19:00", 120, 127)
		// Jam 19.30 tick belum jalan: occurrence 19.00 hari ini
		// akan dilewati, jadi sekali 20.30 malam ini boleh.
		e.clock.set(e.at(21, 19, 30))
		if _, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindSekali, OnceAt: e.at(21, 20, 30),
			DurationMinutes: 30, Enabled: true,
		}); err != nil {
			t.Fatalf("buat sekali 20.30 ditolak occurrence lawan terlewat: %v", err)
		}
		e.svc.Tick() // harian dilewati tercatat
		e.clock.set(e.at(21, 20, 30))
		e.svc.Tick()
		if e.engine.startCount() != 1 {
			t.Error("sekali 20.30 harus start")
		}
	})

	t.Run("kontrol occurrence lawan sisa durasi tetap menolak", func(t *testing.T) {
		e := newTestEnv(t)
		e.createHarian(t, 1, "19:00", 120, 127)
		// Jam 19.05 occurrence lawan masih akan mulai sisa durasi.
		e.clock.set(e.at(21, 19, 5))
		if _, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindSekali, OnceAt: e.at(21, 20, 30),
			DurationMinutes: 30, Enabled: true,
		}); err == nil || !strings.Contains(err.Error(), "bertabrakan") {
			t.Errorf("buat sekali tabrakan occurrence sisa durasi: err = %v, mau ditolak", err)
		}
	})
	t.Run("jendela crash akan resume tetap menolak", func(t *testing.T) {
		e := newTestEnv(t)
		jendelaBerjalanDieditMenjauh(t, e)
		e.engine.crashOpen(1) // run terbuka, tick akan resume sisa
		if _, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindSekali, OnceAt: e.at(21, 20, 30),
			DurationMinutes: 30, Enabled: true,
		}); err == nil || !strings.Contains(err.Error(), "sedang berjalan") {
			t.Errorf("buat sekali di jendela crash-resume: err = %v, mau ditolak", err)
		}
	})

	t.Run("jendela selesai alami tidak menghalangi", func(t *testing.T) {
		e := newTestEnv(t)
		jendelaBerjalanDieditMenjauh(t, e)
		e.engine.finishNatural(1) // isi habis, tick belum memproses
		if _, err := e.svc.Create(Input{
			StreamID: 1, Kind: KindSekali, OnceAt: e.at(21, 20, 30),
			DurationMinutes: 30, Enabled: true,
		}); err != nil {
			t.Errorf("buat sekali sesudah jendela selesai alami ditolak: %v", err)
		}
	})
}

// Minor re-reviewer: jadwal nonaktif ber-run terbuka (data lama /
// crash lalu dinonaktifkan di luar jalur normal) run-nya ditutup
// jujur saat tick, bukan zombie sampai jadwal dihapus. Run yang
// benar-benar masih jalan tidak disentuh.
func TestNonaktifRunTerbukaDitutupTick(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 120, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	e.engine.crashOpen(1)
	if _, err := e.db.Exec(`UPDATE schedules SET enabled = 0 WHERE id = ?`,
		sch.ID); err != nil {
		t.Fatal(err)
	}
	e.clock.set(e.at(21, 19, 30))
	e.newService().Tick()
	runs := e.runs(t)
	if len(runs) != 1 || runs[0].result != "dihentikan" ||
		runs[0].reason != "Server berhenti" {
		t.Errorf("runs = %+v, mau run zombie nonaktif ditutup Server berhenti", runs)
	}

	// Kontrol: run jadwal nonaktif yang benar-benar masih jalan
	// (dinonaktifkan langsung di DB) tidak ditutup/dihentikan tick.
	e2 := newTestEnv(t)
	sch2 := e2.createHarian(t, 1, "19:00", 120, 127)
	e2.clock.set(e2.at(21, 19, 0))
	e2.svc.Tick()
	if _, err := e2.db.Exec(`UPDATE schedules SET enabled = 0 WHERE id = ?`,
		sch2.ID); err != nil {
		t.Fatal(err)
	}
	e2.clock.set(e2.at(21, 19, 30))
	e2.svc.Tick()
	if snap, _ := e2.engine.Snapshot(1); !snap.Status.Active() {
		t.Error("run yang benar-benar jalan tidak boleh dihentikan tick nonaktif")
	}
	if runs := e2.runs(t); len(runs) != 1 || runs[0].result != "" {
		t.Errorf("runs = %+v, mau run aktif tetap terbuka", runs)
	}
	// Sesudah run itu berhenti manual, tick berikutnya membersihkan
	// penanda jendela nonaktif yang masih 'berjalan' tanpa menimpa
	// hasil run manualnya.
	e2.engine.manualStop(1)
	e2.svc.Tick()
	if got := e2.get(t, sch2.ID); got.WindowState != WindowDihentikanManual {
		t.Errorf("window_state nonaktif sesudah stop manual = %q, mau dihentikan-manual",
			got.WindowState)
	}
	if runs := e2.runs(t); len(runs) != 1 ||
		runs[0].result != "dihentikan" || runs[0].reason != "Dihentikan manual" {
		t.Errorf("runs = %+v, mau hasil stop manual utuh", runs)
	}
}
