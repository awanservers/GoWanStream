package web

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Fixer audit visual 2026-12-27: Tujuan Tersimpan + Channel
// Tertaut ber-pagination 12 (pager mempertahankan tab/sub-tab,
// item halaman 2 terjangkau), aksi tujuan kembali ke sub-tab
// Tujuan, sukses JSON kredensial ke tab Channel, badge DIJEDA
// kartu terjadwal satu + thumb kosong berpenanda.
func TestAuditVisualFixTujuanChannelPagination(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)

	for i := 1; i <= 30; i++ {
		if _, err := e.db.Exec(`INSERT INTO destinations
			(name, rtmp_url, platform) VALUES (?, 'rtmp://a.rtmp.youtube.com/live2', 'youtube')`,
			fmt.Sprintf("Tujuan Audit %02d", i)); err != nil {
			t.Fatal(err)
		}
		if _, err := e.db.Exec(`INSERT INTO youtube_channels
			(channel_id, title, status) VALUES (?, ?, 'terhubung')`,
			fmt.Sprintf("UCaudit%04d", i),
			fmt.Sprintf("Channel Audit %02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	get := func(path string) string {
		t.Helper()
		resp, body := do(t, c, "GET", e.srv.URL+path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d", path, resp.StatusCode)
		}
		return body
	}

	// Tujuan halaman 1: 12 baris daftar (select modal tetap utuh
	// 30 pilihan), tab Tujuan sejajar, pager membawa tab=tujuan.
	// URL lama ?sub=tujuan tetap membuka tab yang sama.
	body := get("/live?tab=aktif&sub=tujuan")
	for _, mau := range []string{
		`class="tab-live active" href="/live?tab=tujuan&amp;tampilan=grid" aria-label="Tujuan Tersimpan"><span>Tujuan<span class="tab-kata-panjang"> Tersimpan</span></span>`,
		`live-ringkas`, `Total sesi`,
		`title="Tujuan Audit 01"`, `title="Tujuan Audit 12"`,
		"Halaman 1 dari 3", "30 tujuan", "halaman_tujuan=2",
		// Select tujuan tersimpan modal tidak ikut terpotong.
		"Tujuan Audit 30 (YouTube",
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("tujuan halaman 1 tidak memuat %q", mau)
		}
	}
	if strings.Contains(body, `title="Tujuan Audit 13"`) {
		t.Error("tujuan halaman 1 memuat baris halaman 2")
	}
	// Satu lapis tab saja: sub-tab Sesi/Tujuan, kartu folder, dan
	// tile statistik dobel count tab sudah dihapus.
	for _, terlarang := range []string{
		`data-tab-url-param="sub"`, `live-folders`, `live-stats`,
		`aria-label="Bagian sesi aktif"`,
	} {
		if strings.Contains(body, terlarang) {
			t.Errorf("tab tujuan masih memuat lapis lama %q", terlarang)
		}
	}
	body = get("/live?tab=tujuan&halaman_tujuan=2")
	for _, mau := range []string{
		`title="Tujuan Audit 13"`, `title="Tujuan Audit 24"`,
		"Halaman 2 dari 3", "halaman_tujuan=3", "halaman_tujuan=1",
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("tujuan halaman 2 tidak memuat %q", mau)
		}
	}
	if strings.Contains(body, `title="Tujuan Audit 01"`) {
		t.Error("tujuan halaman 2 memuat baris halaman 1")
	}

	// Channel halaman 1-2, pager mempertahankan tab=channel.
	body = get("/youtube-api?tab=channel")
	for _, mau := range []string{
		"Channel Audit 01", "Channel Audit 12",
		"Halaman 1 dari 3", "30 channel", "halaman_channel=2",
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("channel halaman 1 tidak memuat %q", mau)
		}
	}
	if strings.Contains(body, "Channel Audit 13") {
		t.Error("channel halaman 1 memuat item halaman 2")
	}
	body = get("/youtube-api?tab=channel&halaman_channel=2")
	for _, mau := range []string{
		"Channel Audit 13", "Channel Audit 24",
		"Halaman 2 dari 3", "tab=channel", "halaman_channel=1",
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("channel halaman 2 tidak memuat %q", mau)
		}
	}
	if strings.Contains(body, "Channel Audit 01") {
		t.Error("channel halaman 2 memuat item halaman 1")
	}

	// Aksi tujuan (tambah) redirect kembali tab Tujuan.
	body = get("/live?tab=tujuan")
	resp, _ := do(t, c, "POST", e.srv.URL+"/live/tujuan", url.Values{
		"csrf_token": {csrfFrom(t, body)},
		"nama":       {"Tujuan Baru Fixer"},
		"platform":   {"custom"},
		"url":        {"rtmp://ingest.example.com/live"},
		"stream_key": {"key-fixer-1234"},
	})
	loc, _ := url.QueryUnescape(resp.Header.Get("Location"))
	if !strings.Contains(loc, "tab=tujuan") || strings.Contains(loc, "galat=") {
		t.Errorf("tambah tujuan redirect %q, mau tab=tujuan tanpa galat", loc)
	}

	// Sukses upload JSON kredensial (redirect URI terdaftar)
	// langsung tab Channel.
	body = get("/youtube-api")
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	// csrf_token harus mendahului file (multipart streaming).
	if err := mw.WriteField("csrf_token", csrfFrom(t, body)); err != nil {
		t.Fatal(err)
	}
	fw, err := mw.CreateFormFile("client_secret_json", "client_secret.json")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(fw, `{"web":{"client_id":"fixer.apps.googleusercontent.com",`+
		`"client_secret":"secret-fixer","redirect_uris":[%q]}}`,
		e.srv.URL+"/youtube-api/callback")
	mw.Close()
	req, err := http.NewRequest("POST",
		e.srv.URL+"/youtube-api/kredensial-json", &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err = c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	loc, _ = url.QueryUnescape(resp.Header.Get("Location"))
	if !strings.Contains(loc, "tab=channel") || strings.Contains(loc, "galat=") {
		t.Errorf("upload JSON redirect %q, mau tab=channel tanpa galat", loc)
	}

	// Kartu terjadwal dijeda + thumb kosong: badge DIJEDA tepat
	// satu, thumb berpenanda session-thumb-kosong.
	res, err := e.db.Exec(`INSERT INTO playlists (name, kind)
		VALUES ('Playlist Fixer', 'video')`)
	if err != nil {
		t.Fatal(err)
	}
	plID, _ := res.LastInsertId()
	var destID int64
	if err := e.db.QueryRow(`SELECT id FROM destinations
		ORDER BY id LIMIT 1`).Scan(&destID); err != nil {
		t.Fatal(err)
	}
	res, err = e.db.Exec(`INSERT INTO streams
		(name, playlist_id, destination_id, status, owner)
		VALUES ('Sesi Dijeda Fixer', ?, ?, 'stopped', 'jadwal')`,
		plID, destID)
	if err != nil {
		t.Fatal(err)
	}
	sid, _ := res.LastInsertId()
	if _, err := e.db.Exec(`INSERT INTO schedules
		(stream_id, kind, start_time, duration_minutes, days, enabled,
		 next_run_at)
		VALUES (?, 'harian', '19:00', 120, 127, 0, '2027-01-05T12:00:00Z')`,
		sid); err != nil {
		t.Fatal(err)
	}
	body = get("/live?tab=terjadwal")
	if n := strings.Count(body, ">DIJEDA<"); n != 1 {
		t.Errorf("badge DIJEDA tampil %d kali, mau tepat 1", n)
	}
	if !strings.Contains(body, "session-thumb-kosong") {
		t.Error("thumb kosong terjadwal tidak berpenanda session-thumb-kosong")
	}

	// live.js menyembunyikan tombol tab YouTube API + pindah ke
	// tab Tujuan; shell.js memulihkan fokus auto-search + ARIA tab.
	body = get("/static/live.js")
	for _, mau := range []string{
		`[data-tab-btn="youtube"]`, "ytTabBtn.hidden", "_activateTab",
		`select[data-platform]`,
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("live.js tidak memuat %q", mau)
		}
	}
	body = get("/static/shell.js")
	for _, mau := range []string{
		"gowan-auto-search-focus", "sessionStorage", "aria-controls",
		"tabpanel", "data-tab-url-param",
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("shell.js tidak memuat %q", mau)
		}
	}
	body = get("/static/app.css")
	for _, mau := range []string{
		".pill-tab[hidden]", ".session-thumb-kosong",
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("app.css tidak memuat %q", mau)
		}
	}
}
