package web

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func postKoleksi(t *testing.T, e *testEnv, c *http.Client, path string,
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

func postMultipart(t *testing.T, e *testEnv, c *http.Client, path,
	csrf, field, filename string, content []byte) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("csrf_token", csrf); err != nil {
		t.Fatal(err)
	}
	fw, err := mw.CreateFormFile(field, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatal(err)
	}
	mw.Close()
	req, err := http.NewRequest("POST", e.srv.URL+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST multipart %s = %d, mau 303", path, resp.StatusCode)
	}
	_, body := do(t, c, "GET", e.srv.URL+loc, nil)
	return loc, body
}

func koleksiID(t *testing.T, e *testEnv, name string) int64 {
	t.Helper()
	var id int64
	if err := e.db.QueryRow(`SELECT id FROM playlists WHERE name = ?`,
		name).Scan(&id); err != nil {
		t.Fatalf("koleksi %q: %v", name, err)
	}
	return id
}

// Alur web Koleksi 4 jenis + Live/Jadwal mode putar & grup.
func TestKoleksiWebEmpatJenisLiveJadwal(t *testing.T) {
	e := stopSchedulerEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	v1 := insertWebAsset(t, e, "video", "hujan.mp4", 30, "ready", "")
	a1 := insertWebAsset(t, e, "audio", "lagu.mp3", 0, "ready", "")
	g1 := insertWebAsset(t, e, "gambar", "thumb.jpg", 0, "ready", "")
	_, body := do(t, c, "GET", e.srv.URL+"/playlist", nil)
	csrf := csrfFrom(t, body)

	// Buat Video + Muxing lewat modal form.
	loc, _ := postKoleksi(t, e, c, "/playlist/buat", url.Values{
		"csrf_token": {csrf}, "jenis": {"video"}, "nama": {"Video Hujan"},
		"video_id": {fmt.Sprint(v1)},
	})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("buat video playlist gagal: %s", loc)
	}
	loc, body = postKoleksi(t, e, c, "/playlist/buat", url.Values{
		"csrf_token": {csrf}, "jenis": {"muxing"}, "nama": {"Muxing Hujan"},
		"video_id": {fmt.Sprint(v1)}, "audio_id": {fmt.Sprint(a1)},
	})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("buat muxing gagal: %s", loc)
	}
	if !strings.Contains(body, "1 Video • 1 Audio") {
		t.Error("kartu muxing tidak memuat N Video • M Audio")
	}
	// Sisi salah ditolak server.
	loc, _ = postKoleksi(t, e, c, "/playlist/buat", url.Values{
		"csrf_token": {csrf}, "jenis": {"muxing"}, "nama": {"Muxing Salah"},
		"video_id": {fmt.Sprint(a1)}, "audio_id": {fmt.Sprint(a1)},
	})
	if !strings.Contains(loc, "galat=") {
		t.Error("audio di sisi video muxing harus ditolak server")
	}
	// Toolbar: sort + list + search render.
	_, body = do(t, c, "GET",
		e.srv.URL+"/playlist?jenis=muxing&urut=za&tampilan=list&cari=Muxing", nil)
	for _, mau := range []string{"koleksi-list", "Nama Z-A", "Muxing Hujan"} {
		if !strings.Contains(body, mau) {
			t.Errorf("toolbar/list tidak memuat %q", mau)
		}
	}

	// Grup Judul + item manual + ekspor/template/impor.
	postKoleksi(t, e, c, "/playlist/buat", url.Values{
		"csrf_token": {csrf}, "jenis": {"judul"}, "nama": {"Judul Hujan"},
	})
	judulID := koleksiID(t, e, "Judul Hujan")
	loc, body = postKoleksi(t, e, c,
		fmt.Sprintf("/playlist/%d/judul", judulID), url.Values{
			"csrf_token": {csrf}, "judul": {"=Hujan Malam"},
			"deskripsi": {"Deskripsi"}, "tag": {"hujan, tidur"},
		})
	if strings.Contains(loc, "galat=") || !strings.Contains(body, "Hujan Malam") {
		t.Fatalf("tambah judul gagal: %s", loc)
	}
	resp, ekspor := do(t, c, "GET",
		e.srv.URL+fmt.Sprintf("/playlist/%d/judul/ekspor", judulID), nil)
	if resp.StatusCode != http.StatusOK ||
		!strings.Contains(ekspor, "'=Hujan Malam") {
		t.Errorf("ekspor CSV formula tidak dinetralkan: %d %q", resp.StatusCode, ekspor)
	}
	resp, tmpl := do(t, c, "GET",
		e.srv.URL+fmt.Sprintf("/playlist/%d/judul/template", judulID), nil)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(tmpl, "judul,") {
		t.Errorf("template CSV salah: %d %q", resp.StatusCode, tmpl)
	}
	loc, body = postMultipart(t, e, c,
		fmt.Sprintf("/playlist/%d/judul/impor", judulID), csrf,
		"file", "judul.txt", []byte("Judul Impor Satu\nJudul Impor Dua\n"))
	if strings.Contains(loc, "galat=") || !strings.Contains(body, "Judul Impor Dua") {
		t.Fatalf("impor TXT gagal: %s", loc)
	}
	// Search detail judul.
	_, body = do(t, c, "GET", e.srv.URL+fmt.Sprintf(
		"/playlist?jenis=judul&detail=%d&cari=Impor+Satu", judulID), nil)
	if !strings.Contains(body, "Judul Impor Satu") ||
		strings.Contains(body, "Judul Impor Dua") {
		t.Error("search detail judul tidak menyaring")
	}

	// Grup Thumbnail: tarik file, upload gambar asli, upload palsu ditolak.
	postKoleksi(t, e, c, "/playlist/buat", url.Values{
		"csrf_token": {csrf}, "jenis": {"thumbnail"}, "nama": {"Thumb Hujan"},
	})
	thumbID := koleksiID(t, e, "Thumb Hujan")
	loc, body = postKoleksi(t, e, c,
		fmt.Sprintf("/playlist/%d/thumbnail/file", thumbID), url.Values{
			"csrf_token": {csrf}, "aset_id": {fmt.Sprint(g1)},
		})
	if strings.Contains(loc, "galat=") || !strings.Contains(body, "thumb.jpg") {
		t.Fatalf("tarik file thumbnail gagal: %s", loc)
	}
	png, err := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8Xw8AAwMCAO+ip1sAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	loc, body = postMultipart(t, e, c,
		fmt.Sprintf("/playlist/%d/thumbnail/upload", thumbID), csrf,
		"file", "baru.png", png)
	if strings.Contains(loc, "galat=") || !strings.Contains(body, "baru.png") {
		t.Fatalf("upload thumbnail gagal: %s", loc)
	}
	loc, _ = postMultipart(t, e, c,
		fmt.Sprintf("/playlist/%d/thumbnail/upload", thumbID), csrf,
		"file", "palsu.png", []byte("ini bukan gambar"))
	if !strings.Contains(loc, "galat=") {
		t.Error("upload bukan gambar harus ditolak")
	}
	loc, _ = postMultipart(t, e, c,
		fmt.Sprintf("/playlist/%d/thumbnail/upload", thumbID), csrf,
		"file", "jahat.exe", png)
	if !strings.Contains(loc, "galat=") {
		t.Error("upload ekstensi bukan gambar harus ditolak")
	}

	// Live: dropdown berlabel (Video)/(Muxing), mode tersimpan.
	_, body = do(t, c, "GET", e.srv.URL+"/live", nil)
	for _, mau := range []string{"Video Hujan (Video)", "Muxing Hujan (Muxing)",
		"Loop/Urut", "Loop/Acak", "Tanpa Loop"} {
		if !strings.Contains(body, mau) {
			t.Errorf("halaman Live tidak memuat %q", mau)
		}
	}
	if strings.Contains(body, "Judul Hujan (") {
		t.Error("grup judul tidak boleh jadi sumber live")
	}
	dest := buatTujuan(t, e, "Lokal", "rtmp://127.0.0.1:1935/live", "key-web-123456")
	muxID := koleksiID(t, e, "Muxing Hujan")
	loc, body = postLive(t, e, c, "/live/stream", url.Values{
		"csrf_token": {csrf}, "nama": {"Stream Muxing"},
		"playlist_id": {fmt.Sprint(muxID)}, "tujuan_id": {fmt.Sprint(dest)},
		"mode_putar": {"tanpa-loop"},
	})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("buat stream muxing gagal: %s", loc)
	}
	if !strings.Contains(body, "(Muxing)") || !strings.Contains(body, "Tanpa Loop") {
		t.Error("kartu stream muxing/mode tidak tampil")
	}
	var streamID int64
	var playMode string
	if err := e.db.QueryRow(`SELECT id, play_mode FROM streams
		WHERE name = 'Stream Muxing'`).Scan(&streamID, &playMode); err != nil {
		t.Fatal(err)
	}
	if playMode != "tanpa-loop" {
		t.Errorf("play_mode stream = %q", playMode)
	}
	// Hapus muxing dipakai stream ditolak server.
	loc, _ = postKoleksi(t, e, c,
		fmt.Sprintf("/playlist/%d/hapus", muxID), url.Values{
			"csrf_token": {csrf}, "jenis": {"muxing"},
		})
	if !strings.Contains(loc, "galat=") {
		t.Error("hapus muxing dipakai stream harus ditolak")
	}

	// Jadwal: mode + grup judul/thumbnail tersimpan; grup terkunci.
	_, body = do(t, c, "GET", e.srv.URL+"/jadwal", nil)
	for _, mau := range []string{"Mode Pemutaran", "Ikut stream",
		"Judul dari Playlist", "Thumbnail dari Playlist",
		"Judul Hujan", "Thumb Hujan", "(Muxing)"} {
		if !strings.Contains(body, mau) {
			t.Errorf("halaman Jadwal tidak memuat %q", mau)
		}
	}
	loc, body = postJadwal(t, e, c, "/jadwal", url.Values{
		"csrf_token": {csrf}, "stream_id": {fmt.Sprint(streamID)},
		"jenis": {"harian"}, "jam": {"19:00"},
		"hari":         {"1", "2", "4", "8", "16", "32", "64"},
		"durasi_menit": {"60"}, "aktif": {"1"},
		"mode_putar":            {"loop-acak"},
		"judul_playlist_id":     {fmt.Sprint(judulID)},
		"thumbnail_playlist_id": {fmt.Sprint(thumbID)},
	})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("buat jadwal gagal: %s", loc)
	}
	if !strings.Contains(body, "Mode Loop/Acak") ||
		!strings.Contains(body, "DIGUNAKAN") && !strings.Contains(body, "Judul dari") {
		t.Error("label mode/grup jadwal tidak tampil")
	}
	var schedMode string
	var schedJudul, schedThumb int64
	if err := e.db.QueryRow(`SELECT play_mode, title_playlist_id,
		thumbnail_playlist_id FROM schedules WHERE stream_id = ?`,
		streamID).Scan(&schedMode, &schedJudul, &schedThumb); err != nil {
		t.Fatal(err)
	}
	if schedMode != "loop-acak" || schedJudul != judulID || schedThumb != thumbID {
		t.Errorf("jadwal tersimpan salah: %q %d %d", schedMode, schedJudul, schedThumb)
	}
	for _, id := range []int64{judulID, thumbID} {
		loc, _ = postKoleksi(t, e, c,
			fmt.Sprintf("/playlist/%d/hapus", id), url.Values{
				"csrf_token": {csrf},
			})
		if !strings.Contains(loc, "galat=") {
			t.Errorf("hapus grup %d dipakai jadwal harus ditolak", id)
		}
	}
	// Multipart tanpa CSRF ditolak 403 (body valid, token kosong).
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "x.txt")
	fw.Write([]byte("Judul"))
	mw.Close()
	req, _ := http.NewRequest("POST", e.srv.URL+fmt.Sprintf(
		"/playlist/%d/judul/impor", judulID), &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp2, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden {
		t.Errorf("impor tanpa CSRF = %d, mau 403", resp2.StatusCode)
	}
	// Badge DIGUNAKAN di tab judul/thumbnail.
	_, body = do(t, c, "GET", e.srv.URL+"/playlist?jenis=judul", nil)
	if !strings.Contains(body, "DIGUNAKAN") {
		t.Error("badge DIGUNAKAN grup judul tidak tampil")
	}
}
