package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/awanservers/GoWanStream/internal/db"
	"github.com/awanservers/GoWanStream/internal/destinations"
	"github.com/awanservers/GoWanStream/internal/engine"
	"github.com/awanservers/GoWanStream/internal/scheduler"
)

// Senin 21 Des 2026 08.00 WIB, jam palsu scheduler untuk tes
// beranda/lonceng/pengaturan (badge 24 jam + jadwal terdekat
// deterministik).
var berandaNow = time.Date(2026, 12, 21, 8, 0, 0, 0,
	time.FixedZone("WIB", 7*3600))

func newBerandaEnv(t *testing.T) *testEnv {
	t.Helper()
	return newTestEnvMutate(t, func(s *Server) {
		s.scheduler.SetClock(func() time.Time { return berandaNow })
		s.diskFreeFn = func(string) (uint64, error) {
			return 42 << 30, nil
		}
		s.diskUsageFn = func(string) (uint64, uint64, error) {
			return 100 << 30, 42 << 30, nil
		}
	})
}

func TestBerandaKosongDanLoncengTanpaBadge(t *testing.T) {
	e := newBerandaEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)

	resp, body := do(t, c, "GET", e.srv.URL+"/", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d", resp.StatusCode)
	}
	for _, mau := range []string{
		"Sedang live", "Belum ada stream", "Upload video", "buat stream",
		"Jadwal terdekat", "Belum ada jadwal aktif", "Buat jadwal",
		"Aset dan playlist", "Belum ada aset",
		"Riwayat terakhir", "Belum ada riwayat live",
		"Server", "Sisa disk folder data", "42.0 GiB",
		"Penggunaan Disk", "NORMAL", "58% terpakai", "100.0 GiB",
		"Status Stream", "Akses Cepat", "Timezone Server:", "WIB",
		"Server Aktif", "Kecilkan",
		"Server berjalan", "Asia/Jakarta", "v0.2.0-dev",
		// Lonceng desktop + HP, dropdown kosong jujur.
		"Notifikasi", "Tidak ada notifikasi",
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("beranda kosong tidak memuat %q", mau)
		}
	}
	if strings.Contains(body, "notif-badge") {
		t.Error("badge lonceng tampil padahal tidak ada kegagalan")
	}
	if n := strings.Count(body, `class="notif"`); n != 2 {
		t.Errorf("lonceng tampil %d kali, mau 2 (desktop + HP)", n)
	}
	// Tanpa login beranda + pengaturan redirect login.
	anon := newClient(t)
	for _, path := range []string{"/", "/pengaturan"} {
		resp, _ = do(t, anon, "GET", e.srv.URL+path, nil)
		if resp.StatusCode != http.StatusSeeOther ||
			resp.Header.Get("Location") != "/login" {
			t.Errorf("GET %s anon = %d -> %q, mau 303 /login",
				path, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
}

func TestBerandaIsiDanLoncengBadgeHanyaGagal24Jam(t *testing.T) {
	skipTanpaFFmpeg(t)
	e := newBerandaEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)

	video := makeWebVideo(t, e, "ambient.mp4", 4)
	seed := []string{
		`INSERT INTO assets (kind, name, path, probe_status, readiness, readiness_reason)
		 VALUES ('video', 'belum.mp4', 'assets/video/belum.mp4', 'selesai', 'not_ready', 'GOP terlalu panjang')`,
		`INSERT INTO assets (kind, name, path, probe_status, readiness)
		 VALUES ('video', 'proses.mp4', 'assets/video/proses.mp4', 'memproses', 'not_ready')`,
		`INSERT INTO assets (kind, name, path, probe_status, readiness)
		 VALUES ('audio', 'lagu.mp3', 'assets/audio/lagu.mp3', 'selesai', 'ready')`,
		`INSERT INTO assets (kind, name, path, probe_status, readiness)
		 VALUES ('gambar', 'sampul.jpg', 'assets/gambar/sampul.jpg', 'selesai', 'ready')`,
		`INSERT INTO playlists (id, name) VALUES (1, 'Ambient Malam')`,
		fmt.Sprintf(`INSERT INTO playlist_items (playlist_id, asset_id, position)
		 VALUES (1, %d, 1)`, video),
	}
	for _, q := range seed {
		if _, err := e.db.Exec(q); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	rtmp := newRTMPTes(t)
	rtmp.start()
	dest := buatTujuan(t, e, "Lokal", rtmp.url(), "key-beranda-123456")
	res, err := e.db.Exec(`INSERT INTO streams
		(name, asset_id, destination_id, loop) VALUES ('Ambient Live', ?, ?, 1)`,
		video, dest)
	if err != nil {
		t.Fatal(err)
	}
	streamID, _ := res.LastInsertId()
	if _, err := e.panel.scheduler.Create(scheduler.Input{
		StreamID: streamID, Kind: scheduler.KindHarian, Clock: "19:00",
		DurationMinutes: 120, Days: 127, Enabled: true,
	}); err != nil {
		t.Fatalf("buat jadwal: %v", err)
	}
	// Riwayat: gagal 1 jam lalu (badge), gagal 25 jam lalu (tidak
	// badge), dilewati 2 jam lalu (dropdown tanpa badge), selesai,
	// gagal/dilewati ber-finished_at masa depan (jam mundur: tidak
	// badge, tidak dropdown).
	runs := []struct {
		name, result, reason string
		at                   time.Time
	}{
		{"Gagal Baru", "gagal", "koneksi RTMP putus", berandaNow.Add(-time.Hour)},
		{"Gagal Lama", "gagal", "koneksi lama", berandaNow.Add(-25 * time.Hour)},
		{"Jadwal Lewat", "dilewati", "stream sudah live manual", berandaNow.Add(-2 * time.Hour)},
		{"Selesai Kemarin", "selesai", "", berandaNow.Add(-3 * time.Hour)},
		{"Gagal Masa Depan", "gagal", "jam mundur", berandaNow.Add(2 * time.Hour)},
		{"Dilewati Masa Depan", "dilewati", "jam mundur", berandaNow.Add(3 * time.Hour)},
	}
	for _, run := range runs {
		at := run.at.UTC().Format(time.RFC3339)
		started := at
		if run.at.After(berandaNow) {
			// started_at tetap lampau supaya urutan Riwayat
			// terakhir tidak tergeser; yang masa depan hanya
			// finished_at-nya (jam mundur sesudah gagal).
			started = berandaNow.Add(-4 * time.Hour).
				UTC().Format(time.RFC3339)
		}
		if _, err := e.db.Exec(`INSERT INTO runs
			(stream_id, stream_name, owner, started_at, finished_at, result, error_message)
			VALUES (?, ?, 'manual', ?, ?, ?, ?)`,
			streamID, run.name, started, at, run.result, run.reason); err != nil {
			t.Fatal(err)
		}
	}
	// Stream benar-benar live untuk bagian Sedang live + lonceng.
	if err := e.panel.engine.Start(streamID, engine.OwnerManual); err != nil {
		t.Fatalf("start stream: %v", err)
	}
	waitSnapshot(t, e, streamID, engine.StatusLive, 10*time.Second)
	defer e.panel.engine.Stop(streamID)

	resp, body := do(t, c, "GET", e.srv.URL+"/", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d", resp.StatusCode)
	}
	for _, mau := range []string{
		// Sedang live nyata.
		"Ambient Live", "LIVE", "berjalan",
		// Jadwal terdekat berlabel zona + durasi.
		"Jadwal terdekat", "19.00 WIB", "durasi 2 jam",
		"21 Des 2026, 19.00 WIB",
		// Ringkasan aset + playlist.
		"BELUM READY", "Sedang diperiksa", "Playlist",
		// Riwayat terakhir.
		"Gagal Baru", "Jadwal Lewat", "Selesai Kemarin",
		// Dropdown lonceng.
		"Gagal dalam 24 jam terakhir",
		"Jadwal dilewati dalam 24 jam terakhir",
		"Sedang live",
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("beranda isi tidak memuat %q", mau)
		}
	}
	// Badge persis 1 (gagal baru saja; gagal lama + dilewati tidak
	// ikut), tampil di lonceng desktop dan HP.
	if n := strings.Count(body, `class="notif-badge">1<`); n != 2 {
		t.Errorf("badge \"1\" tampil %d kali, mau 2 (desktop + HP)", n)
	}
	if strings.Contains(body, `class="notif-badge">2<`) ||
		strings.Contains(body, `class="notif-badge">3<`) {
		t.Error("badge menghitung gagal lama / dilewati")
	}
	// Jumlah aset per jenis tampil (video 3, audio 1, gambar 1).
	for _, mau := range []string{
		`<span class="k">Video</span><span class="v">3</span>`,
		`<span class="k">Audio</span><span class="v">1</span>`,
		`<span class="k">Gambar</span><span class="v">1</span>`,
		`<span class="k">BELUM READY</span><span class="v">1 aset`,
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("ringkasan aset tidak memuat %q", mau)
		}
	}
}

func TestPengaturanAplikasiTimezoneBatasUploadAuthCSRF(t *testing.T) {
	e := newBerandaEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)

	// Jadwal harian untuk membuktikan next_run dihitung ulang.
	if _, err := e.db.Exec(`INSERT INTO assets (id, kind, name, path)
		VALUES (1, 'video', 'a.mp4', 'assets/video/a.mp4')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO destinations (id, name, rtmp_url)
		VALUES (1, 'Tujuan', 'rtmp://127.0.0.1/live')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO streams
		(id, name, asset_id, destination_id) VALUES (1, 'Ambient', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	sch, err := e.panel.scheduler.Create(scheduler.Input{
		StreamID: 1, Kind: scheduler.KindHarian, Clock: "19:00",
		DurationMinutes: 60, Days: 127, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	resp, body := do(t, c, "GET", e.srv.URL+"/pengaturan", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /pengaturan = %d", resp.StatusCode)
	}
	for _, mau := range []string{
		"Zona waktu aktif", "Asia/Jakarta", "Asia/Makassar",
		"Asia/Jayapura", "UTC", "Zona lain (nama IANA)",
		"Batas upload per file", "10.0 GiB", "Ganti password",
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("pengaturan tidak memuat %q", mau)
		}
	}
	csrf := csrfFrom(t, body)

	// Tanpa login POST ditolak redirect; tanpa CSRF 403.
	anon := newClient(t)
	resp, _ = do(t, anon, "POST", e.srv.URL+"/pengaturan/aplikasi",
		url.Values{"timezone": {"Asia/Makassar"}, "max_upload_gb": {"2"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("POST aplikasi anon = %d, mau 303 login", resp.StatusCode)
	}
	resp, _ = do(t, c, "POST", e.srv.URL+"/pengaturan/aplikasi",
		url.Values{"timezone": {"Asia/Makassar"}, "max_upload_gb": {"2"}})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("POST aplikasi tanpa CSRF = %d, mau 403", resp.StatusCode)
	}
	// Zona tidak valid: 400, settings + next_run tidak berubah.
	resp, body = do(t, c, "POST", e.srv.URL+"/pengaturan/aplikasi",
		url.Values{
			"csrf_token": {csrf}, "timezone": {"Asia/Jakarta"},
			"timezone_custom": {"Asia/TidakAda"}, "max_upload_gb": {"2"},
		})
	if resp.StatusCode != http.StatusBadRequest ||
		!strings.Contains(body, "tidak dikenal") {
		t.Fatalf("zona invalid = %d, body: %s", resp.StatusCode, body)
	}
	// Batas upload tidak valid: 400.
	resp, _ = do(t, c, "POST", e.srv.URL+"/pengaturan/aplikasi",
		url.Values{
			"csrf_token": {csrf}, "timezone": {"Asia/Jakarta"},
			"max_upload_gb": {"nol"},
		})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("batas upload invalid = %d, mau 400", resp.StatusCode)
	}
	if tz, err := e.panel.settings.Timezone(); err != nil ||
		tz != "Asia/Jakarta" {
		t.Fatalf("timezone berubah padahal invalid: %q %v", tz, err)
	}

	// Valid: zona custom Makassar + batas 2,5 GB (koma desimal).
	resp, _ = do(t, c, "POST", e.srv.URL+"/pengaturan/aplikasi",
		url.Values{
			"csrf_token": {csrf}, "timezone": {"Asia/Jakarta"},
			"timezone_custom": {"Asia/Makassar"}, "max_upload_gb": {"2,5"},
		})
	if resp.StatusCode != http.StatusSeeOther ||
		resp.Header.Get("Location") != "/pengaturan?ok=aplikasi" {
		t.Fatalf("POST aplikasi valid = %d -> %q",
			resp.StatusCode, resp.Header.Get("Location"))
	}
	if tz, err := e.panel.settings.Timezone(); err != nil ||
		tz != "Asia/Makassar" {
		t.Fatalf("timezone sesudah simpan = %q %v", tz, err)
	}
	maxUpload, err := e.panel.settings.MaxUploadBytes()
	if err != nil || maxUpload != 5<<29 { // 2,5 GiB
		t.Fatalf("batas upload = %d %v, mau %d", maxUpload, err, 5<<29)
	}
	// next_run jadwal dihitung ulang: 19.00 Makassar = 18.00 WIB.
	makassar, _ := time.LoadLocation("Asia/Makassar")
	wantNext := time.Date(2026, 12, 21, 19, 0, 0, 0, makassar)
	got, err := e.panel.scheduler.Get(sch.ID)
	if err != nil || got.NextRunAt == nil || !got.NextRunAt.Equal(wantNext) {
		t.Fatalf("next_run sesudah ganti zona = %v %v, mau %v",
			got.NextRunAt, err, wantNext)
	}
	// Halaman menampilkan zona aktif + batas baru.
	_, body = do(t, c, "GET", e.srv.URL+"/pengaturan?ok=aplikasi", nil)
	for _, mau := range []string{
		"Pengaturan disimpan", "Asia/Makassar", "2.5 GiB",
		`value="Asia/Makassar" selected`,
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("pengaturan sesudah simpan tidak memuat %q", mau)
		}
	}

	// Batas baru benar-benar dipakai upload: init 3 GB ditolak 413,
	// init kecil diterima.
	csrf = csrfFrom(t, body)
	resp, b := doJSON(t, c, "POST", e.srv.URL+"/api/aset/upload/init",
		[]byte(fmt.Sprintf(`{"jenis":"video","nama":"besar.mp4","ukuran":%d}`,
			3<<30)),
		map[string]string{
			"Content-Type": "application/json", "X-CSRF-Token": csrf,
		})
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("init melebihi batas baru = %d (%s), mau 413",
			resp.StatusCode, b)
	}
	resp, b = doJSON(t, c, "POST", e.srv.URL+"/api/aset/upload/init",
		[]byte(`{"jenis":"video","nama":"kecil.mp4","ukuran":1024}`),
		map[string]string{
			"Content-Type": "application/json", "X-CSRF-Token": csrf,
		})
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("init di bawah batas = %d (%s)", resp.StatusCode, b)
	}
}

// Boot panel menjalankan reconcile + tick boot sebelum melayani:
// status/run basi dibersihkan, jendela jadwal yang sudah lewat
// ditutup jujur, tidak ada yang dihidupkan.
func TestBootPanelReconcileSebelumMelayani(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	database, err := db.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	if err := db.NewSettings(database).SeedTimezone("Asia/Jakarta"); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)
	pastEnd := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	next := time.Now().Add(22 * time.Hour).UTC().Format(time.RFC3339)
	seed := []string{
		`INSERT INTO assets (id, kind, name, path)
		 VALUES (1, 'video', 'a.mp4', 'assets/video/a.mp4')`,
		`INSERT INTO destinations (id, name, rtmp_url)
		 VALUES (1, 'Tujuan', 'rtmp://127.0.0.1/live')`,
		// Stream manual live basi + run terbuka.
		`INSERT INTO streams (id, name, asset_id, destination_id, status, generation, owner)
		 VALUES (1, 'Manual Basi', 1, 1, 'live', 3, 'manual')`,
		`INSERT INTO runs (id, stream_id, stream_name, owner, started_at)
		 VALUES (1, 1, 'Manual Basi', 'manual', '` + past + `')`,
		// Jadwal jendelanya berjalan tapi sudah lewat selagi mati.
		`INSERT INTO streams (id, name, asset_id, destination_id, status, generation, owner)
		 VALUES (2, 'Jadwal Basi', 1, 1, 'live', 5, 'jadwal')`,
		`INSERT INTO schedules (id, stream_id, kind, start_time,
			duration_minutes, days, enabled, next_run_at,
			window_start_at, window_end_at, window_stream_id,
			window_run_id, window_state)
		 VALUES (1, 2, 'harian', '19:00', 60, 127, 1, '` + next + `',
			'` + past + `', '` + pastEnd + `', 2, NULL, 'berjalan')`,
		`INSERT INTO runs (id, stream_id, stream_name, schedule_id, owner, started_at)
		 VALUES (2, 2, 'Jadwal Basi', 1, 'jadwal', '` + past + `')`,
		`UPDATE schedules SET window_run_id = 2 WHERE id = 1`,
	}
	for _, q := range seed {
		if _, err := database.Exec(q); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	panel, err := New(database, dataDir, "0.2.0-dev", "", "")
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}
	defer panel.Close()
	srv := httptest.NewServer(panel.Handler())
	defer srv.Close()

	// Sesudah New kembali (sebelum request apa pun) reconcile +
	// tick boot sudah selesai.
	for _, id := range []int64{1, 2} {
		var status, reason string
		if err := database.QueryRow(`SELECT status, stop_reason
			FROM streams WHERE id = ?`, id).Scan(&status, &reason); err != nil {
			t.Fatal(err)
		}
		if status != "stopped" || reason != "Server berhenti" {
			t.Errorf("stream %d = %q/%q, mau stopped/Server berhenti",
				id, status, reason)
		}
	}
	var open int
	if err := database.QueryRow(
		`SELECT COUNT(*) FROM runs WHERE result IS NULL`).Scan(&open); err != nil {
		t.Fatal(err)
	}
	if open != 0 {
		t.Errorf("run terbuka yatim %d sesudah boot", open)
	}
	var windowState string
	if err := database.QueryRow(
		`SELECT window_state FROM schedules WHERE id = 1`).
		Scan(&windowState); err != nil {
		t.Fatal(err)
	}
	if windowState == "berjalan" {
		t.Error("jendela lewat masih berjalan sesudah boot")
	}
	// Panel melayani normal sesudahnya.
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz sesudah boot = %v %v", resp, err)
	}
	resp.Body.Close()
}

// Mayor Task 9 jalur boot sungguhan (web.New = reconcile + tick
// boot sinkron): crash persis saat stopping di tengah jendela
// jadwal tidak me-resume jendela itu. Seed persis keadaan crash:
// stream stopping + stop_reason tersimpan supervisor sebelum kill
// grace, run jadwal masih terbuka, jendela masih berjalan.
// Kontrol crash saat live tetap dilanjutkan sisa durasi.
func TestBootPanelCrashSaatStoppingTidakResume(t *testing.T) {
	cases := []struct {
		nama       string
		status     string
		reason     string
		wantWindow string
		wantRuns   int
	}{
		{"stop manual", "stopping", "Dihentikan manual",
			scheduler.WindowDihentikanManual, 1},
		{"jadwal dihapus", "stopping", "Jadwal dihapus",
			scheduler.WindowSelesai, 1},
		{"restart manual", "stopping", "Restart manual",
			scheduler.WindowDihentikanManual, 1},
		{"jadwal dinonaktifkan", "stopping", "Jadwal dinonaktifkan",
			scheduler.WindowSelesai, 1},
		// Kontrol: crash saat live dilanjutkan (run baru jadwal).
		{"crash live", "live", "", scheduler.WindowBerjalan, 2},
		// Crash di tengah shutdown: sama, dilanjutkan.
		{"crash shutdown", "stopping", "Server berhenti",
			scheduler.WindowBerjalan, 2},
	}
	for _, tc := range cases {
		t.Run(tc.nama, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			if err := os.MkdirAll(
				filepath.Join(dataDir, "assets", "video"), 0o755); err != nil {
				t.Fatal(err)
			}
			// File aset harus ada supaya resume kontrol benar
			// start (isinya tidak perlu video valid: run tercatat
			// dan ffmpeg retry, itu bukti resume-nya).
			if err := os.WriteFile(filepath.Join(dataDir,
				"assets", "video", "a.mp4"), []byte("dummy"), 0o644); err != nil {
				t.Fatal(err)
			}
			database, err := db.Open(filepath.Join(dataDir, "test.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			if err := db.Migrate(database); err != nil {
				t.Fatal(err)
			}
			if err := db.NewSettings(database).
				SeedTimezone("Asia/Jakarta"); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			start := now.Add(-30 * time.Minute).UTC().Format(time.RFC3339)
			end := now.Add(90 * time.Minute).UTC().Format(time.RFC3339)
			next := now.Add(23 * time.Hour).UTC().Format(time.RFC3339)
			// Tujuan dibuat lewat store supaya stream key
			// terenkripsi terbaca engine saat resume kontrol.
			cipher, err := destinations.NewCipher(
				"secret-tes-boot-123", dataDir)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := destinations.NewStore(database, cipher).
				Create("Tujuan", "rtmp://127.0.0.1:1/live",
					"key-tes-boot-123"); err != nil {
				t.Fatal(err)
			}
			seed := []string{
				`INSERT INTO assets (id, kind, name, path, probe_status, readiness)
				 VALUES (1, 'video', 'a.mp4', 'assets/video/a.mp4', 'selesai', 'ready')`,
				`INSERT INTO streams (id, name, asset_id, destination_id, status, generation, owner, stop_reason)
				 VALUES (1, 'Ambient', 1, 1, '` + tc.status + `', 4, 'jadwal', '` + tc.reason + `')`,
				`INSERT INTO schedules (id, stream_id, kind, start_time,
					duration_minutes, days, enabled, next_run_at,
					window_start_at, window_end_at, window_stream_id,
					window_run_id, window_state)
				 VALUES (1, 1, 'harian', '19:00', 120, 127, 1, '` + next + `',
					'` + start + `', '` + end + `', 1, NULL, 'berjalan')`,
				`INSERT INTO runs (id, stream_id, stream_name, schedule_id, owner, started_at)
				 VALUES (1, 1, 'Ambient', 1, 'jadwal', '` + start + `')`,
				`UPDATE schedules SET window_run_id = 1 WHERE id = 1`,
			}
			for _, q := range seed {
				if _, err := database.Exec(q); err != nil {
					t.Fatalf("seed: %v", err)
				}
			}
			panel, err := New(database, dataDir, "0.2.0-dev", "",
				"secret-tes-boot-123")
			if err != nil {
				t.Fatalf("web.New: %v", err)
			}
			defer panel.Close()

			var windowState string
			if err := database.QueryRow(
				`SELECT window_state FROM schedules WHERE id = 1`).
				Scan(&windowState); err != nil {
				t.Fatal(err)
			}
			if windowState != tc.wantWindow {
				rows, _ := database.Query(`SELECT id,
					COALESCE(result, ''), error_message FROM runs
					ORDER BY id`)
				var dump []string
				for rows != nil && rows.Next() {
					var id int64
					var res, msg string
					_ = rows.Scan(&id, &res, &msg)
					dump = append(dump, fmt.Sprintf("%d:%s/%s", id, res, msg))
				}
				if rows != nil {
					rows.Close()
				}
				t.Errorf("window_state = %q, mau %q; runs: %v",
					windowState, tc.wantWindow, dump)
			}
			var runs int
			if err := database.QueryRow(
				`SELECT COUNT(*) FROM runs`).Scan(&runs); err != nil {
				t.Fatal(err)
			}
			if runs != tc.wantRuns {
				t.Errorf("jumlah run = %d, mau %d (resume hanya kontrol)",
					runs, tc.wantRuns)
			}
			// Run asal tertutup dengan alasan yang benar: alasan
			// stopping dipertahankan, kontrol Server berhenti.
			wantReason := tc.reason
			if wantReason == "" {
				wantReason = "Server berhenti"
			}
			var result, reason string
			if err := database.QueryRow(`SELECT COALESCE(result, ''),
				error_message FROM runs WHERE id = 1`).
				Scan(&result, &reason); err != nil {
				t.Fatal(err)
			}
			if result != "dihentikan" || reason != wantReason {
				t.Errorf("run asal = %q/%q, mau dihentikan/%q",
					result, reason, wantReason)
			}
			if tc.wantRuns == 2 {
				// Resume: run baru terbuka milik jadwal ini.
				var owner string
				var schedID int64
				if err := database.QueryRow(`SELECT owner,
					COALESCE(schedule_id, 0) FROM runs WHERE id = 2`).
					Scan(&owner, &schedID); err != nil {
					t.Fatal(err)
				}
				if owner != "jadwal" || schedID != 1 {
					t.Errorf("run resume owner/jadwal = %q/%d",
						owner, schedID)
				}
			} else {
				var status, streamReason string
				if err := database.QueryRow(`SELECT status, stop_reason
					FROM streams WHERE id = 1`).
					Scan(&status, &streamReason); err != nil {
					t.Fatal(err)
				}
				if status != "stopped" || streamReason != wantReason {
					t.Errorf("stream = %q/%q, mau stopped/%q",
						status, streamReason, wantReason)
				}
			}
		})
	}
}

// Simpan Pengaturan cuma ganti batas upload (zona sama) tidak
// boleh menghitung ulang next_run: occurrence penyatuan DST di
// dalam jendela berjalan tetap utuh.
func TestPengaturanSimpanCumaBatasUploadZonaSama(t *testing.T) {
	e := newBerandaEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	if err := e.panel.settings.SetTimezone("America/New_York"); err != nil {
		t.Fatal(err)
	}
	// Jendela berjalan + next_run occurrence di dalam jendela
	// (penyatuan DST), relatif jam palsu berandaNow.
	winStart := berandaNow.Add(-12 * time.Hour).UTC().Format(time.RFC3339)
	winEnd := berandaNow.Add(12 * time.Hour).UTC().Format(time.RFC3339)
	nextIn := berandaNow.Add(time.Hour).UTC().Format(time.RFC3339)
	seed := []string{
		`INSERT INTO assets (id, kind, name, path, probe_status, readiness)
		 VALUES (1, 'video', 'a.mp4', 'assets/video/a.mp4', 'selesai', 'ready')`,
		`INSERT INTO destinations (id, name, rtmp_url)
		 VALUES (1, 'Tujuan', 'rtmp://127.0.0.1/live')`,
		`INSERT INTO streams (id, name, asset_id, destination_id, status, owner)
		 VALUES (1, 'Ambient', 1, 1, 'live', 'jadwal')`,
		`INSERT INTO schedules (id, stream_id, kind, start_time,
			duration_minutes, days, enabled, next_run_at,
			window_start_at, window_end_at, window_stream_id,
			window_run_id, window_state)
		 VALUES (1, 1, 'harian', '00:00', 1440, 127, 1, '` + nextIn + `',
			'` + winStart + `', '` + winEnd + `', 1, NULL, 'berjalan')`,
	}
	for _, q := range seed {
		if _, err := e.db.Exec(q); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	_, body := do(t, c, "GET", e.srv.URL+"/pengaturan", nil)
	csrf := csrfFrom(t, body)
	resp, _ := do(t, c, "POST", e.srv.URL+"/pengaturan/aplikasi",
		url.Values{
			"csrf_token": {csrf}, "timezone": {"America/New_York"},
			"max_upload_gb": {"3"},
		})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST simpan batas saja = %d, mau 303", resp.StatusCode)
	}
	if maxUpload, err := e.panel.settings.MaxUploadBytes(); err != nil ||
		maxUpload != 3<<30 {
		t.Fatalf("batas upload = %d %v, mau 3 GiB", maxUpload, err)
	}
	got, err := e.panel.scheduler.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	if got.NextRunAt == nil ||
		!got.NextRunAt.Equal(berandaNow.Add(time.Hour)) {
		t.Fatalf("next_run penyatuan berubah jadi %v, mau tetap %v",
			got.NextRunAt, berandaNow.Add(time.Hour))
	}
}

// Minor: formatGB batas sangat kecil rapi dan simpan ulang nilai
// tampilannya tidak ditolak batas minimal.
func TestFormatGBBatasKecilRapiSimpanUlang(t *testing.T) {
	cases := map[int64]string{
		1 << 20:   "0.001", // 1 MiB, batas minimal
		1073742:   "0.001", // hasil parse 0,001 GB
		2 << 20:   "0.001953",
		100 << 20: "0.097656",
		5 << 29:   "2.5",
		10 << 30:  "10",
		1 << 40:   "1024",
	}
	for n, want := range cases {
		if got := formatGB(n); got != want {
			t.Errorf("formatGB(%d) = %q, mau %q", n, got, want)
		}
		bytes, msg := parseMaxUploadGB(formatGB(n))
		if msg != "" {
			t.Errorf("simpan ulang formatGB(%d)=%q ditolak: %s",
				n, formatGB(n), msg)
		}
		if bytes < 1<<20 {
			t.Errorf("simpan ulang formatGB(%d) = %d byte di bawah minimal",
				n, bytes)
		}
	}
}

// Badge disk beranda ikut status: NORMAL hijau, WASPADA oranye,
// PENUH merah — bukan selalu hijau.
func TestBerandaBadgeDiskIkutStatus(t *testing.T) {
	e := newBerandaEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	for _, kasus := range []struct {
		free  uint64
		mau   string
		tidak string
	}{
		{42 << 30, `<span class="badge badge-normal">NORMAL</span>`, "WASPADA"},
		{20 << 30, `<span class="badge badge-proses">WASPADA</span>`, "badge-normal"},
		{5 << 30, `<span class="badge badge-belum">PENUH</span>`, "badge-normal"},
	} {
		free := kasus.free
		e.panel.diskUsageFn = func(string) (uint64, uint64, error) {
			return 100 << 30, free, nil
		}
		resp, body := do(t, c, "GET", e.srv.URL+"/", nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET / = %d", resp.StatusCode)
		}
		if !strings.Contains(body, kasus.mau) {
			t.Errorf("badge disk tidak memuat %q", kasus.mau)
		}
		if strings.Contains(body, kasus.tidak) {
			t.Errorf("badge disk masih memuat %q", kasus.tidak)
		}
	}
}
