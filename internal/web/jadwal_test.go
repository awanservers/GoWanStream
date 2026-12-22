package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/awanservers/GoWanStream/internal/engine"
)

// Scheduler latar dimatikan di tes web jadwal: Tick dipanggil manual
// supaya deterministik (goroutine 15 detik dites di paket scheduler).
func stopSchedulerEnv(t *testing.T) *testEnv {
	t.Helper()
	return newTestEnvMutate(t, func(panel *Server) {
		panel.scheduler.Stop()
	})
}

func jadwalCSRF(t *testing.T, e *testEnv, c *http.Client) string {
	t.Helper()
	_, body := do(t, c, "GET", e.srv.URL+"/jadwal", nil)
	return csrfFrom(t, body)
}

func postJadwal(t *testing.T, e *testEnv, c *http.Client, path string,
	form url.Values) (string, string) {
	t.Helper()
	resp, _ := do(t, c, "POST", e.srv.URL+path, form)
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST %s = %d, mau 303", path, resp.StatusCode)
	}
	_, body := do(t, c, "GET", e.srv.URL+loc, nil)
	return loc, body
}

func TestJadwalAuthCSRF(t *testing.T) {
	e := stopSchedulerEnv(t)
	anon := newClient(t)
	resp, _ := do(t, anon, "GET", e.srv.URL+"/jadwal", nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("GET /jadwal anon = %d, mau 303 login", resp.StatusCode)
	}
	c := newClient(t)
	e.setupAdmin(t, c)
	for _, path := range []string{
		"/jadwal", "/jadwal/1/ubah", "/jadwal/1/aktif", "/jadwal/1/hapus",
	} {
		resp, _ := do(t, c, "POST", e.srv.URL+path,
			url.Values{"jenis": {"harian"}})
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("POST %s tanpa CSRF = %d, mau 403", path, resp.StatusCode)
		}
	}
	resp, body := do(t, c, "GET", e.srv.URL+"/jadwal", nil)
	if resp.StatusCode != http.StatusOK ||
		!strings.Contains(body, "Belum ada jadwal") ||
		!strings.Contains(body, "Asia/Jakarta") {
		t.Errorf("GET /jadwal login = %d, body tidak lengkap", resp.StatusCode)
	}
}

func TestJadwalCRUDOverlapPeringatanWeb(t *testing.T) {
	e := stopSchedulerEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	vid := insertWebAsset(t, e, "video", "ambient.mp4", 15,
		"not_ready", "GOP 4 detik, harus maksimal 2 detik")
	dest := buatTujuan(t, e, "YouTube", "rtmp://127.0.0.1/live", "key-12345678")
	st, err := e.panel.streams.Create("Ambient", vid, 0, dest, true)
	if err != nil {
		t.Fatal(err)
	}
	csrf := jadwalCSRF(t, e, c)
	loc, _ := time.LoadLocation("Asia/Jakarta")
	jam := time.Now().In(loc).Add(2 * time.Hour).Format("15:04")

	form := url.Values{
		"csrf_token": {csrf}, "stream_id": {fmt.Sprint(st.ID)},
		"jenis": {"harian"}, "jam": {jam},
		"hari":         {"1", "2", "4", "8", "16", "32", "64"},
		"durasi_menit": {"60"}, "aktif": {"1"},
	}
	locURL, body := postJadwal(t, e, c, "/jadwal", form)
	if strings.Contains(locURL, "galat=") {
		t.Fatalf("buat jadwal gagal: %s", locURL)
	}
	// Daftar: pola berlabel zona, status menunggu, run berikutnya,
	// peringatan BELUM READY tampil saat buat.
	for _, want := range []string{
		"Ambient", "Setiap hari", "WIB", "Menunggu",
		"Run berikutnya:", "BELUM READY", "Peringatan kesiapan",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("halaman jadwal tidak memuat %q", want)
		}
	}
	var jadwalID int64
	if err := e.db.QueryRow(`SELECT id FROM schedules`).Scan(&jadwalID); err != nil {
		t.Fatal(err)
	}
	// Tumpang tindih ditolak, pesan menyebut jadwal lawan.
	locURL, body = postJadwal(t, e, c, "/jadwal", form)
	if !strings.Contains(locURL, "galat=") ||
		!strings.Contains(body, "bertabrakan") {
		t.Errorf("overlap web: loc=%s", locURL)
	}
	// Hapus stream yang punya jadwal ditolak menyebut jadwal.
	locLive, bodyLive := postLive(t, e, c,
		fmt.Sprintf("/live/stream/%d/hapus", st.ID),
		url.Values{"csrf_token": {csrf}})
	if !strings.Contains(locLive, "galat=") ||
		!strings.Contains(bodyLive, "jadwal") {
		t.Errorf("hapus stream berjadwal: loc=%s", locLive)
	}
	// Edit durasi + nonaktif lewat form edit.
	edit := url.Values{
		"csrf_token": {csrf}, "stream_id": {fmt.Sprint(st.ID)},
		"jenis": {"harian"}, "jam": {jam},
		"hari":         {"1", "2", "4", "8", "16", "32", "64"},
		"durasi_menit": {"90"},
	}
	locURL, body = postJadwal(t, e, c,
		fmt.Sprintf("/jadwal/%d/ubah", jadwalID), edit)
	if strings.Contains(locURL, "galat=") ||
		!strings.Contains(body, "Nonaktif") ||
		!strings.Contains(body, "1 jam 30 menit") {
		t.Errorf("edit jadwal: loc=%s", locURL)
	}
	// Aktifkan lagi lewat tombol, lalu hapus.
	locURL, body = postJadwal(t, e, c,
		fmt.Sprintf("/jadwal/%d/aktif", jadwalID),
		url.Values{"csrf_token": {csrf}, "aktif": {"1"}})
	if strings.Contains(locURL, "galat=") ||
		!strings.Contains(body, "Menunggu") {
		t.Errorf("aktifkan jadwal: loc=%s", locURL)
	}
	locURL, body = postJadwal(t, e, c,
		fmt.Sprintf("/jadwal/%d/hapus", jadwalID),
		url.Values{"csrf_token": {csrf}})
	if strings.Contains(locURL, "galat=") ||
		!strings.Contains(body, "Belum ada jadwal") {
		t.Errorf("hapus jadwal: loc=%s", locURL)
	}
}

// Integrasi asli: scheduler memulai stream sungguhan (ffmpeg + RTMP
// lokal) tanpa konfirmasi manual walau BELUM READY, peringatan
// tercatat di run + Riwayat, nonaktif dari halaman menghentikannya.
func TestJadwalMulaiLiveAsliDanNonaktifMenghentikan(t *testing.T) {
	skipTanpaFFmpeg(t)
	e := stopSchedulerEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	rtmp := newRTMPTes(t)
	rtmp.start()
	vid := makeWebVideo(t, e, "ambient.mp4", 30)
	// Isi file siap, tapi status kesiapan BELUM READY: peringatan
	// harus tampil + tercatat, jadwal tetap jalan.
	if _, err := e.db.Exec(`UPDATE assets SET readiness = 'not_ready',
		readiness_reason = 'GOP 4 detik' WHERE id = ?`, vid); err != nil {
		t.Fatal(err)
	}
	dest := buatTujuan(t, e, "Lokal", rtmp.url(), "key-jadwal-1234")
	st, err := e.panel.streams.Create("Ambient", vid, 0, dest, true)
	if err != nil {
		t.Fatal(err)
	}
	csrf := jadwalCSRF(t, e, c)
	loc, _ := time.LoadLocation("Asia/Jakarta")
	besok := time.Now().In(loc).AddDate(0, 0, 1).Format("2006-01-02T15:04")
	locURL, _ := postJadwal(t, e, c, "/jadwal", url.Values{
		"csrf_token": {csrf}, "stream_id": {fmt.Sprint(st.ID)},
		"jenis": {"sekali"}, "tanggal_jam": {besok},
		"durasi_menit": {"60"}, "aktif": {"1"},
	})
	if strings.Contains(locURL, "galat=") {
		t.Fatalf("buat jadwal sekali gagal: %s", locURL)
	}
	var jadwalID int64
	if err := e.db.QueryRow(`SELECT id FROM schedules`).Scan(&jadwalID); err != nil {
		t.Fatal(err)
	}
	// Majukan jatuh tempo ke semenit lalu (dalam toleransi 10 menit),
	// lalu satu tick scheduler seperti goroutine 15 detiknya.
	due := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	if _, err := e.db.Exec(`UPDATE schedules SET next_run_at = ?
		WHERE id = ?`, due, jadwalID); err != nil {
		t.Fatal(err)
	}
	e.panel.scheduler.Tick()
	snap := waitSnapshot(t, e, st.ID, engine.StatusLive, 15*time.Second)
	if snap.Owner != engine.OwnerJadwal {
		t.Errorf("owner live = %q, mau jadwal", snap.Owner)
	}
	_, body := do(t, c, "GET", e.srv.URL+"/jadwal", nil)
	if !strings.Contains(body, "Live") ||
		!strings.Contains(body, "BELUM READY") {
		t.Error("halaman jadwal tidak menampilkan Live + peringatan")
	}
	var warning string
	if err := e.db.QueryRow(`SELECT warning FROM runs
		WHERE schedule_id = ? AND result IS NULL`, jadwalID).
		Scan(&warning); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(warning, "BELUM READY") {
		t.Errorf("runs.warning = %q, mau memuat BELUM READY", warning)
	}
	// Nonaktif dari halaman menghentikan stream run itu.
	locURL, body = postJadwal(t, e, c,
		fmt.Sprintf("/jadwal/%d/aktif", jadwalID),
		url.Values{"csrf_token": {csrf}, "aktif": {"0"}})
	if strings.Contains(locURL, "galat=") ||
		!strings.Contains(body, "sudah dihentikan") {
		t.Errorf("nonaktif saat live: loc=%s", locURL)
	}
	waitSnapshot(t, e, st.ID, engine.StatusStopped, 15*time.Second)
	var result, reason string
	if err := e.db.QueryRow(`SELECT result, error_message FROM runs
		WHERE schedule_id = ?`, jadwalID).Scan(&result, &reason); err != nil {
		t.Fatal(err)
	}
	if result != "dihentikan" || reason != "Jadwal dinonaktifkan" {
		t.Errorf("run = %q %q, mau dihentikan/Jadwal dinonaktifkan",
			result, reason)
	}
	// Riwayat menampilkan peringatan run jadwal.
	_, body = do(t, c, "GET", e.srv.URL+"/riwayat", nil)
	if !strings.Contains(body, "Peringatan saat mulai") ||
		!strings.Contains(body, "BELUM READY") ||
		strings.Contains(body, "key-jadwal-1234") {
		t.Error("riwayat tidak menampilkan peringatan / membocorkan key")
	}
}

// Minor fixer Task 8: form buat/edit hanya menampilkan field jenis
// jadwal yang dipilih (toggle JS vanilla kecil); tanpa JS semua
// field tetap tampil dan form tetap jalan.
func TestJadwalFormToggleJenis(t *testing.T) {
	e := stopSchedulerEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	resp, body := do(t, c, "GET", e.srv.URL+"/jadwal", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /jadwal = %d", resp.StatusCode)
	}
	for _, want := range []string{
		`data-jenis-field="harian"`, `data-jenis-field="sekali"`,
		`/static/jadwal.js`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("halaman jadwal tidak memuat %q", want)
		}
	}
	resp, body = do(t, c, "GET", e.srv.URL+"/static/jadwal.js", nil)
	if resp.StatusCode != http.StatusOK ||
		!strings.Contains(body, "data-jenis-field") {
		t.Errorf("GET /static/jadwal.js = %d, isi toggle tidak ada",
			resp.StatusCode)
	}
}

// Minor re-reviewer: pesan simpan jadwal ≤10 menit sesudah jam
// mulai tidak boleh bilang live dimulai segera bila stream sedang
// live manual — run jadwal akan dilewati tercatat, siaran manual
// tidak diambil alih.
func TestJadwalPesanSisaDurasiStreamLiveManual(t *testing.T) {
	skipTanpaFFmpeg(t)
	e := stopSchedulerEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	rtmp := newRTMPTes(t)
	rtmp.start()
	vid := makeWebVideo(t, e, "ambient.mp4", 30)
	dest := buatTujuan(t, e, "Lokal", rtmp.url(), "key-manual-1234")
	st, err := e.panel.streams.Create("Ambient", vid, 0, dest, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.panel.engine.StartWithOptions(st.ID,
		engine.StartOptions{Owner: engine.OwnerManual}); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, e, st.ID, engine.StatusLive, 15*time.Second)
	defer func() {
		_ = e.panel.engine.StopWithReason(st.ID, "Dihentikan manual")
	}()

	// Jam scheduler tetap: Senin 21 Des 2026 19.05 WIB, buat harian
	// 19.00 (5 menit lewat, sisa durasi) selagi manual live.
	loc, _ := time.LoadLocation("Asia/Jakarta")
	now := time.Date(2026, 12, 21, 19, 5, 0, 0, loc)
	e.panel.scheduler.SetClock(func() time.Time { return now })
	csrf := jadwalCSRF(t, e, c)
	locURL, body := postJadwal(t, e, c, "/jadwal", url.Values{
		"csrf_token": {csrf}, "stream_id": {fmt.Sprint(st.ID)},
		"jenis": {"harian"}, "jam": {"19:00"},
		"hari":         {"1", "2", "4", "8", "16", "32", "64"},
		"durasi_menit": {"60"}, "aktif": {"1"},
	})
	if strings.Contains(locURL, "galat=") {
		t.Fatalf("buat jadwal gagal: %s", locURL)
	}
	if strings.Contains(body, "live dimulai segera") ||
		!strings.Contains(body, "akan dilewati") ||
		!strings.Contains(body, "live manual") {
		t.Errorf("pesan simpan tidak jujur soal manual live: loc=%s", locURL)
	}
	// Tick mencatat run jadwal dilewati, siaran manual tetap live.
	e.panel.scheduler.Tick()
	var result, reason string
	if err := e.db.QueryRow(`SELECT result, error_message FROM runs
		WHERE schedule_id IS NOT NULL`).Scan(&result, &reason); err != nil {
		t.Fatal(err)
	}
	if result != "dilewati" || !strings.Contains(reason, "live manual") {
		t.Errorf("run jadwal = %q %q, mau dilewati/live manual", result, reason)
	}
	if snap, _ := e.panel.engine.Snapshot(st.ID); snap.Status != engine.StatusLive ||
		snap.Owner != engine.OwnerManual {
		t.Errorf("siaran manual terganggu: %+v", snap)
	}
}
