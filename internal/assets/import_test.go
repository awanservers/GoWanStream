package assets

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/awanservers/GoWanStream/internal/probe"
)

// probeMarker probe palsu berdasarkan awalan isi file, supaya tes
// import tidak bergantung ffmpeg tapi jenis terdeteksi dari isi.
func (ts *testStore) stubProbeMarker() {
	ts.store.probeFn = func(ctx context.Context, path string) (probe.MediaInfo, error) {
		b, err := os.ReadFile(path)
		if err != nil {
			return probe.MediaInfo{}, err
		}
		switch {
		case strings.HasPrefix(string(b), "VIDEO"):
			return probe.MediaInfo{
				Kind: "video", DurationSeconds: 60, VideoCodec: "h264",
				AudioCodec: "aac", Width: 1280, Height: 720, FPS: 25,
				Bitrate: 2_000_000, GOPSeconds: 2, HasGOP: true,
			}, nil
		case strings.HasPrefix(string(b), "AUDIO"):
			return probe.MediaInfo{
				Kind: "audio", DurationSeconds: 60, AudioCodec: "mp3",
			}, nil
		case strings.HasPrefix(string(b), "GAMBAR"):
			return probe.MediaInfo{
				Kind: "gambar", VideoCodec: "mjpeg", Width: 800, Height: 600,
			}, nil
		}
		return probe.MediaInfo{}, fmt.Errorf("%w: bukan media", probe.ErrNotMedia)
	}
	ts.store.thumbFn = func(ctx context.Context, src, dst string, at float64) error {
		return os.WriteFile(dst, []byte("jpeg-palsu"), 0o600)
	}
}

// serverImportPalsu server lokal yang meniru link langsung + Drive
// (file, halaman konfirmasi virus-scan, folder listing, privat).
func serverImportPalsu(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/video.mp4", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Disposition", `attachment; filename="langsung.mp4"`)
		_, _ = w.Write([]byte("VIDEO-isi-langsung"))
	})
	mux.HandleFunc("/halaman", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><body>Sign in to continue</body></html>"))
	})
	mux.HandleFunc("/redirect-privat", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://127.0.0.1:9/rahasia.mp4", http.StatusFound)
	})
	mux.HandleFunc("/redirect-ok", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/video.mp4", http.StatusFound)
	})
	mux.HandleFunc("/uc", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		switch id {
		case "fileSatu123456":
			if r.URL.Query().Get("confirm") != "t" {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write([]byte(`<html><body>
					<p>Google Drive can't scan this file for viruses.</p>
					<form id="download-form" action="/uc" method="get">
					<input type="hidden" name="id" value="fileSatu123456">
					<input type="hidden" name="export" value="download">
					<input type="hidden" name="confirm" value="t">
					<input type="hidden" name="uuid" value="abc-123">
					<input type="submit" value="Download anyway">
					</form></body></html>`))
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="drive-satu.mp4"`)
			_, _ = w.Write([]byte("VIDEO-drive-satu"))
		case "fileDua1234567":
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Header().Set("Content-Disposition", `attachment; filename="drive-dua.mp3"`)
			_, _ = w.Write([]byte("AUDIO-drive-dua"))
		case "fileTiga123456":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Content-Disposition", `attachment; filename="drive-tiga.jpg"`)
			_, _ = w.Write([]byte("GAMBAR-drive-tiga"))
		case "fileKuota12345":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("<html><body>Sorry, you can't view or download " +
				"this file at this time. Too many users have viewed or downloaded " +
				"this file recently.</body></html>"))
		case "filePrivat1234":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html><body>You need access. Request access.</body></html>"))
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("/embeddedfolderview", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		entry := func(id, href, name string) string {
			return fmt.Sprintf(
				`<div class="flip-entry" id="entry-%s"><a href="%s">`+
					`<div class="flip-entry-title">%s</div></a></div>`, id, href, name)
		}
		switch r.URL.Query().Get("id") {
		case "folderRoot1234":
			_, _ = w.Write([]byte("<html><body>" +
				entry("fileSatu123456", "https://drive.google.com/file/d/fileSatu123456/view", "Satu.mp4") +
				entry("folderSub12345", "https://drive.google.com/drive/folders/folderSub12345", "Sub") +
				entry("fileTiga123456", "https://drive.google.com/file/d/fileTiga123456/view", "Tiga.jpg") +
				"</body></html>"))
		case "folderSub12345":
			_, _ = w.Write([]byte("<html><body>" +
				entry("fileDua1234567", "https://drive.google.com/file/d/fileDua1234567/view", "Dua.mp3") +
				"</body></html>"))
		default:
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func (ts *testStore) izinkanServerTes(srv *httptest.Server) {
	u, _ := url.Parse(srv.URL)
	ts.store.importAllowHosts = map[string]bool{u.Host: true}
	ts.store.importDriveBase = srv.URL
}

func (ts *testStore) tungguImport(t *testing.T, jobID int64) ImportJob {
	t.Helper()
	ts.waitIdle(t)
	job, err := ts.store.GetImportJob(jobID)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func TestImportLinkLangsungDanDriveFile(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeMarker()
	srv := serverImportPalsu(t)
	ts.izinkanServerTes(srv)
	folder, err := ts.store.CreateFolder("video", "Ambient")
	if err != nil {
		t.Fatal(err)
	}

	// Link langsung masuk folder tujuan, jenis dari isi.
	job, err := ts.store.StartImport(srv.URL+"/video.mp4", &folder.ID)
	if err != nil {
		t.Fatalf("StartImport langsung: %v", err)
	}
	if job.Status != "antre" && job.Status != "jalan" && job.Status != "selesai" {
		t.Errorf("status awal job %q", job.Status)
	}
	job = ts.tungguImport(t, job.ID)
	if job.Status != "selesai" || job.DoneFiles != 1 {
		t.Fatalf("job langsung: %+v", job)
	}
	list, _ := ts.store.ListAssets("video", &folder.ID, true)
	if len(list) != 1 || list[0].Name != "langsung.mp4" ||
		list[0].ProbeStatus != "selesai" || list[0].Readiness != "ready" {
		t.Fatalf("aset hasil import langsung: %+v", list)
	}
	if _, err := os.Stat(filepath.Join(ts.data, filepath.FromSlash(list[0].Path))); err != nil {
		t.Errorf("file hasil import tidak ada di disk: %v", err)
	}

	// File Drive lewat halaman konfirmasi virus-scan.
	job, err = ts.store.StartImport(
		"https://drive.google.com/file/d/fileSatu123456/view?usp=sharing", nil)
	if err != nil {
		t.Fatalf("StartImport Drive: %v", err)
	}
	job = ts.tungguImport(t, job.ID)
	if job.Status != "selesai" || job.DoneFiles != 1 {
		t.Fatalf("job Drive: %+v", job)
	}
	list, _ = ts.store.ListAssets("video", nil, true)
	found := false
	for _, a := range list {
		if a.Name == "drive-satu.mp4" {
			found = true
		}
	}
	if !found {
		t.Errorf("drive-satu.mp4 tidak masuk tanpa folder: %+v", list)
	}
}

func TestImportFolderDriveRekursif(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeMarker()
	srv := serverImportPalsu(t)
	ts.izinkanServerTes(srv)
	folder, err := ts.store.CreateFolder("video", "Tujuan Video")
	if err != nil {
		t.Fatal(err)
	}
	job, err := ts.store.StartImport(
		"https://drive.google.com/drive/folders/folderRoot1234?usp=sharing", &folder.ID)
	if err != nil {
		t.Fatalf("StartImport folder Drive: %v", err)
	}
	job = ts.tungguImport(t, job.ID)
	if job.Status != "selesai" || job.TotalFiles != 3 || job.DoneFiles != 3 {
		t.Fatalf("job folder Drive: %+v", job)
	}
	// Video masuk folder tujuan; audio + gambar terdeteksi beda
	// jenis masuk tanpa folder di tab-nya masing-masing.
	videos, _ := ts.store.ListAssets("video", &folder.ID, true)
	if len(videos) != 1 || videos[0].Name != "drive-satu.mp4" {
		t.Errorf("video di folder tujuan: %+v", videos)
	}
	audios, _ := ts.store.ListAssets("audio", nil, true)
	if len(audios) != 1 || audios[0].Name != "drive-dua.mp3" {
		t.Errorf("audio hasil import folder: %+v", audios)
	}
	gambars, _ := ts.store.ListAssets("gambar", nil, true)
	if len(gambars) != 1 || gambars[0].Name != "drive-tiga.jpg" {
		t.Errorf("gambar hasil import folder: %+v", gambars)
	}
}

func TestImportSSRFditolak(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeMarker()
	srv := serverImportPalsu(t)
	ts.izinkanServerTes(srv)

	ditolak := []string{
		"https://127.0.0.1/rahasia.mp4",
		"https://10.0.0.5/video.mp4",
		"https://192.168.1.1/video.mp4",
		"https://169.254.169.254/latest/meta-data/",
		"https://[::1]/video.mp4",
		"https://localhost/video.mp4",
		"https://server.local/video.mp4",
		"http://example.com/video.mp4",
		"ftp://example.com/video.mp4",
		"https://user:pass@example.com/video.mp4",
	}
	for _, link := range ditolak {
		if _, err := ts.store.StartImport(link, nil); err == nil {
			t.Errorf("StartImport %s diterima, mau ditolak SSRF", link)
		}
	}
	// Hostname publik yang resolve ke IP privat (rebinding) ditolak.
	ts.store.importLookupIP = func(ctx context.Context, host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("93.184.216.34"), net.ParseIP("10.1.2.3")}, nil
	}
	if _, err := ts.store.StartImport("https://evil.example.com/video.mp4", nil); err == nil ||
		!strings.Contains(err.Error(), "privat") {
		t.Errorf("hostname resolve privat err=%v, mau ditolak privat", err)
	}
	ts.store.importLookupIP = nil

	// Redirect dari host yang diizinkan tes ke IP privat: ditolak
	// saat redirect dicek ulang, job gagal jujur.
	job, err := ts.store.StartImport(srv.URL+"/redirect-privat", nil)
	if err != nil {
		t.Fatalf("StartImport redirect-privat: %v", err)
	}
	job = ts.tungguImport(t, job.ID)
	if job.Status != "gagal" || !strings.Contains(job.Message, "privat") {
		t.Errorf("job redirect ke privat: %+v, mau gagal SSRF", job)
	}
	if n := ts.countRows(t, "assets"); n != 0 {
		t.Errorf("aset masuk dari SSRF: %d baris", n)
	}
}

func TestImportTidakPublikJujur(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeMarker()
	srv := serverImportPalsu(t)
	ts.izinkanServerTes(srv)

	job, err := ts.store.StartImport(
		"https://drive.google.com/file/d/filePrivat1234/view", nil)
	if err != nil {
		t.Fatal(err)
	}
	job = ts.tungguImport(t, job.ID)
	if job.Status != "gagal" || !strings.Contains(job.Message, "butuh login") {
		t.Errorf("job Drive privat: %+v, mau gagal butuh login", job)
	}

	job, err = ts.store.StartImport(srv.URL+"/halaman", nil)
	if err != nil {
		t.Fatal(err)
	}
	job = ts.tungguImport(t, job.ID)
	if job.Status != "gagal" || !strings.Contains(job.Message, "butuh login") {
		t.Errorf("job halaman login: %+v", job)
	}
	if n := ts.countRows(t, "assets"); n != 0 {
		t.Errorf("aset masuk dari halaman login: %d", n)
	}
	// Status persisten terbaca dari daftar job.
	jobs, err := ts.store.ListImportJobs(5)
	if err != nil || len(jobs) != 2 {
		t.Errorf("ListImportJobs: %v %+v", err, jobs)
	}
}
