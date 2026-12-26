package web

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
)

// postMultipartRaw multipart dengan urutan part bebas (CSRF bisa
// sesudah file / salah / tidak ada) untuk tes M3.
func postMultipartRaw(t *testing.T, c *http.Client, path string,
	parts func(mw *multipart.Writer)) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	parts(mw)
	mw.Close()
	req, err := http.NewRequest("POST", path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func tempLeftovers(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// M3: multipart CSRF dicek sebelum file disentuh dan temp selalu
// dibersihkan — sukses, CSRF salah, CSRF sesudah file, tanpa CSRF.
func TestMultipartCSRFTempBersih(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("TMPDIR", tmpDir)
	e := stopSchedulerEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	_, body := do(t, c, "GET", e.srv.URL+"/playlist?jenis=judul", nil)
	csrf := csrfFrom(t, body)
	postKoleksi(t, e, c, "/playlist/buat", url.Values{
		"csrf_token": {csrf}, "jenis": {"judul"}, "nama": {"Judul Temp"},
	})
	judulID := koleksiID(t, e, "Judul Temp")
	path := e.srv.URL + fmt.Sprintf("/playlist/%d/judul/impor", judulID)
	big := bytes.Repeat([]byte("Judul Berulang, Dengan Koma\n"), 40000) // ~1,1 MB

	// Sukses (CSRF pertama, TXT berkoma utuh): 303, temp bersih.
	resp := postMultipartRaw(t, c, path, func(mw *multipart.Writer) {
		mw.WriteField("csrf_token", csrf)
		fw, _ := mw.CreateFormFile("file", "judul.txt")
		fw.Write([]byte("Satu, Dua, Tiga\n"))
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("impor sukses = %d, mau 303", resp.StatusCode)
	}
	if left := tempLeftovers(t, tmpDir); len(left) != 0 {
		t.Errorf("sisa temp sesudah impor sukses: %v", left)
	}
	// CSRF salah + file besar: 403, temp bersih, tidak ada judul masuk.
	resp = postMultipartRaw(t, c, path, func(mw *multipart.Writer) {
		mw.WriteField("csrf_token", "salah-total")
		fw, _ := mw.CreateFormFile("file", "judul.txt")
		fw.Write(big)
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("impor CSRF salah = %d, mau 403", resp.StatusCode)
	}
	if left := tempLeftovers(t, tmpDir); len(left) != 0 {
		t.Errorf("sisa temp sesudah CSRF salah: %v", left)
	}
	// File mendahului CSRF: ditolak 403 sebelum file disimpan.
	resp = postMultipartRaw(t, c, path, func(mw *multipart.Writer) {
		fw, _ := mw.CreateFormFile("file", "judul.txt")
		fw.Write(big)
		mw.WriteField("csrf_token", csrf)
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("impor file sebelum CSRF = %d, mau 403", resp.StatusCode)
	}
	if left := tempLeftovers(t, tmpDir); len(left) != 0 {
		t.Errorf("sisa temp sesudah file-sebelum-CSRF: %v", left)
	}
	// Upload thumbnail palsu (gagal validasi sesudah temp dibuat):
	// temp tetap dibersihkan defer handler.
	postKoleksi(t, e, c, "/playlist/buat", url.Values{
		"csrf_token": {csrf}, "jenis": {"thumbnail"}, "nama": {"Thumb Temp"},
	})
	thumbID := koleksiID(t, e, "Thumb Temp")
	resp = postMultipartRaw(t, c,
		e.srv.URL+fmt.Sprintf("/playlist/%d/thumbnail/upload", thumbID),
		func(mw *multipart.Writer) {
			mw.WriteField("csrf_token", csrf)
			fw, _ := mw.CreateFormFile("file", "palsu.png")
			fw.Write(bytes.Repeat([]byte("bukan gambar "), 100000))
		})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("upload palsu = %d, mau 303 galat", resp.StatusCode)
	}
	if left := tempLeftovers(t, tmpDir); len(left) != 0 {
		t.Errorf("sisa temp sesudah upload palsu: %v", left)
	}
	// Judul yang masuk hanya yang sukses pertama, utuh berkoma.
	_, body = do(t, c, "GET", e.srv.URL+fmt.Sprintf(
		"/playlist?jenis=judul&detail=%d", judulID), nil)
	if !strings.Contains(body, "Satu, Dua, Tiga") ||
		strings.Contains(body, "Judul Berulang") {
		t.Error("isi impor TXT berkoma tidak utuh / CSRF salah ikut masuk")
	}
}

// Form koleksi 1000 item tidak gagal diam-diam di batas 16 KiB;
// template hanya untuk grup judul; folder_id sampah ditolak;
// Ganti Nama grup DIGUNAKAN nonaktif di UI.
func TestKoleksiFormBesarTemplateFolderRenameUI(t *testing.T) {
	e := stopSchedulerEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	v1 := insertWebAsset(t, e, "video", "besar.mp4", 30, "ready", "")
	_, body := do(t, c, "GET", e.srv.URL+"/playlist", nil)
	csrf := csrfFrom(t, body)

	// 1000 video_id (dobel item yang sama): body jauh >16 KiB.
	ids := make([]string, 1000)
	for i := range ids {
		ids[i] = fmt.Sprint(v1)
	}
	loc, _ := postKoleksi(t, e, c, "/playlist/buat", url.Values{
		"csrf_token": {csrf}, "jenis": {"video"}, "nama": {"Seribu Item"},
		"video_id": ids,
	})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("buat koleksi 1000 item gagal: %s", loc)
	}
	bigID := koleksiID(t, e, "Seribu Item")
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM playlist_items
		WHERE playlist_id = ?`, bigID).Scan(&n); err != nil || n != 1000 {
		t.Errorf("item tersimpan %d err=%v, mau 1000", n, err)
	}
	// Template judul untuk koleksi video: 404.
	resp, _ := do(t, c, "GET", e.srv.URL+fmt.Sprintf(
		"/playlist/%d/judul/template", bigID), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("template untuk video playlist = %d, mau 404", resp.StatusCode)
	}
	// folder_id sampah/negatif: galat jelas, bukan tanpa-folder.
	postKoleksi(t, e, c, "/playlist/buat", url.Values{
		"csrf_token": {csrf}, "jenis": {"thumbnail"}, "nama": {"Thumb Folder"},
	})
	thumbID := koleksiID(t, e, "Thumb Folder")
	for _, folder := range []string{"sampah", "-3", "1.5"} {
		loc, _ := postKoleksi(t, e, c,
			fmt.Sprintf("/playlist/%d/thumbnail/folder", thumbID), url.Values{
				"csrf_token": {csrf}, "folder_id": {folder},
			})
		if !strings.Contains(loc, "galat=") {
			t.Errorf("folder_id %q harus ditolak jelas: %s", folder, loc)
		}
	}
	// Ganti Nama nonaktif saat grup DIGUNAKAN jadwal.
	postKoleksi(t, e, c, "/playlist/buat", url.Values{
		"csrf_token": {csrf}, "jenis": {"judul"}, "nama": {"Judul Dipakai"},
	})
	judulID := koleksiID(t, e, "Judul Dipakai")
	if _, err := e.db.Exec(`INSERT INTO destinations (id, name, rtmp_url)
		VALUES (1, 'YT', 'rtmp://127.0.0.1/live')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO streams
		(id, name, playlist_id, destination_id) VALUES (1, 'Stream', ?, 1)`,
		bigID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO schedules
		(stream_id, kind, start_time, duration_minutes, days, enabled,
		 title_playlist_id)
		VALUES (1, 'harian', '19:00', 60, 127, 1, ?)`, judulID); err != nil {
		t.Fatal(err)
	}
	_, body = do(t, c, "GET", e.srv.URL+"/playlist?jenis=judul", nil)
	if !strings.Contains(body, "DIGUNAKAN") ||
		!strings.Contains(body, "data-rename disabled") {
		t.Error("Ganti Nama grup DIGUNAKAN harus nonaktif di UI")
	}
	// Server juga menolak rename-nya.
	loc, _ = postKoleksi(t, e, c,
		fmt.Sprintf("/playlist/%d/ubah", judulID), url.Values{
			"csrf_token": {csrf}, "jenis": {"judul"}, "nama": {"Nama Lain"},
		})
	if !strings.Contains(loc, "galat=") {
		t.Error("rename grup DIGUNAKAN harus ditolak server")
	}
}
