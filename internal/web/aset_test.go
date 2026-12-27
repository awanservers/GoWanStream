package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func doJSON(t *testing.T, c *http.Client, method, path string, body []byte, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, b
}

func TestAsetHalamanDanUploadAuthCSRF(t *testing.T) {
	e := newTestEnv(t)
	anon := newClient(t)

	// Tanpa login: halaman redirect login, API 401 JSON.
	resp, _ := do(t, anon, "GET", e.srv.URL+"/aset", nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("GET /aset anon = %d, mau 303", resp.StatusCode)
	}
	resp, _ = doJSON(t, anon, "POST", e.srv.URL+"/api/aset/upload/init",
		[]byte(`{"jenis":"video","nama":"x.mp4","ukuran":10}`),
		map[string]string{"Content-Type": "application/json"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("init anon = %d, mau 401", resp.StatusCode)
	}
	resp, _ = do(t, anon, "GET", e.srv.URL+"/aset/1/thumbnail", nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("thumbnail anon = %d, mau 303 login", resp.StatusCode)
	}

	c := newClient(t)
	e.setupAdmin(t, c)
	resp, body := do(t, c, "GET", e.srv.URL+"/aset", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /aset = %d", resp.StatusCode)
	}
	for _, mau := range []string{"Video", "Audio", "Images", "Seret file", "UPLOAD", "GDRIVE", "Folder Baru"} {
		if !strings.Contains(body, mau) {
			t.Errorf("halaman aset tidak memuat %q", mau)
		}
	}
	csrf := csrfFrom(t, body)

	// POST API tanpa CSRF ditolak 403.
	resp, _ = doJSON(t, c, "POST", e.srv.URL+"/api/aset/upload/init",
		[]byte(`{"jenis":"video","nama":"x.mp4","ukuran":10}`),
		map[string]string{"Content-Type": "application/json"})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("init tanpa CSRF = %d, mau 403", resp.StatusCode)
	}
	// Form folder tanpa CSRF ditolak.
	resp, _ = do(t, c, "POST", e.srv.URL+"/aset/folder", url.Values{
		"jenis": {"video"}, "nama": {"Ambient"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("folder tanpa CSRF = %d, mau 403", resp.StatusCode)
	}
	// Buat folder dengan CSRF.
	resp, _ = do(t, c, "POST", e.srv.URL+"/aset/folder", url.Values{
		"csrf_token": {csrf}, "jenis": {"video"}, "nama": {"Ambient"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("buat folder = %d, mau 303", resp.StatusCode)
	}
	_, body = do(t, c, "GET", e.srv.URL+"/aset?jenis=video", nil)
	if !strings.Contains(body, "Ambient") {
		t.Errorf("folder Ambient tidak tampil")
	}
}

func TestAsetUploadFilePalsuBerakhirPemberitahuan(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	_, body := do(t, c, "GET", e.srv.URL+"/aset", nil)
	csrf := csrfFrom(t, body)
	hdr := map[string]string{"Content-Type": "application/json", "X-CSRF-Token": csrf}

	isi := []byte("ini sampah, bukan video")
	resp, b := doJSON(t, c, "POST", e.srv.URL+"/api/aset/upload/init",
		[]byte(fmt.Sprintf(`{"jenis":"video","nama":"palsu.mp4","ukuran":%d}`, len(isi))), hdr)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("init = %d: %s", resp.StatusCode, b)
	}
	var init struct {
		ID     string `json:"id"`
		Offset int64  `json:"offset"`
	}
	if err := json.Unmarshal(b, &init); err != nil || init.ID == "" {
		t.Fatalf("respons init: %s err=%v", b, err)
	}

	// Chunk offset salah: 409 + offset benar dari server.
	resp, b = doJSON(t, c, "POST", e.srv.URL+"/api/aset/upload/"+init.ID+"/chunk",
		isi, map[string]string{"X-CSRF-Token": csrf, "X-Upload-Offset": "5"})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(b), `"offset":0`) {
		t.Errorf("chunk offset salah = %d: %s", resp.StatusCode, b)
	}
	// Chunk benar lalu complete.
	resp, b = doJSON(t, c, "POST", e.srv.URL+"/api/aset/upload/"+init.ID+"/chunk",
		isi, map[string]string{"X-CSRF-Token": csrf, "X-Upload-Offset": "0"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chunk = %d: %s", resp.StatusCode, b)
	}
	resp, b = doJSON(t, c, "POST", e.srv.URL+"/api/aset/upload/"+init.ID+"/complete", nil, hdr)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("complete = %d: %s", resp.StatusCode, b)
	}
	var selesai struct {
		AssetID int64 `json:"aset_id"`
	}
	if err := json.Unmarshal(b, &selesai); err != nil || selesai.AssetID == 0 {
		t.Fatalf("respons complete: %s", b)
	}

	// Probe asinkron gagal: aset hilang (404 status), pemberitahuan
	// tampil di halaman aset.
	deadline := time.Now().Add(15 * time.Second)
	for {
		resp, _ = doJSON(t, c, "GET", fmt.Sprintf("%s/api/aset/%d", e.srv.URL, selesai.AssetID), nil, nil)
		if resp.StatusCode == http.StatusNotFound {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("aset palsu tidak dibersihkan probe, status terakhir %d", resp.StatusCode)
		}
		time.Sleep(100 * time.Millisecond)
	}
	_, body = do(t, c, "GET", e.srv.URL+"/aset?jenis=video", nil)
	if !strings.Contains(body, "palsu.mp4") || !strings.Contains(body, "ditolak") {
		t.Errorf("pemberitahuan probe gagal tidak tampil di halaman aset")
	}
	// Thumbnail aset yang tidak ada: 404, bukan file lain.
	resp, _ = do(t, c, "GET", fmt.Sprintf("%s/aset/%d/thumbnail", e.srv.URL, selesai.AssetID), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("thumbnail aset hilang = %d, mau 404", resp.StatusCode)
	}
}

// Mayor reviewer Task 4: chunk yang body-nya lambat (uplink pelan)
// tidak boleh kehilangan responsnya hanya karena deadline tulis
// dipasang sebelum body dibaca. Deadline tulis dipersingkat di tes
// supaya kegagalannya terbukti tanpa menunggu 30 detik.
func TestChunkLambatResponsTetapSampai(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	_, body := do(t, c, "GET", e.srv.URL+"/aset", nil)
	csrf := csrfFrom(t, body)
	hdr := map[string]string{"Content-Type": "application/json", "X-CSRF-Token": csrf}
	isi := bytes.Repeat([]byte("y"), 200)
	resp, b := doJSON(t, c, "POST", e.srv.URL+"/api/aset/upload/init",
		[]byte(fmt.Sprintf(`{"jenis":"video","nama":"lambat.mp4","ukuran":%d}`, len(isi))), hdr)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("init = %d: %s", resp.StatusCode, b)
	}
	var init struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(b, &init); err != nil {
		t.Fatal(err)
	}

	oldRead, oldWrite := chunkReadTimeout, chunkWriteTimeout
	chunkReadTimeout, chunkWriteTimeout = 5*time.Second, 300*time.Millisecond
	defer func() { chunkReadTimeout, chunkWriteTimeout = oldRead, oldWrite }()

	// Body dikirim dua tahap dengan jeda melewati deadline tulis lama.
	pr, pw := io.Pipe()
	req, err := http.NewRequest("POST", e.srv.URL+"/api/aset/upload/"+init.ID+"/chunk", pr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("X-Upload-Offset", "0")
	req.ContentLength = int64(len(isi))
	go func() {
		_, _ = pw.Write(isi[:100])
		time.Sleep(900 * time.Millisecond)
		_, _ = pw.Write(isi[100:])
		_ = pw.Close()
	}()
	resp, err = c.Do(req)
	if err != nil {
		t.Fatalf("chunk lambat: respons mati di tengah jalan: %v", err)
	}
	b, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("chunk lambat: baca respons: %v", err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), `"offset":200`) {
		t.Errorf("chunk lambat = %d: %s, mau 200 offset 200", resp.StatusCode, b)
	}

	// Slow-drip tetap terbatas per chunk: body yang tidak selesai
	// dalam deadline baca ditolak dan offset tidak maju.
	chunkReadTimeout = 300 * time.Millisecond
	resp, b = doJSON(t, c, "POST", e.srv.URL+"/api/aset/upload/init",
		[]byte(`{"jenis":"video","nama":"drip.mp4","ukuran":200}`), hdr)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("init drip = %d: %s", resp.StatusCode, b)
	}
	if err := json.Unmarshal(b, &init); err != nil {
		t.Fatal(err)
	}
	pr, pw = io.Pipe()
	req, err = http.NewRequest("POST", e.srv.URL+"/api/aset/upload/"+init.ID+"/chunk", pr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("X-Upload-Offset", "0")
	req.ContentLength = 200
	go func() {
		_, _ = pw.Write(isi[:10])
		time.Sleep(900 * time.Millisecond)
		_, _ = pw.Write(isi[10:])
		_ = pw.Close()
	}()
	resp, err = c.Do(req)
	if err == nil {
		b, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Errorf("slow-drip diterima: %d %s", resp.StatusCode, b)
		}
	}
	resp, b = doJSON(t, c, "GET", e.srv.URL+"/api/aset/upload/"+init.ID, nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), `"offset":0`) {
		t.Errorf("offset slow-drip maju: %d %s", resp.StatusCode, b)
	}
}

// Minor reviewer: filter folder beda jenis/tidak ada menampilkan
// semua aset jenis itu, bukan daftar kosong. Pemberitahuan ditolak
// ada tanggalnya dan bisa ditutup.
func TestFilterFolderAsingDanPemberitahuanBisaDitutup(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	if _, err := e.db.Exec(`INSERT INTO folders (kind, name) VALUES ('audio', 'Folder Audio')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(
		`INSERT INTO assets (kind, name, path, size_bytes, probe_status, readiness)
		 VALUES ('video', 'video-saya.mp4', 'assets/video/abc.mp4', 10, 'selesai', 'ready')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(
		`INSERT INTO asset_notices (name, message, created_at)
		 VALUES ('palsu.mp4', 'Isi file bukan media yang valid, file ditolak.', '2026-12-20T14:00:00Z')`); err != nil {
		t.Fatal(err)
	}

	for _, folder := range []string{"1", "99999"} { // beda jenis, tidak ada
		_, body := do(t, c, "GET", e.srv.URL+"/aset?jenis=video&folder="+folder, nil)
		if !strings.Contains(body, "video-saya.mp4") {
			t.Errorf("folder=%s: aset video tidak tampil padahal ada", folder)
		}
	}

	_, body := do(t, c, "GET", e.srv.URL+"/aset?jenis=video", nil)
	// 14:00 UTC = 21:00 Asia/Jakarta (zona settings tes).
	if !strings.Contains(body, "20 Des 2026") || !strings.Contains(body, "21.00") {
		t.Errorf("pemberitahuan tanpa tanggal/jam zona aplikasi")
	}
	if !strings.Contains(body, "/aset/pemberitahuan/1/tutup") {
		t.Errorf("pemberitahuan tanpa tombol tutup")
	}
	csrf := csrfFrom(t, body)
	resp, _ := do(t, c, "POST", e.srv.URL+"/aset/pemberitahuan/1/tutup", url.Values{
		"csrf_token": {csrf}, "jenis": {"video"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("tutup pemberitahuan = %d, mau 303", resp.StatusCode)
	}
	_, body = do(t, c, "GET", e.srv.URL+"/aset?jenis=video", nil)
	if strings.Contains(body, "palsu.mp4") {
		t.Errorf("pemberitahuan masih tampil sesudah ditutup")
	}
}

// Mayor reviewer Task 4: aset yang gagal probe transien (status
// memproses + alasan) punya jalan keluar tombol Periksa ulang.
func TestProbeUlangDariHalamanAset(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg tidak ada")
	}
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)

	// File video asli di folder data, barisnya memproses + alasan
	// kegagalan transien (seolah ffprobe sempat tidak ada).
	dataDir := e.dataDir
	rel := "assets/video/probeulang.mp4"
	abs := filepath.Join(dataDir, filepath.FromSlash(rel))
	cmd := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=duration=3:size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=3",
		"-c:v", "libx264", "-g", "50", "-keyint_min", "50", "-sc_threshold", "0",
		"-c:a", "aac", "-shortest", abs)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	st, err := os.Stat(abs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(
		`INSERT INTO assets (kind, name, path, size_bytes, probe_status, readiness, readiness_reason)
		 VALUES ('video', 'probe-ulang.mp4', ?, ?, 'memproses', 'not_ready',
		         'Gagal diperiksa: ffprobe tidak ditemukan. Tekan Periksa ulang.')`,
		rel, st.Size()); err != nil {
		t.Fatal(err)
	}

	_, body := do(t, c, "GET", e.srv.URL+"/aset?jenis=video", nil)
	if !strings.Contains(body, "Periksa ulang") || !strings.Contains(body, "ffprobe tidak ditemukan") {
		t.Errorf("halaman aset tidak menampilkan alasan + tombol Periksa ulang")
	}
	csrf := csrfFrom(t, body)
	resp, _ := do(t, c, "POST", e.srv.URL+"/aset/1/probe-ulang", url.Values{
		"csrf_token": {csrf}, "jenis": {"video"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("probe-ulang = %d, mau 303", resp.StatusCode)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		resp, b := doJSON(t, c, "GET", e.srv.URL+"/api/aset/1", nil, nil)
		if resp.StatusCode == http.StatusOK && strings.Contains(string(b), `"probe_status":"selesai"`) {
			if !strings.Contains(string(b), `"readiness":"ready"`) {
				t.Errorf("sesudah probe ulang: %s, mau ready", b)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("probe ulang tidak selesai, status terakhir %d %s", resp.StatusCode, b)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
