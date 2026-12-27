package scheduler

import (
	"strings"
	"testing"
	"time"
)

// restartSegar meniru server nyala lagi sungguhan: engine baru
// (tidak kenal proses apa pun) + service baru di atas DB yang sama,
// lalu tick boot. Engine reconcile Task 9 menutup run terbuka basi
// "Server berhenti" sebelum tick ini; varian crash di bawah juga
// membuktikan tick sendiri menutup zombie bila run masih terbuka.
func (e *testEnv) restartSegar() *Service {
	e.engine = newStubEngine(e.db, e.clock)
	e.svc = e.newService()
	return e.svc
}

// Jendela berjalan + crash (run terbuka) + restart: dilanjutkan
// sekali untuk sisa durasi, run lama ditutup "Server berhenti",
// tidak dobel, berhenti di akhir jendela asal.
func TestReconcileRestartJendelaBerjalanDilanjutkanSekali(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 120, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatal("start awal jadwal tidak jalan")
	}
	e.engine.crashOpen(1) // server mati mendadak, run masih terbuka
	e.clock.set(e.at(21, 19, 40))
	svc := e.restartSegar()
	svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatalf("resume sesudah restart = %d start, mau 1", e.engine.startCount())
	}
	got := e.get(t, sch.ID)
	if got.WindowState != WindowBerjalan ||
		got.WindowEndAt == nil || !got.WindowEndAt.Equal(e.at(21, 21, 0)) {
		t.Fatalf("penanda sesudah resume = %+v", got)
	}
	runs := e.runs(t)
	if len(runs) != 2 || runs[0].result != "dihentikan" ||
		runs[0].reason != "Server berhenti" || runs[1].result != "" {
		t.Fatalf("runs sesudah resume = %+v", runs)
	}
	// Tick berulang tidak start dobel / run yatim baru.
	e.clock.set(e.at(21, 20, 0))
	svc.Tick()
	svc.Tick()
	if e.engine.startCount() != 1 || len(e.runs(t)) != 2 {
		t.Fatal("tick berulang membuat start/run dobel")
	}
	// Sisa durasi habis di akhir jendela asal.
	e.clock.set(e.at(21, 21, 0))
	svc.Tick()
	if e.engine.stopCount() != 1 {
		t.Fatalf("stop akhir jendela = %d, mau 1", e.engine.stopCount())
	}
}

// Stop manual SEBELUM restart dan belum sempat tick: restart tidak
// menghidupkan lagi (stop manual menang §12.1).
func TestReconcileRestartStopManualTidakDihidupkan(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 120, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	e.engine.manualStop(1)
	// Restart sebelum tick sempat menandai jendela.
	e.clock.set(e.at(21, 19, 30))
	svc := e.restartSegar()
	svc.Tick()
	if e.engine.startCount() != 0 {
		t.Fatal("stop manual dihidupkan lagi sesudah restart")
	}
	if got := e.get(t, sch.ID); got.WindowState != WindowDihentikanManual {
		t.Fatalf("window_state = %q, mau dihentikan-manual", got.WindowState)
	}
	e.clock.set(e.at(21, 20, 30))
	svc.Tick()
	if e.engine.startCount() != 0 {
		t.Fatal("stop manual dihidupkan di tick berikutnya")
	}
	// Run jadwal berikutnya tetap jalan.
	e.clock.set(e.at(22, 19, 0))
	svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatal("run jadwal berikutnya tidak jalan")
	}
}

// Failed / selesai alami / dilewati sebelum restart (belum tick):
// tidak ada yang dihidupkan dalam jendela yang sama.
func TestReconcileRestartGagalSelesaiDilewatiTidakDihidupkan(t *testing.T) {
	// Gagal di tengah jendela.
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 120, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	e.engine.fail(1)
	e.clock.set(e.at(21, 19, 30))
	svc := e.restartSegar()
	svc.Tick()
	if e.engine.startCount() != 0 {
		t.Fatal("failed dihidupkan lagi sesudah restart")
	}
	if got := e.get(t, sch.ID); got.WindowState != WindowGagal {
		t.Fatalf("window_state gagal = %q", got.WindowState)
	}

	// Selesai alami (isi habis) di tengah jendela.
	e2 := newTestEnv(t)
	sch2 := e2.createHarian(t, 1, "19:00", 120, 127)
	e2.clock.set(e2.at(21, 19, 0))
	e2.svc.Tick()
	e2.engine.finishNatural(1)
	e2.clock.set(e2.at(21, 19, 30))
	svc2 := e2.restartSegar()
	svc2.Tick()
	if e2.engine.startCount() != 0 {
		t.Fatal("selesai alami dihidupkan lagi sesudah restart")
	}
	if got := e2.get(t, sch2.ID); got.WindowState != WindowSelesai {
		t.Fatalf("window_state selesai = %q", got.WindowState)
	}

	// Dilewati karena stream live manual sebelum jam jadwal, lalu
	// server restart di tengah jendela: tetap dilewati.
	e3 := newTestEnv(t)
	sch3 := e3.createHarian(t, 1, "19:00", 120, 127)
	e3.engine.manualStart(1)
	e3.clock.set(e3.at(21, 19, 0))
	e3.svc.Tick()
	if got := e3.get(t, sch3.ID); got.WindowState != WindowDilewati {
		t.Fatalf("window_state awal = %q, mau dilewati", got.WindowState)
	}
	e3.clock.set(e3.at(21, 19, 30))
	svc3 := e3.restartSegar()
	svc3.Tick()
	if e3.engine.startCount() != 0 {
		t.Fatal("jadwal dilewati dihidupkan lagi sesudah restart")
	}
}

// Jendela habis selagi server mati: restart tidak start zombie,
// run terbuka ditutup "Server berhenti", occurrence berikutnya
// tetap terjadwal.
func TestReconcileRestartJendelaSudahLewat(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 60, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	e.engine.crashOpen(1)
	e.clock.set(e.at(21, 22, 0)) // jendela 19.00-20.00 sudah lewat
	svc := e.restartSegar()
	svc.Tick()
	if e.engine.startCount() != 0 {
		t.Fatal("jendela lewat di-start zombie sesudah restart")
	}
	runs := e.runs(t)
	if len(runs) != 1 || runs[0].result != "dihentikan" ||
		runs[0].reason != "Server berhenti" {
		t.Fatalf("run basi tidak ditutup jujur: %+v", runs)
	}
	got := e.get(t, sch.ID)
	if got.WindowState == WindowBerjalan {
		t.Fatalf("jendela masih berjalan: %+v", got)
	}
	if got.NextRunAt == nil || !got.NextRunAt.Equal(e.at(22, 19, 0)) {
		t.Fatalf("next_run = %v, mau besok 19.00", got.NextRunAt)
	}
}

// ---------- ganti timezone ----------

func TestGantiTimezoneHitungUlangNextRun(t *testing.T) {
	e := newTestEnv(t) // Senin 08.00 WIB
	// Stream 2 tujuan berbeda: tes ini soal timezone, bukan overlap.
	if _, err := e.db.Exec(`INSERT INTO destinations
		(id, name, rtmp_url) VALUES (2, 'Lain', 'rtmp://127.0.0.2/live')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE streams SET destination_id = 2
		WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	harian := e.createHarian(t, 1, "19:00", 60, 127)
	sekali, err := e.svc.Create(Input{
		StreamID: 2, Kind: KindSekali, OnceAt: e.at(25, 19, 0),
		DurationMinutes: 60, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	nonaktif, err := e.svc.Create(Input{
		StreamID: 2, Kind: KindHarian, Clock: "20:00",
		DurationMinutes: 60, Days: 127, Enabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.get(t, harian.ID); got.NextRunAt == nil ||
		!got.NextRunAt.Equal(e.at(21, 19, 0)) {
		t.Fatalf("next awal harian = %v", got.NextRunAt)
	}

	jayapura, _ := time.LoadLocation("Asia/Jayapura")
	if err := e.svc.ChangeTimezone("Asia/Jayapura"); err != nil {
		t.Fatalf("ChangeTimezone: %v", err)
	}
	if tz, err := e.settings.Timezone(); err != nil || tz != "Asia/Jayapura" {
		t.Fatalf("settings timezone = %q, %v", tz, err)
	}
	// Harian 19.00 jam dinding Jayapura = 17.00 WIB hari yang sama.
	wantHarian := time.Date(2026, 12, 21, 19, 0, 0, 0, jayapura)
	if got := e.get(t, harian.ID); got.NextRunAt == nil ||
		!got.NextRunAt.Equal(wantHarian) {
		t.Fatalf("next harian zona baru = %v, mau %v", got.NextRunAt, wantHarian)
	}
	// Sekali instant-nya tetap persis.
	if got := e.get(t, sekali.ID); got.NextRunAt == nil ||
		!got.NextRunAt.Equal(e.at(25, 19, 0)) {
		t.Fatalf("next sekali berubah: %v", got.NextRunAt)
	}
	// Nonaktif tidak disentuh.
	if got := e.get(t, nonaktif.ID); got.NextRunAt != nil {
		t.Fatalf("next nonaktif = %v, mau nil", got.NextRunAt)
	}
	// Tick di jam dinding zona baru benar start.
	e.clock.set(wantHarian)
	e.svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatal("jadwal tidak start di jam zona baru")
	}
}

// Jendela berjalan tidak diubah ganti timezone: awal/akhir tetap,
// occurrence zona baru di dalam jendela tidak memperpanjang dan
// tidak start dobel; next_run occurrence sesudah akhir jendela.
func TestGantiTimezoneJendelaBerjalanUtuh(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 120, 127) // 19.00-21.00 WIB
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatal("start awal tidak jalan")
	}
	e.clock.set(e.at(21, 19, 30))
	// Dhaka UTC+6: occurrence 19.00 Dhaka = 20.00 WIB, di dalam
	// jendela berjalan 19.00-21.00 WIB.
	if err := e.svc.ChangeTimezone("Asia/Dhaka"); err != nil {
		t.Fatalf("ChangeTimezone: %v", err)
	}
	dhaka, _ := time.LoadLocation("Asia/Dhaka")
	got := e.get(t, sch.ID)
	if got.WindowStartAt == nil || !got.WindowStartAt.Equal(e.at(21, 19, 0)) ||
		got.WindowEndAt == nil || !got.WindowEndAt.Equal(e.at(21, 21, 0)) ||
		got.WindowState != WindowBerjalan {
		t.Fatalf("jendela berjalan berubah: %+v", got)
	}
	wantNext := time.Date(2026, 12, 22, 19, 0, 0, 0, dhaka)
	if got.NextRunAt == nil || !got.NextRunAt.Equal(wantNext) {
		t.Fatalf("next_run = %v, mau %v (sesudah akhir jendela)",
			got.NextRunAt, wantNext)
	}
	// Tick di occurrence zona baru (20.00 WIB): tidak start dobel,
	// jendela tidak diperpanjang.
	e.clock.set(e.at(21, 20, 0))
	e.svc.Tick()
	if e.engine.startCount() != 1 || e.engine.stopCount() != 0 {
		t.Fatalf("start/stop = %d/%d, mau 1/0",
			e.engine.startCount(), e.engine.stopCount())
	}
	if got := e.get(t, sch.ID); got.WindowEndAt == nil ||
		!got.WindowEndAt.Equal(e.at(21, 21, 0)) {
		t.Fatalf("akhir jendela diperpanjang tick: %v", got.WindowEndAt)
	}
	// Berhenti di akhir jendela asal, lalu jalan lagi besok 19.00 Dhaka.
	e.clock.set(e.at(21, 21, 0))
	e.svc.Tick()
	if e.engine.stopCount() != 1 {
		t.Fatal("tidak berhenti di akhir jendela asal")
	}
	e.clock.set(wantNext)
	e.svc.Tick()
	if e.engine.startCount() != 2 {
		t.Fatal("run berikutnya di zona baru tidak start")
	}
}

func TestGantiTimezoneTidakValidTidakMengubahApaPun(t *testing.T) {
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 60, 127)
	before := e.get(t, sch.ID)
	for _, tz := range []string{"", "  ", "Local", "Asia/TidakAda", "WIB"} {
		err := e.svc.ChangeTimezone(tz)
		if err == nil {
			t.Errorf("ChangeTimezone(%q) harus error", tz)
			continue
		}
		if !strings.Contains(err.Error(), "Zona waktu") {
			t.Errorf("ChangeTimezone(%q) pesan = %q", tz, err)
		}
	}
	if tz, err := e.settings.Timezone(); err != nil || tz != "Asia/Jakarta" {
		t.Fatalf("timezone berubah jadi %q, %v", tz, err)
	}
	after := e.get(t, sch.ID)
	if after.NextRunAt == nil || before.NextRunAt == nil ||
		!after.NextRunAt.Equal(*before.NextRunAt) {
		t.Fatalf("next_run berubah: %v -> %v", before.NextRunAt, after.NextRunAt)
	}
}

// setupDST24Jam harian 00.00+1440 America/New_York mulai 8 Mar 2026
// (hari spring-forward): jendela berakhir 9 Mar 01.00 EDT,
// occurrence 9 Mar 00.00 EDT di dalam jendela (penyatuan DST).
func setupDST24Jam(t *testing.T) (*testEnv, Schedule, *time.Location) {
	t.Helper()
	e := newTestEnv(t)
	if err := e.settings.SetTimezone("America/New_York"); err != nil {
		t.Fatal(err)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	e.loc = ny
	e.clock.set(time.Date(2026, 3, 7, 12, 0, 0, 0, ny))
	sch := e.createHarian(t, 1, "00:00", 1440, 127)
	e.clock.set(time.Date(2026, 3, 8, 0, 0, 0, 0, ny))
	e.svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatal("start 8 Mar tidak jalan")
	}
	got := e.get(t, sch.ID)
	if got.NextRunAt == nil ||
		!got.NextRunAt.Equal(time.Date(2026, 3, 9, 0, 0, 0, 0, ny)) ||
		got.WindowEndAt == nil ||
		!got.WindowEndAt.Equal(time.Date(2026, 3, 9, 1, 0, 0, 0, ny)) {
		t.Fatalf("penanda DST awal = %+v", got)
	}
	e.clock.set(time.Date(2026, 3, 8, 12, 0, 0, 0, ny))
	return e, sch, ny
}

// Mayor Task 9: simpan Pengaturan selalu memanggil ChangeTimezone,
// walau zona sama (cuma ganti batas upload). Itu tidak boleh
// menghitung ulang next_run dan membuang occurrence penyatuan DST
// di dalam jendela — stream mati ~23 jam sesudahnya.
func TestGantiTimezoneSamaTidakMembuangPenyatuanDST(t *testing.T) {
	e, sch, ny := setupDST24Jam(t)
	if err := e.svc.ChangeTimezone("America/New_York"); err != nil {
		t.Fatalf("ChangeTimezone zona sama: %v", err)
	}
	got := e.get(t, sch.ID)
	if got.NextRunAt == nil ||
		!got.NextRunAt.Equal(time.Date(2026, 3, 9, 0, 0, 0, 0, ny)) {
		t.Fatalf("next_run sesudah simpan zona sama = %v, mau tetap 9 Mar 00.00 EDT (occurrence penyatuan)",
			got.NextRunAt)
	}
	// Penyatuan tetap jalan: tanpa celah/restart melewati akhir
	// jendela asal 9 Mar 01.00 EDT.
	e.clock.set(time.Date(2026, 3, 9, 0, 0, 0, 0, ny))
	e.svc.Tick()
	e.clock.set(time.Date(2026, 3, 9, 1, 0, 0, 0, ny))
	e.svc.Tick()
	if e.engine.startCount() != 1 || e.engine.stopCount() != 0 {
		t.Fatalf("start/stop = %d/%d, mau 1/0 tanpa celah",
			e.engine.startCount(), e.engine.stopCount())
	}
	if got := e.get(t, sch.ID); got.WindowEndAt == nil ||
		!got.WindowEndAt.Equal(time.Date(2026, 3, 10, 0, 0, 0, 0, ny)) {
		t.Fatalf("akhir jendela gabungan = %v, mau 10 Mar 00.00 EDT",
			got.WindowEndAt)
	}
}

// Ganti zona sungguhan saat jendela DST berjalan: next_run di
// dalam jendela yang diperlukan penyatuan dipertahankan, jadi
// tidak ada celah ~23 jam; occurrence sesudahnya mengikuti zona
// baru dan akhirnya sinkron stop+start bersentuhan.
func TestGantiTimezoneSungguhanPertahankanPenyatuanDST(t *testing.T) {
	e, sch, ny := setupDST24Jam(t)
	jakarta, _ := time.LoadLocation("Asia/Jakarta")
	if err := e.svc.ChangeTimezone("Asia/Jakarta"); err != nil {
		t.Fatalf("ChangeTimezone: %v", err)
	}
	got := e.get(t, sch.ID)
	if got.NextRunAt == nil ||
		!got.NextRunAt.Equal(time.Date(2026, 3, 9, 0, 0, 0, 0, ny)) ||
		got.WindowEndAt == nil ||
		!got.WindowEndAt.Equal(time.Date(2026, 3, 9, 1, 0, 0, 0, ny)) {
		t.Fatalf("penanda sesudah ganti zona = %+v, mau next 9 Mar 00.00 EDT di dalam jendela", got)
	}
	// 9 Mar 00.00 EDT occurrence penyatuan: jendela diperpanjang
	// ke 10 Mar 00.00 EDT, occurrence berikut pola zona baru
	// 10 Mar 00.00 Jakarta (= 9 Mar 12.00 EDT).
	e.clock.set(time.Date(2026, 3, 9, 0, 0, 0, 0, ny))
	e.svc.Tick()
	got = e.get(t, sch.ID)
	if got.WindowEndAt == nil ||
		!got.WindowEndAt.Equal(time.Date(2026, 3, 10, 0, 0, 0, 0, ny)) ||
		got.NextRunAt == nil ||
		!got.NextRunAt.Equal(time.Date(2026, 3, 10, 0, 0, 0, 0, jakarta)) {
		t.Fatalf("sesudah penyatuan = %+v", got)
	}
	// Occurrence zona baru di dalam jendela gabungan ikut menyatu.
	e.clock.set(time.Date(2026, 3, 10, 0, 0, 0, 0, jakarta))
	e.svc.Tick()
	e.clock.set(time.Date(2026, 3, 10, 0, 0, 0, 0, ny))
	e.svc.Tick()
	if e.engine.startCount() != 1 || e.engine.stopCount() != 0 {
		t.Fatalf("start/stop = %d/%d, mau 1/0 tanpa celah 23 jam",
			e.engine.startCount(), e.engine.stopCount())
	}
	// Sinkron ke pola Jakarta: 11 Mar 00.00 Jakarta stop+start
	// bersentuhan seperti harian 24 jam biasa.
	e.clock.set(time.Date(2026, 3, 11, 0, 0, 0, 0, jakarta))
	e.svc.Tick()
	if e.engine.startCount() != 2 || e.engine.stopCount() != 1 {
		t.Fatalf("sinkron zona baru start/stop = %d/%d, mau 2/1",
			e.engine.startCount(), e.engine.stopCount())
	}
}

// Minor: jadwal yang hari ini sudah terminal (stop manual/gagal/
// selesai) tidak jalan lagi hari yang sama sesudah ganti zona,
// walau occurrence zona baru hari itu masih akan tiba.
func TestGantiTimezoneTerminalHariSamaTidakJalanLagi(t *testing.T) {
	for _, akhir := range []string{"manual", "gagal", "selesai"} {
		t.Run(akhir, func(t *testing.T) {
			e := newTestEnv(t) // Asia/Jakarta
			sch := e.createHarian(t, 1, "19:00", 120, 127)
			e.clock.set(e.at(21, 19, 0))
			e.svc.Tick()
			switch akhir {
			case "manual":
				e.engine.manualStop(1)
			case "gagal":
				e.engine.fail(1)
			case "selesai":
				e.engine.finishNatural(1)
			}
			e.clock.set(e.at(21, 19, 5))
			e.svc.Tick() // tandai terminal
			// Dhaka UTC+6: sekarang 18.05, occurrence hari
			// ini 19.00 Dhaka (= 20.00 WIB) masih akan tiba.
			if err := e.svc.ChangeTimezone("Asia/Dhaka"); err != nil {
				t.Fatalf("ChangeTimezone: %v", err)
			}
			dhaka, _ := time.LoadLocation("Asia/Dhaka")
			wantNext := time.Date(2026, 12, 22, 19, 0, 0, 0, dhaka)
			if got := e.get(t, sch.ID); got.NextRunAt == nil ||
				!got.NextRunAt.Equal(wantNext) {
				t.Fatalf("next_run = %v, mau besok %v (hari ini sudah %s)",
					got.NextRunAt, wantNext, akhir)
			}
			e.clock.set(time.Date(2026, 12, 21, 19, 0, 0, 0, dhaka))
			e.svc.Tick()
			if e.engine.startCount() != 1 {
				t.Fatalf("jalan lagi hari sama sesudah %s: start %d",
					akhir, e.engine.startCount())
			}
			e.clock.set(wantNext)
			e.svc.Tick()
			if e.engine.startCount() != 2 {
				t.Fatal("run besok di zona baru tidak start")
			}
		})
	}

	// Varian occurrence zona baru baru saja lewat (≤10 menit):
	// Yangon UTC+6:30, jam 19.35 WIB = 19.05 Yangon.
	e := newTestEnv(t)
	sch := e.createHarian(t, 1, "19:00", 120, 127)
	e.clock.set(e.at(21, 19, 0))
	e.svc.Tick()
	e.engine.manualStop(1)
	e.clock.set(e.at(21, 19, 35))
	e.svc.Tick()
	if err := e.svc.ChangeTimezone("Asia/Yangon"); err != nil {
		t.Fatalf("ChangeTimezone Yangon: %v", err)
	}
	yangon, _ := time.LoadLocation("Asia/Yangon")
	wantNext := time.Date(2026, 12, 22, 19, 0, 0, 0, yangon)
	if got := e.get(t, sch.ID); got.NextRunAt == nil ||
		!got.NextRunAt.Equal(wantNext) {
		t.Fatalf("next_run Yangon = %v, mau besok %v", got.NextRunAt, wantNext)
	}
	e.svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatal("occurrence ≤10 menit zona baru menghidupkan stop manual")
	}

	// Kontrol: terminal kemarin, ganti zona hari ini occurrence
	// hari ini tetap jalan (penjaga tidak melompat berlebihan).
	e2 := newTestEnv(t)
	sch2 := e2.createHarian(t, 1, "19:00", 120, 127)
	e2.clock.set(e2.at(21, 19, 0))
	e2.svc.Tick()
	e2.engine.manualStop(1)
	e2.clock.set(e2.at(21, 19, 5))
	e2.svc.Tick()
	e2.clock.set(e2.at(22, 8, 0))
	if err := e2.svc.ChangeTimezone("Asia/Dhaka"); err != nil {
		t.Fatalf("ChangeTimezone kontrol: %v", err)
	}
	dhaka, _ := time.LoadLocation("Asia/Dhaka")
	wantToday := time.Date(2026, 12, 22, 19, 0, 0, 0, dhaka)
	if got := e2.get(t, sch2.ID); got.NextRunAt == nil ||
		!got.NextRunAt.Equal(wantToday) {
		t.Fatalf("next kontrol = %v, mau hari ini %v", got.NextRunAt, wantToday)
	}
	e2.clock.set(wantToday)
	e2.svc.Tick()
	if e2.engine.startCount() != 2 {
		t.Fatal("run hari ini sesudah terminal kemarin tidak start")
	}
}

// Ganti zona ke zona yang lebih maju saat jendela 24 jam berjalan:
// occurrence hari berikut di zona baru jatuh di dalam jendela
// (label tanggalnya hari berikut, bukan run yang sama). Itu
// occurrence penyatuan, bukan dibuang — membuangnya membuat
// stream berhenti di akhir jendela lalu mati ~23 jam.
func TestGantiTimezoneMajuJendela24JamTidakCelah(t *testing.T) {
	e := newTestEnv(t) // Asia/Jakarta
	sch := e.createHarian(t, 1, "00:00", 1440, 127)
	e.clock.set(e.at(22, 0, 0))
	e.svc.Tick()
	if e.engine.startCount() != 1 {
		t.Fatal("start awal tidak jalan")
	}
	e.clock.set(e.at(22, 12, 0))
	if err := e.svc.ChangeTimezone("Asia/Makassar"); err != nil {
		t.Fatalf("ChangeTimezone: %v", err)
	}
	makassar, _ := time.LoadLocation("Asia/Makassar")
	// Occurrence 23 Des 00.00 Makassar = 22 Des 23.00 WIB, di
	// dalam jendela 22 Des 00.00-23 Des 00.00 WIB.
	wantNext := time.Date(2026, 12, 23, 0, 0, 0, 0, makassar)
	got := e.get(t, sch.ID)
	if got.NextRunAt == nil || !got.NextRunAt.Equal(wantNext) {
		t.Fatalf("next_run = %v, mau occurrence penyatuan %v",
			got.NextRunAt, wantNext)
	}
	if got.WindowEndAt == nil || !got.WindowEndAt.Equal(e.at(23, 0, 0)) {
		t.Fatalf("akhir jendela berubah: %v", got.WindowEndAt)
	}
	e.clock.set(wantNext)
	e.svc.Tick() // menyatu: perpanjang tanpa restart
	e.clock.set(e.at(23, 0, 0))
	e.svc.Tick() // akhir jendela asal: tetap live
	if e.engine.startCount() != 1 || e.engine.stopCount() != 0 {
		t.Fatalf("start/stop = %d/%d, mau 1/0 tanpa celah",
			e.engine.startCount(), e.engine.stopCount())
	}
	// Sinkron pola Makassar: 24 Des 00.00 Makassar stop+start.
	e.clock.set(time.Date(2026, 12, 24, 0, 0, 0, 0, makassar))
	e.svc.Tick()
	if e.engine.startCount() != 2 || e.engine.stopCount() != 1 {
		t.Fatalf("sinkron start/stop = %d/%d, mau 2/1",
			e.engine.startCount(), e.engine.stopCount())
	}
}
