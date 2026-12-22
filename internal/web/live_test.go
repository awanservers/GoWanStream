package web

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/awanservers/GoWanStream/internal/engine"
)

// ---------- helper video + RTMP lokal ----------

func skipTanpaFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg tidak ada di PATH")
	}
}

// makeWebVideo file video H.264+AAC asli + baris aset READY.
func makeWebVideo(t *testing.T, e *testEnv, name string, dur float64) int64 {
	t.Helper()
	skipTanpaFFmpeg(t)
	rel := "assets/video/" + name
	abs := filepath.Join(e.dataDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=320x240:rate=15:duration=%v", dur),
		"-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=440:duration=%v", dur),
		"-c:v", "libx264", "-b:v", "600k", "-g", "30", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-shortest", abs)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("buat video tes: %v\n%s", err, out)
	}
	res, err := e.db.Exec(`INSERT INTO assets
		(kind, name, path, duration_seconds, video_codec, audio_codec,
		 width, height, fps, probe_status, readiness)
		VALUES ('video', ?, ?, ?, 'h264', 'aac', 320, 240, 15, 'selesai', 'ready')`,
		name, rel, dur)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// rtmpTes server RTMP lokal ffmpeg listen (satu publisher per sesi,
// keluar sendiri sesudah publisher putus; start lagi untuk sesi baru).
type rtmpTes struct {
	t    *testing.T
	dir  string
	port int
	mu   sync.Mutex
	cmd  *exec.Cmd
	done chan struct{}
	seq  int
}

func newRTMPTes(t *testing.T) *rtmpTes {
	t.Helper()
	skipTanpaFFmpeg(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	s := &rtmpTes{t: t, dir: t.TempDir(), port: port}
	t.Cleanup(s.stop)
	return s
}

func (s *rtmpTes) url() string {
	return "rtmp://127.0.0.1:" + strconv.Itoa(s.port) + "/live"
}

func (s *rtmpTes) start() {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cmd != nil {
		return
	}
	s.seq++
	file := filepath.Join(s.dir, fmt.Sprintf("terima-%d.flv", s.seq))
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-listen", "1", "-i", s.url(), "-c", "copy", file)
	if err := cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	s.cmd = cmd
	done := make(chan struct{})
	s.done = done
	go func() {
		_ = cmd.Wait()
		s.mu.Lock()
		if s.cmd == cmd {
			s.cmd = nil
		}
		s.mu.Unlock()
		close(done)
	}()
	time.Sleep(300 * time.Millisecond) // waktu bind listener
}

func (s *rtmpTes) stop() {
	s.mu.Lock()
	cmd, done := s.cmd, s.done
	s.mu.Unlock()
	if cmd == nil {
		return
	}
	_ = cmd.Process.Kill()
	<-done
}

// waitExitStart menunggu listener sesi lama keluar lalu menyalakan
// listener baru di port sama (untuk restart stream).
func (s *rtmpTes) waitExitStart(timeout time.Duration) {
	s.t.Helper()
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(timeout):
			s.t.Fatal("listener RTMP lama tidak keluar")
		}
	}
	s.start()
}

func waitSnapshot(t *testing.T, e *testEnv, id int64, want engine.Status, timeout time.Duration) engine.Snapshot {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var snap engine.Snapshot
	for time.Now().Before(deadline) {
		var err error
		snap, err = e.panel.engine.Snapshot(id)
		if err == nil && snap.Status == want {
			return snap
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("stream %d tidak jadi %s dalam %s (terakhir %s, error %q)",
		id, want, timeout, snap.Status, snap.LastError)
	return snap
}

func liveCSRF(t *testing.T, e *testEnv, c *http.Client) string {
	t.Helper()
	_, body := do(t, c, "GET", e.srv.URL+"/live", nil)
	return csrfFrom(t, body)
}

func postLive(t *testing.T, e *testEnv, c *http.Client, path string, form url.Values) (string, string) {
	t.Helper()
	resp, _ := do(t, c, "POST", e.srv.URL+path, form)
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST %s = %d, mau 303", path, resp.StatusCode)
	}
	_, body := do(t, c, "GET", e.srv.URL+loc, nil)
	return loc, body
}

func buatTujuan(t *testing.T, e *testEnv, name, rtmpURL, key string) int64 {
	t.Helper()
	d, err := e.panel.destinations.Create(name, rtmpURL, key)
	if err != nil {
		t.Fatal(err)
	}
	return d.ID
}

func buatStreamHTTP(t *testing.T, e *testEnv, c *http.Client, csrf, name string, assetID, playlistID, destID int64) int64 {
	t.Helper()
	form := url.Values{
		"csrf_token": {csrf}, "nama": {name}, "loop": {"1"},
		"tujuan_id": {fmt.Sprint(destID)},
	}
	if assetID > 0 {
		form.Set("aset_id", fmt.Sprint(assetID))
	}
	if playlistID > 0 {
		form.Set("playlist_id", fmt.Sprint(playlistID))
	}
	loc, _ := postLive(t, e, c, "/live/stream", form)
	if strings.Contains(loc, "galat=") {
		t.Fatalf("buat stream %q gagal: %s", name, loc)
	}
	var id int64
	if err := e.db.QueryRow(`SELECT id FROM streams WHERE name = ?`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// ---------- auth + CSRF ----------

func TestLiveRiwayatAuthCSRF(t *testing.T) {
	e := newTestEnv(t)
	anon := newClient(t)
	for _, path := range []string{"/live", "/riwayat"} {
		resp, _ := do(t, anon, "GET", e.srv.URL+path, nil)
		if resp.StatusCode != http.StatusSeeOther {
			t.Errorf("GET %s anon = %d, mau 303 login", path, resp.StatusCode)
		}
	}
	resp, body := do(t, anon, "GET", e.srv.URL+"/live/events", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /live/events anon = %d, mau 401", resp.StatusCode)
	}
	if strings.Contains(body, "event:") {
		t.Error("SSE anon tidak boleh mengirim event")
	}
	c := newClient(t)
	e.setupAdmin(t, c)
	for _, path := range []string{
		"/live/stream", "/live/stream/1/ubah", "/live/stream/1/hapus",
		"/live/stream/1/start", "/live/stream/1/stop", "/live/stream/1/restart",
	} {
		resp, _ := do(t, c, "POST", e.srv.URL+path, url.Values{"nama": {"X"}})
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("POST %s tanpa CSRF = %d, mau 403", path, resp.StatusCode)
		}
	}
	// Riwayat anon sesudah setup tetap ditolak; login boleh.
	resp, _ = do(t, c, "GET", e.srv.URL+"/riwayat", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /riwayat login = %d", resp.StatusCode)
	}
}

// ---------- CRUD + validasi ----------

func TestStreamCRUDWebValidasi(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	vid := insertWebAsset(t, e, "video", "ambient.mp4", 30, "ready", "")
	audio := insertWebAsset(t, e, "audio", "lagu.mp3", 0, "ready", "")
	dest := buatTujuan(t, e, "YouTube", "rtmp://127.0.0.1/live", "key-12345678")
	if _, err := e.db.Exec(`INSERT INTO playlists (name) VALUES ('Kosong')`); err != nil {
		t.Fatal(err)
	}
	csrf := liveCSRF(t, e, c)

	kasus := []struct {
		form url.Values
		mau  string
	}{
		{url.Values{"nama": {""}, "aset_id": {fmt.Sprint(vid)}, "tujuan_id": {fmt.Sprint(dest)}},
			"Nama stream tidak boleh kosong"},
		{url.Values{"nama": {"S"}, "aset_id": {fmt.Sprint(vid)}, "playlist_id": {"1"}, "tujuan_id": {fmt.Sprint(dest)}},
			"satu sumber saja"},
		{url.Values{"nama": {"S"}, "tujuan_id": {fmt.Sprint(dest)}},
			"Pilih sumber dulu"},
		{url.Values{"nama": {"S"}, "aset_id": {fmt.Sprint(audio)}, "tujuan_id": {fmt.Sprint(dest)}},
			"bukan video"},
		{url.Values{"nama": {"S"}, "playlist_id": {"1"}, "tujuan_id": {fmt.Sprint(dest)}},
			"masih kosong"},
		{url.Values{"nama": {"S"}, "aset_id": {fmt.Sprint(vid)}, "tujuan_id": {"9999"}},
			"Tujuan yang dipilih tidak ditemukan"},
		{url.Values{"nama": {"S"}, "aset_id": {fmt.Sprint(vid)}},
			"Pilih tujuan dulu"},
	}
	for _, k := range kasus {
		k.form.Set("csrf_token", csrf)
		loc, body := postLive(t, e, c, "/live/stream", k.form)
		if !strings.Contains(loc, "galat=") || !strings.Contains(body, k.mau) {
			t.Errorf("form %v: mau galat %q, loc=%s", k.form, k.mau, loc)
		}
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM streams`).Scan(&n)
	if n != 0 {
		t.Fatalf("stream invalid tersimpan: %d", n)
	}

	id := buatStreamHTTP(t, e, c, csrf, "Live Ambient", vid, 0, dest)
	_, body := do(t, c, "GET", e.srv.URL+"/live", nil)
	for _, mau := range []string{"Live Ambient", "Berhenti", "Start", "Stop", "Restart",
		"berlaku saat start atau restart berikutnya", "key ••••5678"} {
		if !strings.Contains(body, mau) {
			t.Errorf("halaman Live tidak memuat %q", mau)
		}
	}
	if strings.Contains(body, "key-12345678") {
		t.Fatal("stream key tampil utuh di halaman Live")
	}
	// Ubah nama + loop mati.
	loc, body := postLive(t, e, c, fmt.Sprintf("/live/stream/%d/ubah", id), url.Values{
		"csrf_token": {csrf}, "nama": {"Live Malam"},
		"aset_id": {fmt.Sprint(vid)}, "tujuan_id": {fmt.Sprint(dest)},
	})
	if strings.Contains(loc, "galat=") || !strings.Contains(body, "Live Malam") {
		t.Errorf("ubah stream gagal: %s", loc)
	}
	// Hapus stream berhenti boleh.
	loc, body = postLive(t, e, c, fmt.Sprintf("/live/stream/%d/hapus", id),
		url.Values{"csrf_token": {csrf}})
	if strings.Contains(loc, "galat=") || !strings.Contains(body, "dihapus") {
		t.Errorf("hapus stream gagal: %s", loc)
	}
	e.db.QueryRow(`SELECT COUNT(*) FROM streams`).Scan(&n)
	if n != 0 {
		t.Errorf("stream belum terhapus: %d", n)
	}
}

// ---------- start/stop asli RTMP lokal + bentrok + edit saat live ----------

func TestStartStopBentrokEditSaatLive(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	vid := makeWebVideo(t, e, "ambient.mp4", 6)
	rtmp := newRTMPTes(t)
	key := "rahasia-key-live-4321"
	dest := buatTujuan(t, e, "Lokal", rtmp.url(), key)
	csrf := liveCSRF(t, e, c)
	id := buatStreamHTTP(t, e, c, csrf, "Live Utama", vid, 0, dest)
	id2 := buatStreamHTTP(t, e, c, csrf, "Live Kedua", vid, 0, dest)

	rtmp.start()
	// Sumber READY: start langsung tanpa konfirmasi.
	loc, _ := postLive(t, e, c, fmt.Sprintf("/live/stream/%d/start", id),
		url.Values{"csrf_token": {csrf}})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("start ready ditolak: %s", loc)
	}
	snap := waitSnapshot(t, e, id, engine.StatusLive, 15*time.Second)
	if snap.PID <= 0 {
		t.Fatal("live tanpa PID ffmpeg")
	}
	// Start dobel ditolak jelas.
	loc, body := postLive(t, e, c, fmt.Sprintf("/live/stream/%d/start", id),
		url.Values{"csrf_token": {csrf}})
	if !strings.Contains(loc, "galat=") || !strings.Contains(body, "sudah berjalan") {
		t.Errorf("start dobel: loc=%s", loc)
	}
	// Bentrok tujuan: stream kedua tujuan sama ditolak menyebut pemakai.
	loc, body = postLive(t, e, c, fmt.Sprintf("/live/stream/%d/start", id2),
		url.Values{"csrf_token": {csrf}})
	if !strings.Contains(loc, "galat=") || !strings.Contains(body, "Live Utama") ||
		strings.Contains(body, key) {
		t.Errorf("bentrok tujuan: loc=%s body memuat key=%v", loc, strings.Contains(body, key))
	}
	// Hapus stream aktif ditolak.
	loc, body = postLive(t, e, c, fmt.Sprintf("/live/stream/%d/hapus", id),
		url.Values{"csrf_token": {csrf}})
	if !strings.Contains(loc, "galat=") || !strings.Contains(body, "Stop dulu") {
		t.Errorf("hapus aktif: loc=%s", loc)
	}
	// Edit nama saat live: berlaku berikutnya, yang live tidak berubah.
	pidLama := snap.PID
	loc, body = postLive(t, e, c, fmt.Sprintf("/live/stream/%d/ubah", id), url.Values{
		"csrf_token": {csrf}, "nama": {"Live Berganti Nama"},
		"aset_id": {fmt.Sprint(vid)}, "tujuan_id": {fmt.Sprint(dest)}, "loop": {"1"},
	})
	if strings.Contains(loc, "galat=") || !strings.Contains(body, "tidak berubah") {
		t.Errorf("edit saat live: loc=%s", loc)
	}
	snap, _ = e.panel.engine.Snapshot(id)
	if snap.Status != engine.StatusLive || snap.PID != pidLama || snap.Name != "Live Utama" {
		t.Errorf("edit mengganggu live: status=%s pid=%d nama=%q", snap.Status, snap.PID, snap.Name)
	}
	// Restart menerapkan nama baru (listener baru sesudah yang lama keluar).
	loc, _ = postLive(t, e, c, fmt.Sprintf("/live/stream/%d/restart", id),
		url.Values{"csrf_token": {csrf}})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("restart ditolak: %s", loc)
	}
	rtmp.waitExitStart(10 * time.Second)
	snap = waitSnapshot(t, e, id, engine.StatusLive, 20*time.Second)
	if snap.Name != "Live Berganti Nama" {
		t.Errorf("restart tidak menerapkan edit: nama snapshot %q", snap.Name)
	}
	// Stop bersih + riwayat tercatat tanpa key.
	loc, _ = postLive(t, e, c, fmt.Sprintf("/live/stream/%d/stop", id),
		url.Values{"csrf_token": {csrf}})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("stop ditolak: %s", loc)
	}
	waitSnapshot(t, e, id, engine.StatusStopped, 10*time.Second)

	_, body = do(t, c, "GET", e.srv.URL+"/riwayat", nil)
	for _, mau := range []string{"Live Utama", "Live Berganti Nama", "Dihentikan",
		"Manual", "Asia/Jakarta", "WIB"} {
		if !strings.Contains(body, mau) {
			t.Errorf("riwayat tidak memuat %q", mau)
		}
	}
	if strings.Contains(body, key) {
		t.Fatal("stream key bocor di riwayat")
	}
	var runs int
	e.db.QueryRow(`SELECT COUNT(*) FROM runs WHERE result = 'dihentikan'`).Scan(&runs)
	if runs != 2 { // restart menutup run lama + stop menutup run baru
		t.Errorf("runs dihentikan = %d, mau 2", runs)
	}
}

// ---------- peringatan keras + konfirmasi ----------

func TestStartPeringatanButuhKonfirmasi(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	vid := makeWebVideo(t, e, "buruk.mp4", 6)
	if _, err := e.db.Exec(`UPDATE assets SET readiness = 'not_ready',
		readiness_reason = 'Keyframe terlalu jarang (GOP 8 detik).' WHERE id = ?`, vid); err != nil {
		t.Fatal(err)
	}
	rtmp := newRTMPTes(t)
	dest := buatTujuan(t, e, "Lokal", rtmp.url(), "key-belum-ready-1111")
	csrf := liveCSRF(t, e, c)
	id := buatStreamHTTP(t, e, c, csrf, "Live Berisiko", vid, 0, dest)

	// Halaman menampilkan peringatan + checkbox konfirmasi.
	_, body := do(t, c, "GET", e.srv.URL+"/live", nil)
	for _, mau := range []string{"Peringatan sebelum live", "BELUM READY",
		"Keyframe terlalu jarang", "Saya paham risikonya, tetap live"} {
		if !strings.Contains(body, mau) {
			t.Errorf("halaman Live tidak memuat %q", mau)
		}
	}
	// Start tanpa konfirmasi ditolak server-side, tidak ada run.
	loc, body := postLive(t, e, c, fmt.Sprintf("/live/stream/%d/start", id),
		url.Values{"csrf_token": {csrf}})
	if !strings.Contains(loc, "galat=") || !strings.Contains(body, "belum dijalankan") ||
		!strings.Contains(body, "Keyframe terlalu jarang") {
		t.Errorf("start tanpa konfirmasi: loc=%s", loc)
	}
	if snap, _ := e.panel.engine.Snapshot(id); snap.Status.Active() {
		t.Fatalf("stream jalan padahal tanpa konfirmasi: %s", snap.Status)
	}
	var runs int
	e.db.QueryRow(`SELECT COUNT(*) FROM runs`).Scan(&runs)
	if runs != 0 {
		t.Errorf("runs = %d padahal start ditolak", runs)
	}
	// Dengan konfirmasi + hash peringatan yang ditampilkan, jalan.
	rtmp.start()
	_, body = do(t, c, "GET", e.srv.URL+"/live", nil)
	loc, _ = postLive(t, e, c, fmt.Sprintf("/live/stream/%d/start", id),
		url.Values{"csrf_token": {csrf}, "konfirmasi": {"1"},
			"peringatan_hash": {hashPeringatanDariHalaman(t, body)}})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("start berkonfirmasi ditolak: %s", loc)
	}
	snap := waitSnapshot(t, e, id, engine.StatusLive, 15*time.Second)
	// Restart tanpa konfirmasi juga ditolak, live lama tidak terganggu.
	loc, _ = postLive(t, e, c, fmt.Sprintf("/live/stream/%d/restart", id),
		url.Values{"csrf_token": {csrf}})
	if !strings.Contains(loc, "galat=") {
		t.Errorf("restart tanpa konfirmasi diterima: %s", loc)
	}
	if snap2, _ := e.panel.engine.Snapshot(id); snap2.PID != snap.PID ||
		snap2.Status != engine.StatusLive {
		t.Errorf("restart ditolak tapi live berubah: %+v", snap2)
	}
	postLive(t, e, c, fmt.Sprintf("/live/stream/%d/stop", id),
		url.Values{"csrf_token": {csrf}})
	waitSnapshot(t, e, id, engine.StatusStopped, 10*time.Second)

	// Playlist tidak kompatibel: start tanpa konfirmasi ditolak
	// menyebut alasannya (file tidak perlu ada, gerbang di depan).
	vidA := insertWebAsset(t, e, "video", "a30.mp4", 30, "ready", "")
	vidB := insertWebAsset(t, e, "video", "b25.mp4", 25, "ready", "")
	pl, err := e.panel.playlists.Create("Campur", "urut", true)
	if err != nil {
		t.Fatal(err)
	}
	e.panel.playlists.AddItem(pl.ID, vidA)
	e.panel.playlists.AddItem(pl.ID, vidB)
	idPL := buatStreamHTTP(t, e, c, csrf, "Live Playlist Campur", 0, pl.ID, dest)
	loc, body = postLive(t, e, c, fmt.Sprintf("/live/stream/%d/start", idPL),
		url.Values{"csrf_token": {csrf}})
	if !strings.Contains(loc, "galat=") || !strings.Contains(body, "FPS antar item beda") {
		t.Errorf("start playlist tidak kompatibel tanpa konfirmasi: loc=%s", loc)
	}
}

// ---------- SSE ----------

type sseClient struct {
	cancel context.CancelFunc
	lines  chan string
	done   chan struct{}
}

func bukaSSE(t *testing.T, e *testEnv, c *http.Client, base string) *sseClient {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/live/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("SSE = %d, mau 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("SSE Content-Type = %q", ct)
	}
	sc := &sseClient{cancel: cancel, lines: make(chan string, 256), done: make(chan struct{})}
	go func() {
		defer close(sc.done)
		defer resp.Body.Close()
		r := bufio.NewReader(resp.Body)
		for {
			line, err := r.ReadString('\n')
			if line != "" {
				sc.lines <- strings.TrimRight(line, "\r\n")
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(cancel)
	return sc
}

// tungguBaris membaca baris SSE sampai predikat cocok / timeout.
// Mengembalikan semua baris yang terbaca.
func (sc *sseClient) tungguBaris(t *testing.T, desc string, timeout time.Duration, cocok func(string) bool) []string {
	t.Helper()
	deadline := time.After(timeout)
	var got []string
	for {
		select {
		case line := <-sc.lines:
			got = append(got, line)
			if cocok(line) {
				return got
			}
		case <-sc.done:
			t.Fatalf("SSE tertutup sebelum %s; terbaca: %q", desc, got)
		case <-deadline:
			t.Fatalf("timeout menunggu SSE %s; terbaca: %q", desc, got)
		}
	}
}

func TestSSEStatusHeartbeatReconnect(t *testing.T) {
	e := newTestEnvMutate(t, func(s *Server) {
		s.sseTick = 10 * time.Second // tick lambat: event + heartbeat yang diuji
		s.sseHeartbeat = 100 * time.Millisecond
	})
	c := newClient(t)
	e.setupAdmin(t, c)
	vid := makeWebVideo(t, e, "sse.mp4", 6)
	rtmp := newRTMPTes(t)
	key := "key-sse-rahasia-7777"
	dest := buatTujuan(t, e, "Lokal", rtmp.url(), key)
	csrf := liveCSRF(t, e, c)
	id := buatStreamHTTP(t, e, c, csrf, "Live SSE", vid, 0, dest)

	sc := bukaSSE(t, e, c, e.srv.URL)
	// Event awal: status stopped stream ini, tanpa key.
	lines := sc.tungguBaris(t, "event awal", 5*time.Second, func(l string) bool {
		return strings.HasPrefix(l, "data:") && strings.Contains(l, `"status":"stopped"`)
	})
	for _, l := range lines {
		if strings.Contains(l, key) {
			t.Fatal("stream key bocor di SSE")
		}
	}
	// Heartbeat komentar datang berkala.
	sc.tungguBaris(t, "heartbeat", 5*time.Second, func(l string) bool {
		return l == ": ping"
	})
	// Start -> event transisi live diterima tanpa reload.
	rtmp.start()
	postLive(t, e, c, fmt.Sprintf("/live/stream/%d/start", id),
		url.Values{"csrf_token": {csrf}})
	lines = sc.tungguBaris(t, "event live", 15*time.Second, func(l string) bool {
		return strings.HasPrefix(l, "data:") && strings.Contains(l, `"status":"live"`)
	})
	for _, l := range lines {
		if strings.Contains(l, key) {
			t.Fatal("stream key bocor di SSE live")
		}
	}
	// Putus lalu sambung lagi: event awal langsung status live.
	sc.cancel()
	select {
	case <-sc.done:
	case <-time.After(5 * time.Second):
		t.Fatal("koneksi SSE lama tidak tertutup sesudah cancel")
	}
	sc2 := bukaSSE(t, e, c, e.srv.URL)
	sc2.tungguBaris(t, "event awal reconnect", 5*time.Second, func(l string) bool {
		return strings.HasPrefix(l, "data:") && strings.Contains(l, `"status":"live"`)
	})
	postLive(t, e, c, fmt.Sprintf("/live/stream/%d/stop", id),
		url.Values{"csrf_token": {csrf}})
	waitSnapshot(t, e, id, engine.StatusStopped, 10*time.Second)
}

// ---------- shutdown dengan SSE terbuka + stream live ----------

func TestShutdownSSEDanStreamLiveBersih(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	vid := makeWebVideo(t, e, "shutdown.mp4", 6)
	rtmp := newRTMPTes(t)
	dest := buatTujuan(t, e, "Lokal", rtmp.url(), "key-shutdown-2222")
	csrf := liveCSRF(t, e, c)
	id := buatStreamHTTP(t, e, c, csrf, "Live Shutdown", vid, 0, dest)
	rtmp.start()
	postLive(t, e, c, fmt.Sprintf("/live/stream/%d/start", id),
		url.Values{"csrf_token": {csrf}})
	waitSnapshot(t, e, id, engine.StatusLive, 15*time.Second)

	// Server HTTP kedua di atas handler yang sama, meniru main:
	// panel.Close() dulu (SSE + engine), baru srv.Shutdown.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: e.panel.Handler()}
	go srv.Serve(ln)
	base := "http://" + ln.Addr().String()
	sc := bukaSSE(t, e, c, base)
	sc.tungguBaris(t, "event awal shutdown", 5*time.Second, func(l string) bool {
		return strings.HasPrefix(l, "data:")
	})

	mulai := time.Now()
	e.panel.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("srv.Shutdown sesudah panel.Close: %v", err)
	}
	if dur := time.Since(mulai); dur > 5*time.Second {
		t.Fatalf("shutdown makan %s, mau jauh di bawah deadline 10 detik", dur)
	}
	// Koneksi SSE berakhir (EOF), stream berhenti, run tertutup.
	select {
	case <-sc.done:
	case <-time.After(5 * time.Second):
		t.Fatal("SSE tidak tertutup oleh panel.Close")
	}
	snap, err := e.panel.engine.Snapshot(id)
	if err != nil || snap.Status != engine.StatusStopped {
		t.Errorf("snapshot sesudah shutdown: %s err=%v", snap.Status, err)
	}
	var result, reason string
	if err := e.db.QueryRow(`SELECT result, error_message FROM runs
		ORDER BY id DESC LIMIT 1`).Scan(&result, &reason); err != nil {
		t.Fatal(err)
	}
	if result != "dihentikan" || !strings.Contains(reason, "Server berhenti") {
		t.Errorf("run shutdown = %q %q", result, reason)
	}
}

// ---------- riwayat ----------

func TestRiwayatWebLengkap(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	vid := insertWebAsset(t, e, "video", "a.mp4", 30, "ready", "")
	dest := buatTujuan(t, e, "YT", "rtmp://127.0.0.1/live", "key-riwayat-9999")
	csrf := liveCSRF(t, e, c)
	id := buatStreamHTTP(t, e, c, csrf, "Ambient", vid, 0, dest)

	// 55 run: pagination 50/halaman. Yang terbaru berjalan.
	for i := 0; i < 54; i++ {
		hasil := []string{"selesai", "dihentikan", "gagal", "dilewati"}[i%4]
		owner := "manual"
		if i%3 == 0 {
			owner = "jadwal"
		}
		mulai := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Hour)
		if _, err := e.db.Exec(`INSERT INTO runs
			(stream_id, stream_name, owner, started_at, finished_at, result, error_message)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, fmt.Sprintf("Run-%02d", i), owner,
			mulai.Format(time.RFC3339), mulai.Add(90*time.Minute).Format(time.RFC3339),
			hasil, "alasan "+hasil); err != nil {
			t.Fatal(err)
		}
	}
	berjalan := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339)
	if _, err := e.db.Exec(`INSERT INTO runs
		(stream_id, stream_name, owner, started_at)
		VALUES (?, 'Ambient Berjalan', 'manual', ?)`, id, berjalan); err != nil {
		t.Fatal(err)
	}

	_, body := do(t, c, "GET", e.srv.URL+"/riwayat", nil)
	for _, mau := range []string{"Ambient Berjalan", "Berjalan", "berjalan 2:",
		"Selesai", "Dihentikan", "Gagal", "Dilewati", "Manual", "Jadwal",
		"Asia/Jakarta", "WIB", "Halaman 1 dari 2", "55 catatan", "1:30"} {
		if !strings.Contains(body, mau) {
			t.Errorf("riwayat halaman 1 tidak memuat %q", mau)
		}
	}
	if strings.Contains(body, "key-riwayat-9999") {
		t.Fatal("stream key bocor di riwayat")
	}
	// Urut terbaru: run berjalan sebelum Run-53.
	if strings.Index(body, "Ambient Berjalan") > strings.Index(body, "Run-53") {
		t.Error("riwayat tidak urut terbaru dulu")
	}
	_, body = do(t, c, "GET", e.srv.URL+"/riwayat?halaman=2", nil)
	if !strings.Contains(body, "Halaman 2 dari 2") || !strings.Contains(body, "Run-00") {
		t.Error("riwayat halaman 2 salah")
	}
	// Halaman kelewat jauh jatuh ke halaman terakhir, bukan kosong/error.
	resp, body := do(t, c, "GET", e.srv.URL+"/riwayat?halaman=99", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Halaman 2 dari 2") {
		t.Errorf("halaman=99: %d", resp.StatusCode)
	}

	// Hapus stream: riwayat tetap terbaca + tanda sudah dihapus.
	loc, _ := postLive(t, e, c, fmt.Sprintf("/live/stream/%d/hapus", id),
		url.Values{"csrf_token": {csrf}})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("hapus stream ber-riwayat ditolak: %s", loc)
	}
	_, body = do(t, c, "GET", e.srv.URL+"/riwayat", nil)
	if !strings.Contains(body, "Ambient Berjalan") || !strings.Contains(body, "(sudah dihapus)") {
		t.Error("riwayat stream terhapus tidak terbaca / tanpa tanda")
	}
}

// ---------- balapan start vs hapus ----------

func TestBalapanStartVsHapus(t *testing.T) {
	e := newTestEnv(t)
	c1 := newClient(t)
	e.setupAdmin(t, c1)
	c2 := newClient(t)
	if resp, _ := e.login(t, c2, "admin", "password-kuat"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login client kedua = %d", resp.StatusCode)
	}
	vid := makeWebVideo(t, e, "balap.mp4", 6)
	// Tujuan mati: start masuk starting/retrying, cukup untuk balapan.
	dest := buatTujuan(t, e, "Mati", "rtmp://127.0.0.1:1/live", "key-balap-3333")
	csrf1 := liveCSRF(t, e, c1)
	csrf2 := liveCSRF(t, e, c2)
	id := buatStreamHTTP(t, e, c1, csrf1, "Live Balap", vid, 0, dest)

	var wg sync.WaitGroup
	locs := make([]string, 2)
	for i, job := range []struct {
		c    *http.Client
		path string
		csrf string
	}{
		{c1, fmt.Sprintf("/live/stream/%d/start", id), csrf1},
		{c2, fmt.Sprintf("/live/stream/%d/hapus", id), csrf2},
	} {
		wg.Add(1)
		go func(i int, c *http.Client, path, csrf string) {
			defer wg.Done()
			resp, _ := do(t, c, "POST", e.srv.URL+path, url.Values{"csrf_token": {csrf}})
			locs[i] = resp.Header.Get("Location")
		}(i, job.c, job.path, job.csrf)
	}
	wg.Wait()

	startOK := !strings.Contains(locs[0], "galat=")
	hapusOK := !strings.Contains(locs[1], "galat=")
	if startOK == hapusOK {
		t.Fatalf("start dan hapus harus tepat satu menang: start=%s hapus=%s", locs[0], locs[1])
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM streams WHERE id = ?`, id).Scan(&n)
	if hapusOK && n != 0 {
		t.Error("hapus menang tapi stream masih ada")
	}
	if startOK {
		if n != 1 {
			t.Error("start menang tapi stream terhapus")
		}
		postLive(t, e, c1, fmt.Sprintf("/live/stream/%d/stop", id),
			url.Values{"csrf_token": {csrf1}})
		waitSnapshot(t, e, id, engine.StatusStopped, 15*time.Second)
	}
}

// SSE berumur panjang tidak boleh mati kena deadline tulis middleware:
// deadline dipersingkat 300ms, heartbeat sesudah 1 detik tetap datang.
func TestSSEMelewatiDeadlineMiddleware(t *testing.T) {
	e := newTestEnvMutate(t, func(s *Server) {
		s.requestDeadline = 300 * time.Millisecond
		s.sseTick = 10 * time.Second
		s.sseHeartbeat = 200 * time.Millisecond
	})
	c := newClient(t)
	e.setupAdmin(t, c)
	sc := bukaSSE(t, e, c, e.srv.URL)
	sc.tungguBaris(t, "event awal", 5*time.Second, func(l string) bool {
		return strings.HasPrefix(l, "data:")
	})
	// Tunggu melewati deadline middleware beberapa kali lipat.
	time.Sleep(1100 * time.Millisecond)
	sc.tungguBaris(t, "heartbeat sesudah deadline", 5*time.Second, func(l string) bool {
		return l == ": ping"
	})
}
