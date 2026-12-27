// Package scheduler adalah jadwal live GoWanStream (desain §7,
// keputusan perilaku §12): jadwal sekali (tanggal+jam) dan harian
// (jam + pola hari Sen–Min) dengan durasi menit, di timezone aplikasi.
//
// Cara kerja:
//   - Satu goroutine scheduler, tick tiap 15 detik, membaca jadwal
//     aktif dari DB. Tidak ada timer per jadwal yang bisa basi.
//     Run berikutnya (schedules.next_run_at) dihitung dan disimpan
//     tiap jadwal dibuat/diubah/diaktifkan dan tiap jendela selesai
//     diproses.
//   - Tiap jendela run yang sedang/terakhir diproses dicatat
//     persisten di schedules.window_* (migrasi 0004): awal terjadwal,
//     akhir jendela (snapshot, edit durasi saat live tidak mengubah
//     jendela berjalan), stream pemilik jendela, run persisnya, dan
//     keadaannya. Penanda ini yang membuat keputusan §12 tahan
//     restart server:
//   - stop manual menang: run jadwal yang di-stop manual (atau
//     diambil alih start/restart manual) ditandai
//     'dihentikan-manual' dan tidak dihidupkan lagi sampai run
//     jadwal berikutnya;
//   - start manual sebelum jam jadwal: run jadwal dilewati dan
//     tercatat di runs (result 'dilewati' + alasan);
//   - failed di tengah jendela tidak di-start ulang;
//   - terlewat ≤10 menit (server mati saat jam mulai) mulai dengan
//     sisa durasi; >10 menit dilewati tercatat, tidak zombie;
//   - jadwal tidak memaksa loop: isi loop-off yang habis alami
//     (run 'selesai') menandai jendela selesai, tidak start lagi
//     dalam jendela yang sama;
//   - durasi habis: scheduler menghentikan stream pemilik jendela
//     itu (bukan stream hasil edit, bukan stream manual), dengan
//     stop kondisional atomik per generasi/run/owner/jadwal di
//     engine: restart manual yang selesai selagi stop scheduler
//     antre tidak ikut dibunuh (stop manual menang). Berlaku juga
//     nonaktif/hapus saat live.
//   - harian durasi ~24 jam saat DST spring-forward (hari 23 jam):
//     occurrence berikutnya yang jatuh di dalam jendela sendiri
//     disatukan ke jendela berjalan (diperpanjang tanpa celah dan
//     tanpa restart), bukan dilewati lalu mati ~23 jam. Stop
//     manual/gagal/selesai alami tidak ditelan penyatuan ini.
//   - run terbuka basi (crash, stream pemilik terhapus, server
//     nyala sesudah jendela habis) ditutup jujur dihentikan alasan
//     "Server berhenti" di semua cabang akhir jendela, tidak ada
//     zombie result NULL di riwayat.
//   - jadwal aktif next_run_at NULL (data v3) diperbaiki tick dan
//     aktivasi; buat/aktifkan harian ≤10 menit sesudah jam mulai
//     mulai sisa durasi seperti aturan terlewat.
//   - edit saat live menjadi sekali di dalam jendela berjalan
//     ditolak pesan jelas; pola yang jatuh di jendela jadwal lain
//     yang sedang berjalan ditolak saat buat/edit/aktifkan.
//   - Run yang terputus karena server berhenti di tengah jendela
//     dilanjutkan scheduler sesudah server nyala lagi selama masih
//     dalam jendela (reconcile §6): run lama yang masih terbuka
//     ditutup 'dihentikan' alasan server berhenti, lalu run baru
//     dimulai untuk sisa durasi. Ini beda dari stop manual yang
//     alasannya tercatat 'Dihentikan manual'.
//   - Nonaktif/hapus jadwal yang sedang live menghentikan stream
//     run itu juga. Edit sungguhan berlaku run berikutnya; yang
//     sedang live tidak diubah diam-diam.
//   - Sumber BELUM READY / playlist tidak kompatibel tidak
//     menghalangi jadwal: scheduler start tanpa konfirmasi manual,
//     tapi peringatannya dicatat ke runs.warning (dan tampil di
//     halaman Jadwal saat buat/edit).
//   - Jendela jadwal untuk stream yang sama yang tumpang tindih
//     ditolak saat buat/edit/aktifkan, termasuk lintas tengah malam
//     dan pola hari; pesan menyebut jadwal lawannya. Cek tabrakan
//     hanya atas jendela yang benar-benar akan jalan: sekali yang
//     sudah selesai/terlewat dan occurrence harian yang sudah lewat
//     >10 menit tidak menghalangi jadwal lain.
//
// Semua operasi (tick, buat, edit, aktif/nonaktif, hapus) diserialisasi
// satu mutex service, jadi edit/hapus tidak balapan dengan tick yang
// sedang memulai/menghentikan stream. Start/stop manual dari halaman
// Live tidak lewat mutex ini; engine menserialisasi perintah per
// stream, dan tick membaca hasil akhirnya dari snapshot + runs.
package scheduler

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	// Embed tzdata supaya LoadLocation zona aplikasi bekerja di
	// container minimal/Windows (sama seperti internal/db).
	_ "time/tzdata"

	"github.com/awanservers/GoWanStream/internal/db"
	"github.com/awanservers/GoWanStream/internal/engine"
	"github.com/awanservers/GoWanStream/internal/playlists"
)

// Jenis jadwal (sama dengan CHECK schedules.kind).
const (
	KindSekali = "sekali"
	KindHarian = "harian"
)

// Keadaan jendela terakhir (schedules.window_state, migrasi 0004).
const (
	WindowNone             = ""
	WindowBerjalan         = "berjalan"
	WindowSelesai          = "selesai"
	WindowDilewati         = "dilewati"
	WindowGagal            = "gagal"
	WindowDihentikanManual = "dihentikan-manual"
)

// LateTolerance batas keterlambatan mulai yang masih dijalankan
// dengan sisa durasi (desain §7). Lewat dari ini run dilewati.
const LateTolerance = 10 * time.Minute

// Batas durasi. Harian maks 24 jam: lebih dari itu jendelanya pasti
// menabrak occurrence hari berikutnya untuk pola hari rapat, dan
// satu jadwal tidak bisa punya dua jendela berjalan bersamaan.
// Sekali boleh sampai 7 hari (live acara panjang).
const (
	maxDurationHarian = 24 * 60
	maxDurationSekali = 7 * 24 * 60
)

// Schedule satu jadwal beserta penanda jendela terakhirnya.
type Schedule struct {
	ID              int64
	StreamID        int64
	StreamName      string
	Kind            string // sekali | harian
	StartTime       string // sekali: RFC3339 UTC; harian: "HH:MM" zona aplikasi
	DurationMinutes int
	Days            int // bitmask Sen=bit0 .. Min=bit6, 127 = semua hari
	Enabled         bool
	NextRunAt       *time.Time // awal jendela berikutnya, nil = tidak ada
	WindowStartAt   *time.Time
	WindowEndAt     *time.Time
	WindowStreamID  int64 // 0 = tidak ada jendela
	WindowRunID     int64 // 0 = belum ada run jendela ini
	WindowState     string
	// PlayMode '' = ikut mode stream; selain itu menimpa mode
	// stream untuk run jadwal ini (loop-urut/loop-acak/tanpa-loop).
	PlayMode string
	// Grup judul/thumbnail yang dipakai jadwal (0 = tidak pakai).
	// Rotasi judul/thumbnail YouTube API fase berikutnya; pilihan
	// ini yang mengunci hapus grupnya (DIGUNAKAN).
	TitlePlaylistID     int64
	ThumbnailPlaylistID int64
	// Title/ThumbnailGroupDisabled pilihan eksplisit "tidak pakai
	// grup" jadwal ini: grup sesi tidak dipakai untuk run jadwal.
	// Tanpa penanda dan tanpa grup = ikut grup sesi (jadwal lama).
	TitleGroupDisabled     bool
	ThumbnailGroupDisabled bool
	FolderID               int64 // folder live, 0 = di luar folder
}

// Input buat/edit jadwal dari halaman Jadwal. OnceAt hanya untuk
// sekali (instant; halaman mem-parse tanggal+jam di zona aplikasi),
// Clock "HH:MM" + Days hanya untuk harian.
type Input struct {
	StreamID            int64
	Kind                string
	OnceAt              time.Time
	Clock               string
	DurationMinutes     int
	Days                int
	Enabled             bool
	PlayMode            string // '' ikut stream
	TitlePlaylistID     int64
	ThumbnailPlaylistID int64
	// GroupDisabled pilihan eksplisit tidak pakai grup (lihat
	// Schedule). Bila true, playlist id diabaikan jadi 0.
	TitleGroupDisabled     bool
	ThumbnailGroupDisabled bool
	FolderID               int64 // folder live; -1 = pertahankan (form lama)
	// CheckDestination dipertahankan untuk kompatibilitas pemanggil
	// lama; pemeriksaan tumpang tindih satu tujuan sekarang selalu
	// ditegakkan untuk jadwal aktif di semua jalur buat/edit/
	// lanjutkan, bukan hanya modal Jadwalkan Live.
	CheckDestination bool
	// CheckDestinationID tujuan kandidat bila stream-nya akan
	// dipindah ke tujuan lain pada edit yang sama (0 = tujuan
	// stream saat ini). Dipakai preflight edit jadwal supaya
	// penolakan overlap tidak meninggalkan perubahan sebagian.
	CheckDestinationID int64
}

var ErrNotFound = errors.New("jadwal tidak ditemukan")

// ErrValidation pesan validasi siap tampil ke user.
type ErrValidation struct{ Message string }

func (e *ErrValidation) Error() string { return e.Message }

// Engine antarmuka kecil engine stream yang dibutuhkan scheduler.
// Implementasi aslinya engine.Manager; tes memakai stub.
type Engine interface {
	StartWithOptions(streamID int64, so engine.StartOptions) error
	// StopIfCurrent stop kondisional atomik per generasi/run/owner:
	// scheduler tidak pernah memakai stop tanpa syarat, supaya stop
	// yang antre di belakang restart manual tidak membunuh run
	// manual baru (mayor 1 fixer Task 8).
	StopIfCurrent(streamID int64, reason string,
		expect engine.StopExpectation) error
	Snapshot(streamID int64) (engine.Snapshot, error)
}

// WarningsFunc peringatan kesiapan stream (streams.Store.Warnings).
type WarningsFunc func(streamID int64) ([]string, error)

// Options menyetel scheduler. Nilai nol = bawaan desain §7
// (tick 15 detik, jam sistem). Now di-inject tes (clock palsu).
type Options struct {
	Now          func() time.Time
	TickInterval time.Duration
}

// Service scheduler + pengelola jadwal. Buat dengan New, jalankan
// dengan Start, matikan bersih dengan Stop.
type Service struct {
	db       *sql.DB
	settings *db.Settings
	engine   Engine
	warnings WarningsFunc

	// mu menserialisasi tick dan semua operasi jadwal.
	mu           sync.Mutex
	nowFn        func() time.Time
	tickInterval time.Duration

	lifeMu  sync.Mutex
	started bool
	stopCh  chan struct{}
	doneCh  chan struct{}
}

func New(database *sql.DB, settings *db.Settings, eng Engine,
	warnings WarningsFunc, opts Options) *Service {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.TickInterval <= 0 {
		opts.TickInterval = 15 * time.Second
	}
	if warnings == nil {
		warnings = func(int64) ([]string, error) { return nil, nil }
	}
	return &Service{
		db: database, settings: settings, engine: eng,
		warnings: warnings, nowFn: opts.Now,
		tickInterval: opts.TickInterval,
	}
}

// SetClock mengganti sumber jam (tes dengan clock palsu sesudah
// service dibuat, mis. wiring halaman web). Aman dipanggil kapan
// saja; tick yang sedang jalan selesai dulu.
func (s *Service) SetClock(now func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now != nil {
		s.nowFn = now
	}
}

// Now jam scheduler saat ini (sumber jam yang sama dengan tick dan
// hitung next_run; halaman web memakai ini untuk pesan simpan supaya
// tidak beda jam dengan keputusan scheduler).
func (s *Service) Now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nowFn()
}

// Start menjalankan scheduler: satu tick boot SINKRON dulu (jadwal
// dalam jendela dilanjutkan sisa durasi, yang terlewat diproses
// menurut aturan terlewat, run zombie ditutup — reconcile §6),
// baru goroutine tick berkala. Sinkron disengaja: urutan boot
// reconcile engine → tick boot scheduler → panel melayani start
// manual, jadi start manual yang sangat cepat sesudah server nyala
// tidak bisa mengambil alih jendela yang seharusnya dilanjutkan
// scheduler. Tick boot tidak menghentikan stream yang benar-benar
// jalan (belum ada proses sesudah restart), jadi tidak menunggu
// stop grace; yang bisa memakan waktu hanya meluncurkan ffmpeg
// resume. Idempoten.
func (s *Service) Start() {
	s.lifeMu.Lock()
	if s.started {
		s.lifeMu.Unlock()
		return
	}
	s.started = true
	s.stopCh = make(chan struct{})
	s.doneCh = make(chan struct{})
	stopCh, doneCh := s.stopCh, s.doneCh
	s.lifeMu.Unlock()
	s.Tick()
	go s.loop(stopCh, doneCh)
}

func (s *Service) loop(stopCh, doneCh chan struct{}) {
	defer close(doneCh)
	ticker := time.NewTicker(s.tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			s.Tick()
		}
	}
}

// Stop menghentikan goroutine scheduler dan menunggu tick yang
// sedang jalan selesai (tick bisa sedang start/stop stream).
// Stream yang sedang live TIDAK dihentikan di sini; itu urusan
// shutdown engine. Idempoten.
func (s *Service) Stop() {
	s.lifeMu.Lock()
	if !s.started {
		s.lifeMu.Unlock()
		return
	}
	s.started = false
	stopCh, doneCh := s.stopCh, s.doneCh
	s.lifeMu.Unlock()
	close(stopCh)
	<-doneCh
}

// Location zona waktu aplikasi dari settings.
func (s *Service) Location() (*time.Location, string, error) {
	tz, err := s.settings.Timezone()
	if err != nil {
		return nil, "", err
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, "", err
	}
	return loc, tz, nil
}

// ---------- pola jadwal: occurrence, label, tumpang tindih ----------

type pattern struct {
	kind     string
	start    string // seperti Schedule.StartTime
	duration int    // menit
	days     int
}

func (sch Schedule) pattern() pattern {
	return pattern{kind: sch.Kind, start: sch.StartTime,
		duration: sch.DurationMinutes, days: sch.Days}
}

// parseClock "HH:MM" ketat 24 jam.
func parseClock(clock string) (hour, minute int, err error) {
	if len(clock) != 5 || clock[2] != ':' {
		return 0, 0, fmt.Errorf("jam %q tidak valid", clock)
	}
	hour, err1 := strconv.Atoi(clock[0:2])
	minute, err2 := strconv.Atoi(clock[3:5])
	if err1 != nil || err2 != nil || hour < 0 || hour > 23 ||
		minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("jam %q tidak valid", clock)
	}
	return hour, minute, nil
}

// dayBit bit pola hari untuk weekday: Senin bit0 .. Minggu bit6.
func dayBit(wd time.Weekday) int {
	return 1 << ((int(wd) + 6) % 7)
}

var dayNames = []string{"Sen", "Sel", "Rab", "Kam", "Jum", "Sab", "Min"}

// DaysLabel "Setiap hari" / "Sen, Rab, Jum".
func DaysLabel(days int) string {
	if days == 127 {
		return "Setiap hari"
	}
	var names []string
	for i, name := range dayNames {
		if days&(1<<i) != 0 {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "Tidak ada hari"
	}
	return strings.Join(names, ", ")
}

var bulanID = []string{"Jan", "Feb", "Mar", "Apr", "Mei", "Jun",
	"Jul", "Agu", "Sep", "Okt", "Nov", "Des"}

// formatZona "25 Des 2026, 19.00 WIB" di loc.
func formatZona(t time.Time, loc *time.Location) string {
	t = t.In(loc)
	return fmt.Sprintf("%d %s %d, %02d.%02d %s",
		t.Day(), bulanID[t.Month()-1], t.Year(), t.Hour(), t.Minute(),
		t.Format("MST"))
}

// PatternLabel pola jadwal terbaca manusia, jam selalu berlabel zona:
// "Sekali · 25 Des 2026, 19.00 WIB" / "Sen, Rab, Jum · 19.00 WIB".
func (sch Schedule) PatternLabel(loc *time.Location) string {
	if sch.Kind == KindSekali {
		if t, err := time.Parse(time.RFC3339, sch.StartTime); err == nil {
			return "Sekali · " + formatZona(t, loc)
		}
		return "Sekali · " + sch.StartTime
	}
	// Jam dinding harian di zona aplikasi: label zona dari tanggal
	// hari ini di loc (singkatan bisa beda antar musim DST; jam
	// dindingnya sendiri yang tetap).
	now := time.Now().In(loc)
	zone := now.Format("MST")
	clock := strings.Replace(sch.StartTime, ":", ".", 1)
	return fmt.Sprintf("%s · %s %s", DaysLabel(sch.Days), clock, zone)
}

// DurationLabel "45 menit" / "2 jam" / "2 jam 30 menit" / "3 hari".
func DurationLabel(minutes int) string {
	switch {
	case minutes < 60:
		return fmt.Sprintf("%d menit", minutes)
	case minutes%(24*60) == 0 && minutes >= 24*60:
		return fmt.Sprintf("%d hari", minutes/(24*60))
	case minutes%60 == 0:
		return fmt.Sprintf("%d jam", minutes/60)
	default:
		return fmt.Sprintf("%d jam %d menit", minutes/60, minutes%60)
	}
}

// occurrenceAfter awal jendela pertama pola ini sesudah after
// (strict), atau pada/sesudah after bila inclusive. Harian dihitung
// di loc: jam dinding tetap, instant-nya mengikuti offset zona pada
// tanggal itu (termasuk zona beda offset/DST).
func (p pattern) occurrenceAfter(loc *time.Location, after time.Time,
	inclusive bool) (time.Time, bool) {
	if p.kind == KindSekali {
		t, err := time.Parse(time.RFC3339, p.start)
		if err != nil {
			return time.Time{}, false
		}
		if t.After(after) || (inclusive && t.Equal(after)) {
			return t, true
		}
		return time.Time{}, false
	}
	hour, minute, err := parseClock(p.start)
	if err != nil {
		return time.Time{}, false
	}
	base := after.In(loc)
	for offset := 0; offset <= 8; offset++ {
		day := time.Date(base.Year(), base.Month(), base.Day()+offset,
			0, 0, 0, 0, loc)
		if p.days&dayBit(day.Weekday()) == 0 {
			continue
		}
		candidate := time.Date(day.Year(), day.Month(), day.Day(),
			hour, minute, 0, 0, loc)
		if candidate.After(after) || (inclusive && candidate.Equal(after)) {
			return candidate, true
		}
	}
	return time.Time{}, false
}

// latestOccurrence awal jendela terakhir pola ini pada/sebelum now,
// bila ada. Untuk aturan terlewat saat buat/aktifkan/perbaiki:
// occurrence yang baru saja tiba (≤10 menit) mulai sisa durasi.
func (p pattern) latestOccurrence(loc *time.Location,
	now time.Time) (time.Time, bool) {
	if p.kind == KindSekali {
		t, err := time.Parse(time.RFC3339, p.start)
		if err != nil || t.After(now) {
			return time.Time{}, false
		}
		return t, true
	}
	hour, minute, err := parseClock(p.start)
	if err != nil {
		return time.Time{}, false
	}
	base := now.In(loc)
	for offset := 0; offset >= -8; offset-- {
		day := time.Date(base.Year(), base.Month(), base.Day()+offset,
			0, 0, 0, 0, loc)
		if p.days&dayBit(day.Weekday()) == 0 {
			continue
		}
		candidate := time.Date(day.Year(), day.Month(), day.Day(),
			hour, minute, 0, 0, loc)
		if !candidate.After(now) {
			return candidate, true
		}
	}
	return time.Time{}, false
}

// NextRun awal jendela berikutnya pola jadwal ini sesudah after,
// di zona aplikasi loc. Sekali yang sudah lewat tidak punya run
// berikutnya.
func NextRun(sch Schedule, after time.Time, loc *time.Location) (time.Time, bool) {
	return sch.pattern().occurrenceAfter(loc, after, false)
}

type window struct{ start, end time.Time }

// windowsOverlapping jendela pola ini yang beririsan dengan [from, to).
func (p pattern) windowsOverlapping(loc *time.Location,
	from, to time.Time) []window {
	dur := time.Duration(p.duration) * time.Minute
	if p.kind == KindSekali {
		t, err := time.Parse(time.RFC3339, p.start)
		if err != nil {
			return nil
		}
		w := window{t, t.Add(dur)}
		if w.start.Before(to) && from.Before(w.end) {
			return []window{w}
		}
		return nil
	}
	hour, minute, err := parseClock(p.start)
	if err != nil {
		return nil
	}
	// Jendela bisa mulai sebelum from dan menyeberang masuk
	// (lintas tengah malam / durasi panjang).
	first := from.Add(-dur - 48*time.Hour).In(loc)
	last := to.In(loc)
	var out []window
	for day := time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, loc); !day.After(last); day = day.AddDate(0, 0, 1) {
		if p.days&dayBit(day.Weekday()) == 0 {
			continue
		}
		start := time.Date(day.Year(), day.Month(), day.Day(),
			hour, minute, 0, 0, loc)
		w := window{start, start.Add(dur)}
		if w.start.Before(to) && from.Before(w.end) {
			out = append(out, w)
		}
	}
	return out
}

// runnableWindows jendela pola ini yang beririsan dengan [from, to)
// dan benar-benar akan jalan: occurrence mulai pada/sesudah first
// (occurrence pertama yang akan jalan). Occurrence sebelum first
// sudah lewat >10 menit / sudah diproses, jadi tidak dihitung
// tabrakan. first nil = pola tidak punya jendela yang akan jalan
// (sekali selesai/terlewat).
func (p pattern) runnableWindows(loc *time.Location, first *time.Time,
	from, to time.Time) []window {
	if first == nil {
		return nil
	}
	var out []window
	for _, w := range p.windowsOverlapping(loc, from, to) {
		if !w.start.Before(*first) {
			out = append(out, w)
		}
	}
	return out
}

func windowsOverlap(a, b window) bool {
	return a.start.Before(b.end) && b.start.Before(a.end)
}

// overlapsRunnable true bila ada jendela yang benar-benar akan jalan
// dari kedua pola yang tumpang tindih. aFirst/bFirst occurrence
// pertama masing-masing pola yang akan jalan (nil = tidak ada).
// Jendela lawan yang sedang berjalan dinilai checkRunningWindow,
// bukan di sini, supaya pesannya menyebut jendela berjalan itu.
// Dua harian diperiksa setahun ke depan
// dari occurrence runnable terawal (pola mingguan + transisi DST
// tahunan tercakup; jendela bersentuhan persis di ujung tidak
// tabrakan). Sekali diperiksa persis terhadap jendelanya.
func overlapsRunnable(a pattern, aFirst *time.Time,
	b pattern, bFirst *time.Time, loc *time.Location) bool {
	if aFirst == nil {
		return false
	}
	aDur := time.Duration(a.duration) * time.Minute
	// Jendela tunggal lawan: sekali yang akan jalan.
	var bSingles []window
	if b.kind == KindSekali && bFirst != nil {
		bSingles = append(bSingles,
			window{*bFirst, bFirst.Add(time.Duration(b.duration) * time.Minute)})
	}
	if a.kind == KindSekali {
		aw := window{*aFirst, aFirst.Add(aDur)}
		for _, bw := range bSingles {
			if windowsOverlap(aw, bw) {
				return true
			}
		}
		if b.kind == KindHarian {
			for _, bw := range b.runnableWindows(loc, bFirst, aw.start, aw.end) {
				if windowsOverlap(aw, bw) {
					return true
				}
			}
		}
		return false
	}
	for _, bw := range bSingles {
		for _, aw := range a.runnableWindows(loc, aFirst, bw.start, bw.end) {
			if windowsOverlap(aw, bw) {
				return true
			}
		}
	}
	if b.kind != KindHarian || bFirst == nil {
		return false
	}
	from := *aFirst
	if bFirst.Before(from) {
		from = *bFirst
	}
	to := from.AddDate(1, 0, 2)
	bWindows := b.runnableWindows(loc, bFirst, from, to)
	for _, aw := range a.runnableWindows(loc, aFirst, from, to) {
		for _, bw := range bWindows {
			if windowsOverlap(aw, bw) {
				return true
			}
		}
	}
	return false
}

// ---------- baca/tulis DB ----------

const scheduleCols = `s.id, s.stream_id, COALESCE(st.name, ''),
	s.kind, s.start_time, s.duration_minutes, s.days, s.enabled,
	s.next_run_at, s.window_start_at, s.window_end_at,
	s.window_stream_id, s.window_run_id, s.window_state,
	s.play_mode, s.title_playlist_id, s.thumbnail_playlist_id, s.folder_id,
	s.title_group_disabled, s.thumbnail_group_disabled`

const scheduleJoins = `FROM schedules s
	LEFT JOIN streams st ON st.id = s.stream_id`

func scanSchedule(row interface{ Scan(...any) error }) (Schedule, error) {
	var sch Schedule
	var enabled int
	var nextRun, winStart, winEnd sql.NullString
	var winStream, winRun, titleID, thumbID, folderID sql.NullInt64
	var titleDisabled, thumbDisabled int
	err := row.Scan(&sch.ID, &sch.StreamID, &sch.StreamName,
		&sch.Kind, &sch.StartTime, &sch.DurationMinutes, &sch.Days,
		&enabled, &nextRun, &winStart, &winEnd,
		&winStream, &winRun, &sch.WindowState,
		&sch.PlayMode, &titleID, &thumbID, &folderID,
		&titleDisabled, &thumbDisabled)
	if err != nil {
		return Schedule{}, err
	}
	sch.Enabled = enabled == 1
	parse := func(ns sql.NullString) *time.Time {
		if !ns.Valid {
			return nil
		}
		t, err := time.Parse(time.RFC3339, ns.String)
		if err != nil {
			return nil
		}
		return &t
	}
	sch.NextRunAt = parse(nextRun)
	sch.WindowStartAt = parse(winStart)
	sch.WindowEndAt = parse(winEnd)
	if winStream.Valid {
		sch.WindowStreamID = winStream.Int64
	}
	if winRun.Valid {
		sch.WindowRunID = winRun.Int64
	}
	if titleID.Valid {
		sch.TitlePlaylistID = titleID.Int64
	}
	if thumbID.Valid {
		sch.ThumbnailPlaylistID = thumbID.Int64
	}
	if folderID.Valid {
		sch.FolderID = folderID.Int64
	}
	sch.TitleGroupDisabled = titleDisabled == 1
	sch.ThumbnailGroupDisabled = thumbDisabled == 1
	return sch, nil
}

// List semua jadwal: aktif dulu, run berikutnya terdekat dulu.
func (s *Service) List() ([]Schedule, error) {
	rows, err := s.db.Query(`SELECT ` + scheduleCols + ` ` + scheduleJoins + `
		ORDER BY s.enabled DESC, (s.next_run_at IS NULL),
		         s.next_run_at, s.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Schedule
	for rows.Next() {
		sch, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sch)
	}
	return out, rows.Err()
}

// Get satu jadwal.
func (s *Service) Get(id int64) (Schedule, error) {
	sch, err := scanSchedule(s.db.QueryRow(
		`SELECT `+scheduleCols+` `+scheduleJoins+` WHERE s.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Schedule{}, ErrNotFound
	}
	return sch, err
}

func formatPtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

// persist menulis seluruh keadaan jadwal (pemanggil memegang mu,
// jadi tidak ada penulis lain yang tertimpa).
func (s *Service) persist(sch *Schedule) error {
	enabled := 0
	if sch.Enabled {
		enabled = 1
	}
	_, err := s.db.Exec(`UPDATE schedules SET
		stream_id = ?, kind = ?, start_time = ?, duration_minutes = ?,
		days = ?, enabled = ?, next_run_at = ?,
		window_start_at = ?, window_end_at = ?, window_stream_id = ?,
		window_run_id = ?, window_state = ?, play_mode = ?,
		title_playlist_id = ?, thumbnail_playlist_id = ?, folder_id = ?,
		title_group_disabled = ?, thumbnail_group_disabled = ?,
		updated_at = ?
		WHERE id = ?`,
		sch.StreamID, sch.Kind, sch.StartTime, sch.DurationMinutes,
		sch.Days, enabled, formatPtr(sch.NextRunAt),
		formatPtr(sch.WindowStartAt), formatPtr(sch.WindowEndAt),
		nullID(sch.WindowStreamID), nullID(sch.WindowRunID),
		sch.WindowState, sch.PlayMode,
		nullID(sch.TitlePlaylistID), nullID(sch.ThumbnailPlaylistID),
		nullID(sch.FolderID),
		boolInt(sch.TitleGroupDisabled), boolInt(sch.ThumbnailGroupDisabled),
		s.nowFn().UTC().Format(time.RFC3339), sch.ID)
	if err != nil {
		log.Printf("scheduler: simpan jadwal %d: %v", sch.ID, err)
	}
	return err
}

// ---------- validasi + buat/edit/aktif/hapus ----------

// validateInput memeriksa Input dan mengembalikan pola + nama stream.
// existing non-nil saat edit (untuk pengecualian jadwal sekali yang
// sedang live: tanggal+jamnya yang sudah lewat boleh dipertahankan).
func (s *Service) validateInput(in Input, existing *Schedule,
	now time.Time) (pattern, string, error) {
	if in.StreamID <= 0 {
		return pattern{}, "", &ErrValidation{
			"Pilih stream dulu. Belum ada stream? Buat dulu di halaman Live."}
	}
	var streamName string
	err := s.db.QueryRow(`SELECT name FROM streams WHERE id = ?`,
		in.StreamID).Scan(&streamName)
	if errors.Is(err, sql.ErrNoRows) {
		return pattern{}, "", &ErrValidation{
			"Stream yang dipilih tidak ditemukan. Muat ulang halaman lalu pilih lagi."}
	}
	if err != nil {
		return pattern{}, "", err
	}
	switch in.PlayMode {
	case "", "loop-urut", "loop-acak", "tanpa-loop":
	default:
		return pattern{}, "", &ErrValidation{
			"Mode putar jadwal harus ikut stream, Loop/Urut, Loop/Acak, atau Tanpa Loop."}
	}
	for _, grup := range []struct {
		id       int64
		kind     string
		apa      string
		disabled bool
	}{
		{in.TitlePlaylistID, "judul", "Grup judul", in.TitleGroupDisabled},
		{in.ThumbnailPlaylistID, "thumbnail", "Grup thumbnail", in.ThumbnailGroupDisabled},
	} {
		if grup.disabled || grup.id <= 0 {
			continue
		}
		var kind string
		err := s.db.QueryRow(`SELECT kind FROM playlists WHERE id = ?`,
			grup.id).Scan(&kind)
		if errors.Is(err, sql.ErrNoRows) {
			return pattern{}, "", &ErrValidation{
				grup.apa + " yang dipilih tidak ditemukan. Muat ulang halaman lalu pilih lagi."}
		}
		if err != nil {
			return pattern{}, "", err
		}
		if kind != grup.kind {
			return pattern{}, "", &ErrValidation{
				grup.apa + " yang dipilih bukan grup " + grup.kind + "."}
		}
		// Grup kosong / item tidak layak batas YouTube API tidak
		// bisa dipilih: ditolak saat simpan menyebut itemnya,
		// bukan macet gagal berulang saat rotasi tiba di item itu.
		if err := playlists.ValidateGroupItems(s.db, grup.id, grup.kind); err != nil {
			var ev *playlists.ErrValidation
			if errors.As(err, &ev) {
				return pattern{}, "", &ErrValidation{ev.Message}
			}
			return pattern{}, "", err
		}
	}
	if in.DurationMinutes <= 0 {
		return pattern{}, "", &ErrValidation{
			"Durasi harus lebih dari 0 menit."}
	}
	switch in.Kind {
	case KindSekali:
		if in.DurationMinutes > maxDurationSekali {
			return pattern{}, "", &ErrValidation{
				"Durasi jadwal sekali maksimal 7 hari (10080 menit)."}
		}
		if in.OnceAt.IsZero() {
			return pattern{}, "", &ErrValidation{
				"Isi tanggal dan jam mulai jadwal sekali."}
		}
		// Menit yang sedang berjalan masih boleh (form presisi
		// menit, jam mulai beberapa detik lalu = mulai sekarang).
		keepLive := existing != nil && existing.Kind == KindSekali &&
			existing.WindowState == WindowBerjalan &&
			existing.WindowStartAt != nil &&
			in.OnceAt.Equal(*existing.WindowStartAt)
		if !keepLive && in.OnceAt.Before(now.Add(-time.Minute)) {
			return pattern{}, "", &ErrValidation{
				"Tanggal dan jam jadwal sekali sudah lewat. Pilih waktu yang akan datang."}
		}
		return pattern{kind: KindSekali,
			start:    in.OnceAt.UTC().Format(time.RFC3339),
			duration: in.DurationMinutes, days: 127}, streamName, nil
	case KindHarian:
		if in.DurationMinutes > maxDurationHarian {
			return pattern{}, "", &ErrValidation{
				"Durasi jadwal harian maksimal 24 jam (1440 menit). Untuk live lebih panjang dari sehari, pakai jadwal sekali atau durasi 24 jam tiap hari."}
		}
		if _, _, err := parseClock(in.Clock); err != nil {
			return pattern{}, "", &ErrValidation{
				"Jam mulai harus format 24 jam, contoh 19.30 ditulis 19:30."}
		}
		if in.Days < 1 || in.Days > 127 {
			return pattern{}, "", &ErrValidation{
				"Pilih minimal satu hari untuk jadwal harian."}
		}
		return pattern{kind: KindHarian, start: in.Clock,
			duration: in.DurationMinutes, days: in.Days}, streamName, nil
	default:
		return pattern{}, "", &ErrValidation{
			"Jenis jadwal harus sekali atau harian."}
	}
}

// firstRunnableExisting occurrence pertama jadwal existing yang
// benar-benar akan jalan, nil bila tidak ada. Ini yang membedakan
// jendela masa lalu yang tidak akan jalan lagi dari yang masih
// akan jalan:
//   - sekali selesai/terlewat >10 menit (termasuk tetap enabled
//     next_run NULL terminal): nil, tidak menghalangi jadwal lain;
//   - sekali masa depan (termasuk data lama next_run NULL) dan
//     sekali ≤10 menit lewat yang belum diproses: jam mulainya,
//     tick akan menjalankannya (sisa durasi);
//   - harian: occurrence ≤10 menit lewat yang belum diproses, atau
//     occurrence masa depan berikutnya; occurrence terlewat >10
//     menit yang belum di-tick akan dilewati, bukan jalan;
//   - jendela sedang berjalan: occurrence berikutnya sesudah
//     jendela ini (next_run tersimpan); jendela berjalannya sendiri
//     dinilai terpisah oleh currentRunnableWindow.
func firstRunnableExisting(sch Schedule, loc *time.Location,
	now time.Time) *time.Time {
	if sch.WindowState == WindowBerjalan {
		if sch.NextRunAt != nil {
			return sch.NextRunAt
		}
		return repairNextRun(&sch, loc, now)
	}
	if sch.Kind == KindSekali {
		t, err := time.Parse(time.RFC3339, sch.StartTime)
		if err != nil {
			return nil
		}
		if t.After(now) {
			return &t
		}
		processed := sch.WindowStartAt != nil &&
			sch.WindowStartAt.Equal(t)
		end := t.Add(time.Duration(sch.DurationMinutes) * time.Minute)
		if !processed && now.Sub(t) <= LateTolerance && now.Before(end) {
			return &t
		}
		return nil
	}
	return computeNextRun(sch.pattern(), &sch, loc, now)
}

// windowWillRun true bila jendela berjalan jadwal ini masih akan
// jalan: run-nya benar-benar live, atau terputus server berhenti /
// crash dan tick akan me-resume sisa durasinya. Jendela yang isinya
// sudah selesai alami, gagal, atau diambil alih manual tapi belum
// di-tick tidak akan jalan lagi, jadi tidak menghalangi.
func (s *Service) windowWillRun(other Schedule, now time.Time) bool {
	snap, err := s.engine.Snapshot(other.WindowStreamID)
	if err == nil && snap.Status.Active() {
		return snap.ScheduleID != nil && *snap.ScheduleID == other.ID
	}
	if errors.Is(err, engine.ErrNotFound) {
		return false
	}
	run, found := s.windowRun(&other)
	if !found {
		// Crash di antara penanda dan start: resume hanya bila
		// masih dalam toleransi terlewat (sama seperti tick).
		return other.WindowStartAt != nil &&
			now.Sub(*other.WindowStartAt) <= LateTolerance
	}
	if run.result == "" {
		return true // crash, run terbuka: resume sisa durasi
	}
	return run.result == "dihentikan" &&
		strings.HasPrefix(run.reason, "Server berhenti")
}

// currentRunnableWindow jendela berjalan lawan pada stream ini yang
// masih akan jalan (live/resume), nil bila tidak ada/sudah tidak
// akan jalan.
func (s *Service) currentRunnableWindow(other Schedule, streamID int64,
	now time.Time) *window {
	if other.WindowState != WindowBerjalan ||
		other.WindowStreamID != streamID ||
		other.WindowStartAt == nil || other.WindowEndAt == nil ||
		!now.Before(*other.WindowEndAt) ||
		!s.windowWillRun(other, now) {
		return nil
	}
	return &window{*other.WindowStartAt, *other.WindowEndAt}
}

// destinationIDOf tujuan kandidat: override edit (stream akan
// dipindah tujuan) atau tujuan stream saat ini.
func (s *Service) destinationIDOf(streamID, override int64) (int64, error) {
	if override > 0 {
		return override, nil
	}
	var destID int64
	err := s.db.QueryRow(`SELECT destination_id FROM streams WHERE id = ?`,
		streamID).Scan(&destID)
	return destID, err
}

// checkOverlap menolak pola aktif yang jendela runnable-nya
// menabrak jadwal aktif lain untuk stream yang sama atau stream
// lain di tujuan yang sama. Ditegakkan di semua jalur buat/edit/
// lanjutkan jadwal aktif; jadwal dijeda tidak menghalangi dan
// tidak dicek sampai dilanjutkan.
// existing jadwal kandidat saat edit/aktifkan (nil saat buat):
// occurrence kandidat pertama yang akan jalan dihitung seperti
// next_run-nya, jadi occurrence hari ini yang sudah lewat >10
// menit tidak dihitung. Pesan menyebut jadwal lawannya.
func (s *Service) checkOverlap(streamID int64, p pattern, excludeID int64,
	existing *Schedule, loc *time.Location, now time.Time,
	destinationOverride int64) error {
	aFirst := computeNextRun(p, existing, loc, now)
	if aFirst == nil {
		return nil // kandidat tidak punya jendela yang akan jalan
	}
	destID, err := s.destinationIDOf(streamID, destinationOverride)
	if err != nil {
		return err
	}
	cond := `(s.stream_id = ? OR st.destination_id = ?)`
	args := []any{excludeID, streamID, destID}
	rows, err := s.db.Query(`SELECT `+scheduleCols+` `+scheduleJoins+`
		WHERE s.enabled = 1 AND s.id <> ? AND `+cond, args...)
	if err != nil {
		return err
	}
	var others []Schedule
	for rows.Next() {
		sch, err := scanSchedule(rows)
		if err != nil {
			rows.Close()
			return err
		}
		others = append(others, sch)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, other := range others {
		if overlapsRunnable(p, aFirst, other.pattern(),
			firstRunnableExisting(other, loc, now), loc) {
			return &ErrValidation{fmt.Sprintf(
				"Jadwal ini bertabrakan dengan jadwal stream “%s” yang sudah ada: %s, durasi %s. "+
					"Satu tujuan hanya boleh dipakai satu live bersamaan. Ubah jam, durasi, atau harinya supaya tidak tumpang tindih.",
				other.StreamName, other.PatternLabel(loc),
				DurationLabel(other.DurationMinutes))}
		}
	}
	return nil
}

// checkRunningWindow menolak pola aktif yang jendela runnable-nya
// jatuh di dalam jendela jadwal stream sama/satu tujuan yang
// sedang berjalan.
// Pattern overlap saja tidak cukup: jadwal pemilik jendela bisa
// sudah diedit menjauh (polanya tidak lagi bertabrakan) padahal
// jendelanya masih live sampai akhir snapshot-nya. Sebaliknya
// occurrence kandidat yang sudah lewat >10 menit tidak akan jalan
// hari ini, jadi tidak dihitung walau jendelanya tumpang tindih
// jendela berjalan. Jadwal itu sendiri (excludeID) dikecualikan;
// edit sekali di dalam jendela sendiri ditolak terpisah di Update.
func (s *Service) checkRunningWindow(streamID int64, p pattern,
	excludeID int64, existing *Schedule, loc *time.Location,
	now time.Time, destinationOverride int64) error {
	aFirst := computeNextRun(p, existing, loc, now)
	if aFirst == nil {
		return nil
	}
	destID, err := s.destinationIDOf(streamID, destinationOverride)
	if err != nil {
		return err
	}
	cond := `(s.window_stream_id = ?
	       OR s.window_stream_id IN (SELECT id FROM streams
	           WHERE destination_id = ?))`
	args := []any{excludeID, streamID, destID}
	rows, err := s.db.Query(`SELECT `+scheduleCols+` `+scheduleJoins+`
		WHERE s.window_state = 'berjalan' AND s.id <> ? AND `+cond, args...)
	if err != nil {
		return err
	}
	var others []Schedule
	for rows.Next() {
		sch, err := scanSchedule(rows)
		if err != nil {
			rows.Close()
			return err
		}
		others = append(others, sch)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, other := range others {
		current := s.currentRunnableWindow(other, other.WindowStreamID, now)
		if current == nil {
			continue
		}
		for _, w := range p.runnableWindows(loc, aFirst,
			current.start, current.end) {
			if windowsOverlap(w, *current) {
				return &ErrValidation{fmt.Sprintf(
					"Jadwal ini jatuh di dalam jendela jadwal stream “%s” yang sedang berjalan sampai %s. "+
						"Satu tujuan hanya boleh dipakai satu live bersamaan. Pilih jam sesudah jendela itu berakhir atau tunggu sampai selesai.",
					other.StreamName, formatZona(current.end, loc))}
			}
		}
	}
	return nil
}

// computeNextRun run berikutnya untuk jadwal yang baru dibuat/
// diubah/diaktifkan. Jendela yang sedang berjalan tidak diganggu:
// occurrence berikutnya harus mulai pada/sesudah akhir jendela itu
// dan sesudah sekarang, jadi edit berlaku run berikutnya.
func computeNextRun(p pattern, existing *Schedule, loc *time.Location,
	now time.Time) *time.Time {
	if existing != nil && existing.WindowState == WindowBerjalan &&
		existing.WindowEndAt != nil {
		// Pola jam/hari tidak berubah: occurrence berikutnya adalah
		// occurrence sesudah awal jendela ini, walaupun jatuh di
		// dalam jendela sendiri (harian 24 jam saat DST
		// spring-forward, hari hanya 23 jam). Tick menyatukannya
		// dengan jendela berjalan (perpanjang tanpa celah), bukan
		// melewatinya. Sekali yang dipertahankan tidak punya
		// occurrence berikutnya.
		if existing.WindowStartAt != nil && p.kind == existing.Kind &&
			p.start == existing.StartTime && p.days == existing.Days {
			if t, ok := p.occurrenceAfter(loc, *existing.WindowStartAt, false); ok {
				return &t
			}
			return nil
		}
		after := now
		if end := existing.WindowEndAt.Add(-time.Second); end.After(after) {
			after = end
		}
		if t, ok := p.occurrenceAfter(loc, after, false); ok {
			return &t
		}
		return nil
	}
	// Occurrence yang baru saja tiba (≤10 menit, jendelanya belum
	// berakhir, belum pernah diproses sebagai jendela): mulai sisa
	// durasi, konsisten aturan terlewat. Buat/aktifkan harian
	// beberapa menit sesudah jam mulai tidak lompat besok diam-diam.
	if occ, ok := p.latestOccurrence(loc, now); ok {
		processed := existing != nil && existing.WindowStartAt != nil &&
			existing.WindowStartAt.Equal(occ)
		end := occ.Add(time.Duration(p.duration) * time.Minute)
		if !processed && now.Sub(occ) <= LateTolerance && now.Before(end) {
			return &occ
		}
		if p.kind == KindSekali {
			return nil // sekali sudah lewat
		}
	}
	if p.kind == KindSekali {
		t, err := time.Parse(time.RFC3339, p.start)
		if err != nil || t.Before(now.Add(-time.Minute)) {
			return nil
		}
		return &t
	}
	if t, ok := p.occurrenceAfter(loc, now, false); ok {
		return &t
	}
	return nil
}

// repairNextRun next_run_at untuk jadwal aktif yang nil (data v3
// migrasi 0004 / baris lama): hitung dari pola sekarang. Sekali
// yang sudah lewat dan belum pernah diproses dikembalikan apa
// adanya supaya tick mencatatnya dilewati sekali, bukan hilang
// diam-diam. Nil bila memang tidak ada run berikutnya.
func repairNextRun(sch *Schedule, loc *time.Location,
	now time.Time) *time.Time {
	if sch.WindowState == WindowBerjalan {
		if sch.WindowStartAt != nil {
			if t, ok := sch.pattern().occurrenceAfter(
				loc, *sch.WindowStartAt, false); ok {
				return &t
			}
		}
		return nil
	}
	if next := computeNextRun(sch.pattern(), sch, loc, now); next != nil {
		return next
	}
	if sch.Kind == KindSekali && sch.WindowState == WindowNone {
		if t, err := time.Parse(time.RFC3339, sch.StartTime); err == nil &&
			!t.After(now) {
			return &t
		}
	}
	return nil
}

// CheckInput preflight buat/edit jadwal tanpa mengubah apa pun:
// validasi input + anti-overlap satu tujuan (termasuk tujuan
// kandidat CheckDestinationID). Edit jadwal yang juga mengubah
// stream-nya memanggil ini dulu supaya penolakan tidak
// meninggalkan perubahan sebagian. excludeID 0 = jadwal baru.
func (s *Service) CheckInput(excludeID int64, in Input) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowFn()
	loc, _, err := s.Location()
	if err != nil {
		return err
	}
	var existing *Schedule
	if excludeID > 0 {
		sch, err := s.Get(excludeID)
		if err != nil {
			return err
		}
		existing = &sch
	}
	p, _, err := s.validateInput(in, existing, now)
	if err != nil {
		return err
	}
	if !in.Enabled {
		return nil
	}
	if err := s.checkOverlap(in.StreamID, p, excludeID, existing,
		loc, now, in.CheckDestinationID); err != nil {
		return err
	}
	return s.checkRunningWindow(in.StreamID, p, excludeID, existing,
		loc, now, in.CheckDestinationID)
}

// Create membuat jadwal baru dan menghitung run berikutnya.
func (s *Service) Create(in Input) (Schedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowFn()
	loc, _, err := s.Location()
	if err != nil {
		return Schedule{}, err
	}
	p, streamName, err := s.validateInput(in, nil, now)
	if err != nil {
		return Schedule{}, err
	}
	if in.Enabled {
		if err := s.checkOverlap(in.StreamID, p, 0, nil, loc, now, in.CheckDestinationID); err != nil {
			return Schedule{}, err
		}
		if err := s.checkRunningWindow(in.StreamID, p, 0, nil, loc, now, in.CheckDestinationID); err != nil {
			return Schedule{}, err
		}
	}
	sch := Schedule{
		StreamID: in.StreamID, StreamName: streamName, Kind: p.kind,
		StartTime: p.start, DurationMinutes: p.duration, Days: p.days,
		Enabled: in.Enabled, PlayMode: in.PlayMode,
		TitlePlaylistID:        in.TitlePlaylistID,
		ThumbnailPlaylistID:    in.ThumbnailPlaylistID,
		TitleGroupDisabled:     in.TitleGroupDisabled,
		ThumbnailGroupDisabled: in.ThumbnailGroupDisabled,
		FolderID:               in.FolderID,
	}
	if sch.TitleGroupDisabled {
		sch.TitlePlaylistID = 0
	}
	if sch.ThumbnailGroupDisabled {
		sch.ThumbnailPlaylistID = 0
	}
	if in.Enabled {
		sch.NextRunAt = computeNextRun(p, nil, loc, now)
	}
	enabled := 0
	if in.Enabled {
		enabled = 1
	}
	res, err := s.db.Exec(`INSERT INTO schedules
		(stream_id, kind, start_time, duration_minutes, days, enabled,
		 next_run_at, play_mode, title_playlist_id, thumbnail_playlist_id,
		 folder_id, title_group_disabled, thumbnail_group_disabled)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sch.StreamID, sch.Kind, sch.StartTime, sch.DurationMinutes,
		sch.Days, enabled, formatPtr(sch.NextRunAt), sch.PlayMode,
		nullID(sch.TitlePlaylistID), nullID(sch.ThumbnailPlaylistID),
		nullID(sch.FolderID), boolInt(sch.TitleGroupDisabled),
		boolInt(sch.ThumbnailGroupDisabled))
	if err != nil {
		return Schedule{}, err
	}
	sch.ID, _ = res.LastInsertId()
	return sch, nil
}

// Update mengubah jadwal. Bila jendela sedang berjalan, jendela itu
// (stream, akhir, run) tidak diubah: perubahan berlaku run
// berikutnya. Mengubah aktif menjadi nonaktif lewat edit sama
// seperti menonaktifkan: stream run yang sedang live dihentikan.
func (s *Service) Update(id int64, in Input) (Schedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowFn()
	loc, _, err := s.Location()
	if err != nil {
		return Schedule{}, err
	}
	existing, err := s.Get(id)
	if err != nil {
		return Schedule{}, err
	}
	p, streamName, err := s.validateInput(in, &existing, now)
	if err != nil {
		return Schedule{}, err
	}
	if in.Enabled {
		if err := s.checkOverlap(in.StreamID, p, id, &existing, loc, now, in.CheckDestinationID); err != nil {
			return Schedule{}, err
		}
		if err := s.checkRunningWindow(in.StreamID, p, id, &existing, loc, now, in.CheckDestinationID); err != nil {
			return Schedule{}, err
		}
	}
	sch := existing
	sch.PlayMode = in.PlayMode
	sch.TitlePlaylistID = in.TitlePlaylistID
	sch.ThumbnailPlaylistID = in.ThumbnailPlaylistID
	sch.TitleGroupDisabled = in.TitleGroupDisabled
	sch.ThumbnailGroupDisabled = in.ThumbnailGroupDisabled
	if sch.TitleGroupDisabled {
		sch.TitlePlaylistID = 0
	}
	if sch.ThumbnailGroupDisabled {
		sch.ThumbnailPlaylistID = 0
	}
	if in.FolderID >= 0 {
		sch.FolderID = in.FolderID
	}
	sch.StreamID = in.StreamID
	sch.StreamName = streamName
	sch.Kind = p.kind
	sch.StartTime = p.start
	sch.DurationMinutes = p.duration
	sch.Days = p.days
	if !in.Enabled {
		if err := s.stopWindowRun(&sch, "Jadwal dinonaktifkan"); err != nil {
			return Schedule{}, err
		}
		if sch.WindowState == WindowBerjalan {
			sch.WindowState = WindowSelesai
		}
	}
	sch.Enabled = in.Enabled
	if in.Enabled {
		sch.NextRunAt = computeNextRun(p, &existing, loc, now)
		if sch.NextRunAt == nil {
			// Sekali yang sedang live dan jamnya dipertahankan:
			// occurrence-nya adalah jendela yang sedang berjalan,
			// memang tidak ada run berikutnya.
			keepLive := existing.WindowState == WindowBerjalan &&
				p.kind == KindSekali && existing.WindowStartAt != nil &&
				p.start == existing.WindowStartAt.UTC().Format(time.RFC3339)
			if !keepLive && existing.WindowState == WindowBerjalan &&
				existing.WindowEndAt != nil {
				// Edit jadi sekali di dalam jendela berjalan tidak
				// boleh diterima lalu hilang diam-diam.
				return Schedule{}, &ErrValidation{fmt.Sprintf(
					"Jadwal sekali ini jatuh di dalam jendela yang sedang berjalan sampai %s, jadi tidak akan pernah jalan. "+
						"Pilih tanggal dan jam sesudah jendela itu berakhir, atau nonaktifkan jadwal ini dulu.",
					formatZona(*existing.WindowEndAt, loc))}
			}
			if !keepLive {
				return Schedule{}, &ErrValidation{
					"Jadwal sekali ini sudah lewat, jadi tidak ada run berikutnya. Ubah tanggal dan jamnya ke waktu yang akan datang."}
			}
		}
	} else {
		sch.NextRunAt = nil
	}
	if err := s.persist(&sch); err != nil {
		return Schedule{}, err
	}
	return sch, nil
}

// SetEnabled mengaktifkan/menonaktifkan jadwal. Nonaktif saat live
// menghentikan stream run itu. Aktif menghitung ulang run
// berikutnya (occurrence yang sudah lewat tidak dijalankan susulan)
// dan memeriksa tumpang tindih lagi.
func (s *Service) SetEnabled(id int64, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowFn()
	loc, _, err := s.Location()
	if err != nil {
		return err
	}
	sch, err := s.Get(id)
	if err != nil {
		return err
	}
	if enabled && sch.Enabled {
		// Sudah aktif: jangan hitung ulang run berikutnya yang ada,
		// occurrence yang jatuh tempo tapi belum di-tick bisa
		// terlewat diam-diam. Tapi next_run_at NULL (data v3) wajib
		// diperbaiki, bukan no-op selamanya.
		if sch.NextRunAt == nil {
			if next := repairNextRun(&sch, loc, now); next != nil {
				sch.NextRunAt = next
				return s.persist(&sch)
			}
			if sch.WindowState != WindowBerjalan &&
				sch.Kind == KindSekali {
				return &ErrValidation{
					"Jadwal sekali ini sudah lewat, jadi tidak bisa diaktifkan lagi. Ubah tanggal dan jamnya ke waktu yang akan datang lewat Kelola."}
			}
		}
		return nil
	}
	if enabled {
		if err := s.checkOverlap(sch.StreamID, sch.pattern(), id, &sch, loc, now, 0); err != nil {
			return err
		}
		if err := s.checkRunningWindow(sch.StreamID, sch.pattern(), id, &sch, loc, now, 0); err != nil {
			return err
		}
		sch.Enabled = true
		sch.NextRunAt = computeNextRun(sch.pattern(), &sch, loc, now)
		if sch.NextRunAt == nil && sch.WindowState != WindowBerjalan {
			return &ErrValidation{
				"Jadwal sekali ini sudah lewat, jadi tidak bisa diaktifkan lagi. Ubah tanggal dan jamnya ke waktu yang akan datang lewat Kelola."}
		}
	} else {
		if err := s.stopWindowRun(&sch, "Jadwal dinonaktifkan"); err != nil {
			return err
		}
		if sch.WindowState == WindowBerjalan {
			sch.WindowState = WindowSelesai
		}
		sch.Enabled = false
		sch.NextRunAt = nil
	}
	return s.persist(&sch)
}

// Delete menghapus jadwal. Bila run-nya sedang live, stream run itu
// dihentikan dulu. Riwayat run tetap ada (runs.schedule_id jadi
// NULL, migrasi 0004).
func (s *Service) Delete(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sch, err := s.Get(id)
	if err != nil {
		return err
	}
	if err := s.stopWindowRun(&sch, "Jadwal dihapus"); err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM schedules WHERE id = ?`, id)
	return err
}

// stopWindowRun menghentikan stream pemilik jendela bila run
// jendela ini yang sedang aktif. Stop kondisional per
// generasi/run/owner/jadwal: restart manual yang selesai selagi
// stop ini antre tidak ikut dibunuh (stop manual menang). Stream
// yang sudah diambil alih manual tidak disentuh dan jendela
// ditandai dihentikan-manual. Run terbuka basi (crash) ditutup
// jujur. No-op bila tidak ada jendela berjalan.
func (s *Service) stopWindowRun(sch *Schedule, reason string) error {
	if sch.WindowState != WindowBerjalan {
		return nil
	}
	now := s.nowFn()
	if sch.WindowStreamID <= 0 {
		s.closeZombieRuns(sch, now, 0)
		return nil
	}
	snap, err := s.engine.Snapshot(sch.WindowStreamID)
	if err != nil || !snap.Status.Active() {
		s.closeZombieRuns(sch, now, 0)
		return nil // stream sudah tidak jalan / sudah dihapus
	}
	runID, own := s.openRun(sch.ID, sch.WindowStreamID)
	if !own || snap.RunID != runID {
		// Diambil alih manual (atau run jadwalnya zombie sesudah
		// crash dan siaran sekarang run manual): jangan sentuh.
		sch.WindowState = WindowDihentikanManual
		s.closeZombieRuns(sch, now, snap.RunID)
		return nil
	}
	err = s.engine.StopIfCurrent(sch.WindowStreamID, reason,
		engine.StopExpectation{
			Generation: snap.Generation, RunID: runID,
			Owner: snap.Owner, ScheduleID: &sch.ID,
		})
	if errors.Is(err, engine.ErrRunChanged) {
		sch.WindowState = WindowDihentikanManual
		s.closeZombieRuns(sch, now, 0)
		return nil
	}
	if err != nil {
		return err
	}
	s.closeZombieRuns(sch, now, 0)
	return nil
}

// closeZombieRuns menutup run terbuka milik jadwal ini yang
// prosesnya sudah tidak ada (server crash/berhenti sebelum run
// ditutup, stream pemilik terhapus, jendela berakhir sebelum
// server nyala lagi): hasil dihentikan, alasan "Server berhenti".
// exceptRunID run yang benar-benar masih jalan tidak disentuh.
// Tanpa ini riwayat punya run result NULL selamanya (zombie).
func (s *Service) closeZombieRuns(sch *Schedule, now time.Time,
	exceptRunID int64) {
	if _, err := s.db.Exec(`UPDATE runs SET
		finished_at = ?, result = 'dihentikan',
		error_message = 'Server berhenti'
		WHERE schedule_id = ? AND result IS NULL AND id <> ?`,
		now.UTC().Format(time.RFC3339), sch.ID, exceptRunID); err != nil {
		log.Printf("scheduler: tutup run zombie jadwal %d: %v", sch.ID, err)
	}
}

// ---------- runs: baca + catat dilewati ----------

// openRun run terbuka milik jadwal ini pada stream itu, bila ada.
func (s *Service) openRun(scheduleID, streamID int64) (int64, bool) {
	var id int64
	err := s.db.QueryRow(`SELECT id FROM runs
		WHERE schedule_id = ? AND stream_id = ? AND result IS NULL
		ORDER BY id DESC LIMIT 1`, scheduleID, streamID).Scan(&id)
	if err != nil {
		return 0, false
	}
	return id, true
}

type runRow struct {
	id     int64
	result string
	reason string
}

// windowRun run persis jendela ini (window_run_id), bila ada.
func (s *Service) windowRun(sch *Schedule) (runRow, bool) {
	if sch.WindowRunID <= 0 {
		return runRow{}, false
	}
	var r runRow
	var result sql.NullString
	err := s.db.QueryRow(`SELECT id, result, error_message FROM runs
		WHERE id = ?`, sch.WindowRunID).Scan(&r.id, &result, &r.reason)
	if err != nil {
		return runRow{}, false
	}
	r.result = result.String
	return r, true
}

// recordDilewati mencatat run yang tidak dijalankan ke riwayat:
// started_at = jam terjadwalnya, finished_at sama, result
// 'dilewati', alasan + peringatan kesiapan saat itu. Stream yang
// tercatat adalah pemilik jendela (bisa beda dari stream jadwal
// sekarang bila jadwal diedit saat live).
func (s *Service) recordDilewati(sch *Schedule, streamID int64,
	start time.Time, reason string, warnings []string) {
	streamName := sch.StreamName
	var streamArg any = streamID
	var name, platform, playMode string
	var streamFolder sql.NullInt64
	if err := s.db.QueryRow(`SELECT s.name, COALESCE(d.platform, 'custom'),
		s.play_mode, s.folder_id FROM streams s
		LEFT JOIN destinations d ON d.id = s.destination_id
		WHERE s.id = ?`, streamID).
		Scan(&name, &platform, &playMode, &streamFolder); err == nil {
		streamName = name
	} else {
		// Stream sudah terhapus: catat tanpa stream_id (FK), nama
		// snapshot tetap terbaca di riwayat.
		streamArg = nil
		if streamID != sch.StreamID {
			streamName = "Stream terhapus"
		}
	}
	if sch.PlayMode != "" {
		playMode = sch.PlayMode
	}
	var folderArg any
	if sch.FolderID > 0 {
		folderArg = sch.FolderID
	} else if streamFolder.Valid {
		folderArg = streamFolder.Int64
	}
	res, err := s.db.Exec(`INSERT INTO runs
		(stream_id, stream_name, schedule_id, owner, started_at,
		 finished_at, result, error_message, warning,
		 folder_id, platform, play_mode)
		VALUES (?, ?, ?, 'jadwal', ?, ?, 'dilewati', ?, ?, ?, ?, ?)`,
		streamArg, streamName, sch.ID,
		start.UTC().Format(time.RFC3339),
		start.UTC().Format(time.RFC3339),
		reason, strings.Join(warnings, " "),
		folderArg, platform, playMode)
	if err != nil {
		log.Printf("scheduler: catat dilewati jadwal %d: %v", sch.ID, err)
		return
	}
	if id, err := res.LastInsertId(); err == nil {
		sch.WindowRunID = id
	}
}

// warningsFor peringatan kesiapan stream; error dicatat log dan
// dianggap tidak ada peringatan (jadwal tetap jalan, engine yang
// menolak bila memang tidak bisa live).
func (s *Service) warningsFor(streamID int64) []string {
	warnings, err := s.warnings(streamID)
	if err != nil {
		log.Printf("scheduler: peringatan stream %d: %v", streamID, err)
		return nil
	}
	return warnings
}

// startErrorReason alasan run jadwal dilewati dari error engine,
// aman tampil (tanpa stream key).
func startErrorReason(err error) string {
	var ev *engine.ErrValidation
	switch {
	case errors.Is(err, engine.ErrAlreadyActive):
		return "Stream sudah berjalan saat jam jadwal tiba, jadi run jadwal ini dilewati."
	case errors.Is(err, engine.ErrDestinationBusy):
		msg := strings.TrimPrefix(err.Error(),
			engine.ErrDestinationBusy.Error()+": ")
		if msg == "" || msg == err.Error() {
			return "Run jadwal ini dilewati karena tujuan sedang dipakai stream lain."
		}
		return "Run jadwal ini dilewati karena " +
			strings.ToLower(msg[:1]) + msg[1:]
	case errors.As(err, &ev):
		return ev.Message + " Run jadwal ini dilewati."
	case errors.Is(err, engine.ErrNotFound):
		return "Stream jadwal ini tidak ditemukan, jadi run jadwal ini dilewati."
	case errors.Is(err, engine.ErrClosed):
		return "Server sedang berhenti saat jam jadwal tiba, jadi run jadwal ini dilewati."
	default:
		log.Printf("scheduler: start stream gagal: %v", err)
		return "Stream tidak bisa dimulai saat jam jadwal tiba, jadi run jadwal ini dilewati. Cek halaman Live untuk detailnya."
	}
}

// ---------- tick ----------

// Tick satu putaran scheduler: proses jendela berjalan (durasi
// habis, stop manual, selesai alami, gagal, lanjut sesudah restart)
// dan jendela yang jatuh tempo (mulai / dilewati). Dipanggil
// goroutine Start tiap 15 detik; tes memanggilnya langsung dengan
// clock palsu.
func (s *Service) Tick() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowFn()
	loc, _, err := s.Location()
	if err != nil {
		log.Printf("scheduler: timezone aplikasi: %v", err)
		return
	}
	s.processStopAt(now)
	s.closeDisabledZombieRuns(now)
	rows, err := s.db.Query(`SELECT ` + scheduleCols + ` ` + scheduleJoins + `
		WHERE s.enabled = 1 ORDER BY s.id`)
	if err != nil {
		log.Printf("scheduler: baca jadwal: %v", err)
		return
	}
	var list []Schedule
	for rows.Next() {
		sch, err := scanSchedule(rows)
		if err != nil {
			rows.Close()
			log.Printf("scheduler: baca jadwal: %v", err)
			return
		}
		list = append(list, sch)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		log.Printf("scheduler: baca jadwal: %v", err)
		return
	}
	for i := range list {
		s.process(&list[i], now, loc)
	}
}

// StopAtReason alasan run berhenti karena Ubah Stop user.
const StopAtReason = "Berhenti sesuai waktu stop yang diubah"

// processStopAt menghentikan run yang waktu stop-nya diubah user
// (Ubah Stop) dan sudah tiba. Terikat run persisnya: penanda basi
// (run sudah berganti/berhenti) dibersihkan tanpa menyentuh run
// sekarang, jadi restart manual tidak ikut dibunuh waktu stop
// lama. Stop kondisional per generasi/run/owner/jadwal seperti
// stop scheduler lain.
func (s *Service) processStopAt(now time.Time) {
	rows, err := s.db.Query(`SELECT id, stop_at, stop_run_id FROM streams
		WHERE stop_at IS NOT NULL AND stop_at <= ?
		ORDER BY id`, now.UTC().Format(time.RFC3339))
	if err != nil {
		log.Printf("scheduler: baca ubah stop: %v", err)
		return
	}
	type due struct {
		streamID int64
		runID    int64
	}
	var list []due
	for rows.Next() {
		var d due
		var stopAt string
		var runID sql.NullInt64
		if err := rows.Scan(&d.streamID, &stopAt, &runID); err != nil {
			rows.Close()
			log.Printf("scheduler: baca ubah stop: %v", err)
			return
		}
		if runID.Valid {
			d.runID = runID.Int64
		}
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		log.Printf("scheduler: baca ubah stop: %v", err)
		return
	}
	for _, d := range list {
		clear := func() {
			if _, err := s.db.Exec(`UPDATE streams
				SET stop_at = NULL, stop_run_id = NULL WHERE id = ?`,
				d.streamID); err != nil {
				log.Printf("scheduler: bersihkan ubah stop stream %d: %v",
					d.streamID, err)
			}
		}
		snap, err := s.engine.Snapshot(d.streamID)
		if err != nil || !snap.Status.Active() || snap.RunID != d.runID {
			clear() // basi: run pemiliknya sudah tidak jalan
			continue
		}
		err = s.engine.StopIfCurrent(d.streamID, StopAtReason,
			engine.StopExpectation{
				Generation: snap.Generation, RunID: snap.RunID,
				Owner: snap.Owner, ScheduleID: snap.ScheduleID,
			})
		if err != nil && !errors.Is(err, engine.ErrRunChanged) {
			log.Printf("scheduler: ubah stop stream %d: %v", d.streamID, err)
		}
		clear()
	}
}

// SetWindowEnd menggeser akhir jendela jadwal yang sedang berjalan
// (Ubah Stop pada run jadwal: memperpanjang melewati durasi asal
// atau memperpendeknya). Run berikutnya tidak terpengaruh; pola
// jadwalnya sendiri tidak berubah.
func (s *Service) SetWindowEnd(id int64, end time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sch, err := s.Get(id)
	if err != nil {
		return err
	}
	if sch.WindowState != WindowBerjalan {
		return &ErrValidation{"Jadwal ini tidak sedang live, jadi waktu stop-nya tidak bisa diubah."}
	}
	sch.WindowEndAt = &end
	return s.persist(&sch)
}

// closeDisabledZombieRuns menutup run terbuka milik jadwal
// nonaktif (data lama / crash lalu jadwal dinonaktifkan di luar
// jalur normal yang menghentikan run-nya): hasil dihentikan alasan
// "Server berhenti", bukan zombie result NULL sampai jadwal
// dihapus, dan penanda jendela 'berjalan' nonaktif dibersihkan ke
// keadaan akhirnya. Aman: run yang benar-benar masih jalan
// (snapshot engine persis run itu) tidak disentuh, dan run manual
// yang mengambil alih dikecualikan. Pemanggil memegang mu, jadi
// tidak balapan dengan start scheduler; start manual run-nya bukan
// milik jadwal nonaktif ini.
func (s *Service) closeDisabledZombieRuns(now time.Time) {
	rows, err := s.db.Query(`SELECT ` + scheduleCols + ` ` + scheduleJoins + `
		WHERE s.enabled = 0 AND (s.window_state = 'berjalan' OR EXISTS (
			SELECT 1 FROM runs r
			WHERE r.schedule_id = s.id AND r.result IS NULL))
		ORDER BY s.id`)
	if err != nil {
		log.Printf("scheduler: baca jadwal nonaktif: %v", err)
		return
	}
	var list []Schedule
	for rows.Next() {
		sch, err := scanSchedule(rows)
		if err != nil {
			rows.Close()
			log.Printf("scheduler: baca jadwal nonaktif: %v", err)
			return
		}
		list = append(list, sch)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		log.Printf("scheduler: baca jadwal nonaktif: %v", err)
		return
	}
	for i := range list {
		sch := &list[i]
		exceptRun := int64(0)
		takeover := false
		if sch.WindowStreamID > 0 {
			if snap, err := s.engine.Snapshot(sch.WindowStreamID); err == nil &&
				snap.Status.Active() {
				if runID, own := s.openRun(sch.ID, sch.WindowStreamID); own &&
					snap.RunID == runID {
					continue // benar-benar masih jalan, jangan sentuh
				}
				exceptRun = snap.RunID
				takeover = true
			}
		}
		s.closeZombieRuns(sch, now, exceptRun)
		if sch.WindowState == WindowBerjalan {
			if takeover {
				sch.WindowState = WindowDihentikanManual
			} else {
				sch.WindowState = s.terminalState(sch)
			}
			s.persist(sch)
		}
	}
}

// process memajukan satu jadwal sejauh yang bisa pada tick ini:
// jendela berjalan yang berakhir, lalu jendela jatuh tempo
// berikutnya (termasuk beberapa occurrence terlewat berurutan saat
// server lama mati; tiap occurrence tercatat dilewati sendiri).
func (s *Service) process(sch *Schedule, now time.Time, loc *time.Location) {
	for i := 0; i < 1000; i++ {
		if sch.NextRunAt == nil {
			// Jadwal aktif next_run_at NULL (data v3 migrasi 0004)
			// diperbaiki tick, bukan diam selamanya.
			if next := repairNextRun(sch, loc, now); next != nil {
				sch.NextRunAt = next
				s.persist(sch)
			}
		}
		if sch.WindowState == WindowBerjalan {
			s.processWindow(sch, now, loc)
			if sch.WindowState == WindowBerjalan {
				return
			}
		}
		if sch.NextRunAt == nil || now.Before(*sch.NextRunAt) {
			return
		}
		s.startWindow(sch, now, loc)
		if sch.WindowState == WindowBerjalan {
			return
		}
		// Dilewati: lanjut ke occurrence berikutnya yang mungkin
		// juga sudah jatuh tempo.
	}
	log.Printf("scheduler: jadwal %d terlalu banyak occurrence terlewat, berhenti di tick ini", sch.ID)
}

// startWindow memproses jendela yang jatuh tempo di NextRunAt:
// mulai stream, atau catat dilewati (terlewat >10 menit, stream
// sudah live manual/lain, start gagal). Run berikutnya dihitung
// dan disimpan apa pun hasilnya.
func (s *Service) startWindow(sch *Schedule, now time.Time, loc *time.Location) {
	start := *sch.NextRunAt
	end := start.Add(time.Duration(sch.DurationMinutes) * time.Minute)
	snap, snapErr := s.engine.Snapshot(sch.StreamID)
	active := snapErr == nil && snap.Status.Active()
	runID, ownOpen := int64(0), false
	if active {
		runID, ownOpen = s.openRun(sch.ID, sch.StreamID)
	}
	own := active && ownOpen && snap.RunID == runID
	// Run terbuka basi jendela sebelumnya ditutup jujur sebelum
	// penanda jendela ditimpa, kecuali run yang benar-benar jalan.
	exceptRun := int64(0)
	if active {
		exceptRun = snap.RunID
	}
	s.closeZombieRuns(sch, now, exceptRun)

	sch.WindowStartAt = &start
	sch.WindowEndAt = &end
	sch.WindowStreamID = sch.StreamID
	sch.WindowRunID = 0
	if next, ok := sch.pattern().occurrenceAfter(loc, start, false); ok {
		sch.NextRunAt = &next
	} else {
		sch.NextRunAt = nil
	}

	if own {
		// Run jadwal ini ternyata sudah jalan (mis. penanda jendela
		// belum tersimpan saat start): adopsi apa pun keterlambatan
		// tick-nya, jangan catat dilewati sementara stream live
		// tanpa pengelola. Akhir jendela tetap snapshot asal;
		// processWindow menghentikannya saat durasi habis.
		sch.WindowRunID = runID
		sch.WindowState = WindowBerjalan
		s.persist(sch)
		return
	}

	lateness := now.Sub(start)
	if !now.Before(end) || lateness > LateTolerance {
		reason := fmt.Sprintf(
			"Jadwal terlewat %s dari jam mulai %s, jadi run ini dilewati dan tidak dijalankan terlambat.",
			humanLateness(lateness), formatZona(start, loc))
		if !now.Before(end) {
			reason = fmt.Sprintf(
				"Jendela jadwal %s sampai %s sudah lewat sebelum sempat dijalankan, jadi run ini dilewati.",
				formatZona(start, loc), formatZona(end, loc))
		}
		s.recordDilewati(sch, sch.StreamID, start, reason, s.warningsFor(sch.StreamID))
		sch.WindowState = WindowDilewati
		s.persist(sch)
		return
	}

	if active {
		reason := "Stream sudah live manual sebelum jam jadwal, jadi run jadwal ini dilewati dan siaran manual tidak diambil alih."
		if snap.Owner == engine.OwnerJadwal {
			reason = "Stream sedang live oleh jadwal lain saat jam jadwal ini tiba, jadi run jadwal ini dilewati."
		}
		s.recordDilewati(sch, sch.StreamID, start, reason, s.warningsFor(sch.StreamID))
		sch.WindowState = WindowDilewati
		s.persist(sch)
		return
	}

	warnings := s.warningsFor(sch.StreamID)
	err := s.engine.StartWithOptions(sch.StreamID, engine.StartOptions{
		Owner:      engine.OwnerJadwal,
		ScheduleID: &sch.ID,
		Warning:    strings.Join(warnings, " "),
		PlayMode:   sch.PlayMode,
	})
	if err != nil {
		if errors.Is(err, engine.ErrRunFailedRecorded) {
			// Persiapan YouTube API gagal dan run gagalnya sudah
			// tercatat engine: jendela gagal, tanpa run dilewati
			// kedua untuk kegagalan yang sama.
			sch.WindowState = WindowGagal
			s.persist(sch)
			return
		}
		s.recordDilewati(sch, sch.StreamID, start, startErrorReason(err), warnings)
		sch.WindowState = WindowDilewati
		s.persist(sch)
		return
	}
	if runID, own := s.openRun(sch.ID, sch.StreamID); own {
		sch.WindowRunID = runID
	}
	sch.WindowState = WindowBerjalan
	s.persist(sch)
}

// maybeExtendWindow menyatukan occurrence berikutnya yang jatuh
// di dalam jendela berjalan sendiri ke jendela ini: akhir jendela
// diperpanjang sampai akhir occurrence itu, tanpa celah dan tanpa
// restart. Ini perilaku 24/7 untuk harian durasi ~24 jam saat DST
// spring-forward (hari hanya 23 jam: jendela 00.00+1440 berakhir
// 01.00 hari berikut, occurrence 00.00 hari berikut jatuh di
// dalamnya; tanpa penyatuan occurrence itu dilewati terlewat 1 jam
// dan stream mati ~23 jam). Hanya bila run jendela ini benar-benar
// jalan, atau terputus server berhenti dan akan di-resume; stop
// manual/gagal/selesai alami tidak ditelan perpanjangan, occurrence
// berikutnya diproses normal sesudahnya. True bila diperpanjang.
func (s *Service) maybeExtendWindow(sch *Schedule, now time.Time,
	loc *time.Location, active, own bool) bool {
	extended := false
	for sch.NextRunAt != nil && sch.WindowEndAt != nil &&
		!sch.NextRunAt.After(now) && sch.NextRunAt.Before(*sch.WindowEndAt) {
		if !own {
			if active {
				break // diambil alih manual
			}
			run, found := s.windowRun(sch)
			resumable := found && (run.result == "" ||
				(run.result == "dihentikan" &&
					strings.HasPrefix(run.reason, "Server berhenti")))
			if !resumable {
				break
			}
		}
		occ := *sch.NextRunAt
		end := occ.Add(time.Duration(sch.DurationMinutes) * time.Minute)
		if end.After(*sch.WindowEndAt) {
			sch.WindowEndAt = &end
		}
		sch.WindowStartAt = &occ
		if next, ok := sch.pattern().occurrenceAfter(loc, occ, false); ok {
			sch.NextRunAt = &next
		} else {
			sch.NextRunAt = nil
		}
		extended = true
	}
	return extended
}

// processWindow memproses jendela yang sedang berjalan: durasi
// habis, diambil alih manual, selesai alami, gagal, stop manual,
// atau lanjut sesudah server restart.
func (s *Service) processWindow(sch *Schedule, now time.Time, loc *time.Location) {
	if sch.WindowStreamID <= 0 || sch.WindowEndAt == nil {
		// Stream pemilik jendela terhapus (FK men-NULL-kan
		// window_stream_id) / penanda rusak: tutup run terbuka
		// jujur, jangan zombie.
		sch.WindowState = s.terminalState(sch)
		s.closeZombieRuns(sch, now, 0)
		s.persist(sch)
		return
	}
	snap, snapErr := s.engine.Snapshot(sch.WindowStreamID)
	active := snapErr == nil && snap.Status.Active()
	runID, ownOpen := int64(0), false
	if active {
		runID, ownOpen = s.openRun(sch.ID, sch.WindowStreamID)
	}
	// Run jadwal terbuka di DB saja tidak cukup: sesudah crash +
	// start manual, run jadwal zombie masih terbuka padahal siaran
	// sekarang run manual. Yang jalan persis harus run jendela ini.
	own := active && ownOpen && snap.RunID == runID

	extended := s.maybeExtendWindow(sch, now, loc, active, own)
	if extended && own && now.Before(*sch.WindowEndAt) {
		s.persist(sch)
		return
	}

	if !now.Before(*sch.WindowEndAt) {
		// Durasi jendela habis.
		switch {
		case own:
			err := s.engine.StopIfCurrent(sch.WindowStreamID,
				"Durasi jadwal selesai", engine.StopExpectation{
					Generation: snap.Generation, RunID: runID,
					Owner: snap.Owner, ScheduleID: &sch.ID,
				})
			switch {
			case errors.Is(err, engine.ErrRunChanged):
				// Restart manual selesai selagi stop antre:
				// siaran manual tidak dibunuh.
				if snap2, err2 := s.engine.Snapshot(sch.WindowStreamID); err2 == nil &&
					snap2.Status.Active() {
					sch.WindowState = WindowDihentikanManual
					s.closeZombieRuns(sch, now, snap2.RunID)
				} else {
					sch.WindowState = s.terminalState(sch)
					s.closeZombieRuns(sch, now, 0)
				}
			case err != nil:
				log.Printf("scheduler: stop durasi jadwal %d: %v", sch.ID, err)
				sch.WindowState = WindowSelesai
				s.closeZombieRuns(sch, now, 0)
			default:
				sch.WindowState = WindowSelesai
				s.closeZombieRuns(sch, now, 0)
			}
		case active:
			// Diambil alih manual: jangan hentikan siaran manual.
			sch.WindowState = WindowDihentikanManual
			s.closeZombieRuns(sch, now, snap.RunID)
		default:
			// Termasuk crash + restart lewat jendela: run terbuka
			// ditutup jujur, bukan zombie.
			sch.WindowState = s.terminalState(sch)
			s.closeZombieRuns(sch, now, 0)
		}
		s.persist(sch)
		return
	}

	if active {
		if own {
			if sch.WindowRunID != runID {
				// Resume sesudah restart yang penandanya belum
				// tersimpan: perbarui run jendela ini.
				sch.WindowRunID = runID
				s.persist(sch)
			} else if extended {
				s.persist(sch)
			}
			return
		}
		// Start/restart manual mengambil alih di tengah jendela:
		// stop manual menang, scheduler tidak ikut campur lagi
		// sampai run berikutnya (termasuk tidak menghentikan
		// siaran manual saat durasi jadwal habis).
		sch.WindowState = WindowDihentikanManual
		s.closeZombieRuns(sch, now, snap.RunID)
		s.persist(sch)
		return
	}

	if errors.Is(snapErr, engine.ErrNotFound) {
		// Stream pemilik jendela terhapus di tengah jendela:
		// jendela berakhir jujur, run terbuka ditutup, tidak ada
		// resume ke stream yang sudah tidak ada.
		sch.WindowState = s.terminalState(sch)
		s.closeZombieRuns(sch, now, 0)
		s.persist(sch)
		return
	}

	// Stream tidak aktif di tengah jendela: lihat hasil run-nya.
	run, found := s.windowRun(sch)
	switch {
	case !found:
		// Belum ada run (crash di antara penanda dan start):
		// mulai bila masih dalam toleransi terlewat.
		s.closeZombieRuns(sch, now, 0)
		if sch.WindowStartAt != nil &&
			now.Sub(*sch.WindowStartAt) <= LateTolerance {
			s.resumeWindow(sch, now, loc)
		} else {
			start := now
			if sch.WindowStartAt != nil {
				start = *sch.WindowStartAt
			}
			s.recordDilewati(sch, sch.WindowStreamID, start, fmt.Sprintf(
				"Jadwal terlewat %s dari jam mulai %s, jadi run ini dilewati dan tidak dijalankan terlambat.",
				humanLateness(now.Sub(start)), formatZona(start, loc)),
				s.warningsFor(sch.WindowStreamID))
			sch.WindowState = WindowDilewati
			s.persist(sch)
		}
	case run.result == "selesai":
		// Isi habis alami: jadwal tidak memaksa loop.
		sch.WindowState = WindowSelesai
		s.closeZombieRuns(sch, now, 0)
		s.persist(sch)
	case run.result == "gagal":
		// Failed tengah jendela tidak di-start ulang.
		sch.WindowState = WindowGagal
		s.closeZombieRuns(sch, now, 0)
		s.persist(sch)
	case run.result == "dilewati":
		sch.WindowState = WindowDilewati
		s.closeZombieRuns(sch, now, 0)
		s.persist(sch)
	case run.result == "dihentikan" &&
		strings.HasPrefix(run.reason, "Server berhenti"):
		// Server restart di tengah jendela: lanjutkan sisa durasi
		// (jendela mungkin baru diperpanjang DST di atas).
		s.closeZombieRuns(sch, now, 0)
		s.resumeWindow(sch, now, loc)
	case run.result == "dihentikan" &&
		(strings.HasPrefix(run.reason, "Jadwal ") ||
			strings.HasPrefix(run.reason, "Durasi jadwal") ||
			strings.HasPrefix(run.reason, StopAtReason)):
		sch.WindowState = WindowSelesai
		s.closeZombieRuns(sch, now, 0)
		s.persist(sch)
	case run.result == "":
		// Run masih terbuka tapi tidak ada proses (server mati
		// mendadak sebelum run ditutup): tutup jujur, lalu lanjut
		// sisa durasi jendela (termasuk jendela gabungan DST).
		s.closeZombieRuns(sch, now, 0)
		s.resumeWindow(sch, now, loc)
	default:
		// 'Dihentikan manual' / 'Restart manual' dan alasan stop
		// lain dari user: stop manual menang.
		sch.WindowState = WindowDihentikanManual
		s.closeZombieRuns(sch, now, 0)
		s.persist(sch)
	}
}

// terminalState keadaan akhir jendela dari hasil run-nya; bawaan
// selesai (durasi/jendela memang sudah habis).
func (s *Service) terminalState(sch *Schedule) string {
	run, found := s.windowRun(sch)
	if !found {
		return WindowSelesai
	}
	switch run.result {
	case "gagal":
		return WindowGagal
	case "dilewati":
		return WindowDilewati
	case "dihentikan":
		if strings.HasPrefix(run.reason, "Jadwal ") ||
			strings.HasPrefix(run.reason, "Durasi jadwal") ||
			strings.HasPrefix(run.reason, StopAtReason) ||
			strings.HasPrefix(run.reason, "Server berhenti") {
			return WindowSelesai
		}
		return WindowDihentikanManual
	default:
		return WindowSelesai
	}
}

// resumeWindow memulai lagi stream pemilik jendela untuk sisa
// durasi sesudah server restart (atau crash sebelum start).
// Gagal mulai dicatat dilewati, tidak dicoba berulang tiap tick.
func (s *Service) resumeWindow(sch *Schedule, now time.Time, loc *time.Location) {
	warnings := s.warningsFor(sch.WindowStreamID)
	err := s.engine.StartWithOptions(sch.WindowStreamID, engine.StartOptions{
		Owner:      engine.OwnerJadwal,
		ScheduleID: &sch.ID,
		Warning:    strings.Join(warnings, " "),
		PlayMode:   sch.PlayMode,
	})
	if err != nil {
		if errors.Is(err, engine.ErrRunFailedRecorded) {
			sch.WindowState = WindowGagal
			s.persist(sch)
			return
		}
		start := now
		if sch.WindowStartAt != nil {
			start = *sch.WindowStartAt
		}
		s.recordDilewati(sch, sch.WindowStreamID, start,
			"Run jadwal tidak bisa dilanjutkan: "+startErrorReason(err),
			warnings)
		sch.WindowState = WindowDilewati
		s.persist(sch)
		return
	}
	if runID, own := s.openRun(sch.ID, sch.WindowStreamID); own {
		sch.WindowRunID = runID
	}
	sch.WindowState = WindowBerjalan
	s.persist(sch)
}

// humanLateness "25 menit" / "3 jam 5 menit" / "2 hari 4 jam".
func humanLateness(d time.Duration) string {
	minutes := int(d / time.Minute)
	switch {
	case minutes < 60:
		return fmt.Sprintf("%d menit", minutes)
	case minutes < 24*60:
		if minutes%60 == 0 {
			return fmt.Sprintf("%d jam", minutes/60)
		}
		return fmt.Sprintf("%d jam %d menit", minutes/60, minutes%60)
	default:
		days, hours := minutes/(24*60), (minutes%(24*60))/60
		if hours == 0 {
			return fmt.Sprintf("%d hari", days)
		}
		return fmt.Sprintf("%d hari %d jam", days, hours)
	}
}
