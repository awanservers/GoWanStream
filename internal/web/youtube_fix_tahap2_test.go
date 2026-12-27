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

// fixture sesi API: grup judul sesi terpasang + judul manual ada,
// satu run selesai untuk Jadwal Ulang, satu jadwal untuk Edit.
func ytGrupFixture(t *testing.T, e *testEnv, channelID string) (streamID, groupID, runID, scheduleID int64) {
	t.Helper()
	exec := func(q string, args ...any) int64 {
		res, err := e.db.Exec(q, args...)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	assetID := exec(`INSERT INTO assets
		(kind, name, path, duration_seconds, video_codec, audio_codec,
		 readiness, probe_status)
		VALUES ('video', 'a.mp4', 'assets/video/a.mp4', 60,
		 'h264', 'aac', 'ready', 'selesai')`)
	destID := exec(`INSERT INTO destinations (name, rtmp_url)
		VALUES ('Tujuan', 'rtmp://127.0.0.1/live')`)
	groupID = exec(`INSERT INTO playlists (name, kind)
		VALUES ('Grup Judul Sesi', 'judul')`)
	exec(`INSERT INTO title_items (playlist_id, position, title)
		VALUES (?, 1, 'Judul Rotasi')`, groupID)
	streamID = exec(`INSERT INTO streams
		(name, asset_id, destination_id, yt_enabled, yt_channel_id,
		 yt_title, yt_title_playlist_id)
		VALUES ('Sesi Grup', ?, ?, 1, ?, 'Judul Manual', ?)`,
		assetID, destID, channelID, groupID)
	runID = exec(`INSERT INTO runs
		(stream_id, stream_name, owner, started_at, finished_at, result)
		VALUES (?, 'Sesi Grup', 'manual', '2026-12-27T00:00:00Z',
		 '2026-12-27T01:00:00Z', 'selesai')`, streamID)
	scheduleID = exec(`INSERT INTO schedules
		(stream_id, kind, start_time, duration_minutes, days, enabled)
		VALUES (?, 'harian', '19:00', 60, 127, 1)`, streamID)
	return streamID, groupID, runID, scheduleID
}

func jadwalForm(csrf string) url.Values {
	return url.Values{
		"csrf_token": {csrf}, "tipe": {"setiap-hari"},
		"jam": {"20:00"}, "durasi_chip": {"60"},
	}
}

// M5: Jadwal Ulang memilih "tidak pakai grup" benar-benar
// menonaktifkan grup untuk jadwal itu; grup sesi tidak terhapus.
func TestJadwalUlangTidakPakaiGrup(t *testing.T) {
	e, c, channelID := youtubeTestEnv(t, false)
	streamID, groupID, runID, _ := ytGrupFixture(t, e, channelID)
	_, body := do(t, c, "GET", e.srv.URL+"/live?tab=riwayat", nil)
	csrf := csrfFrom(t, body)
	form := jadwalForm(csrf)
	form.Set("judul_playlist_id", "tidak")
	form.Set("thumbnail_playlist_id", "tidak")
	resp, _ := do(t, c, "POST",
		fmt.Sprintf("%s/live/riwayat/%d/jadwal-ulang", e.srv.URL, runID), form)
	loc, _ := url.QueryUnescape(resp.Header.Get("Location"))
	if strings.Contains(loc, "galat=") {
		t.Fatalf("jadwal ulang tidak pakai grup gagal: %q", loc)
	}
	var disabled int
	var titleGroup *int64
	if err := e.db.QueryRow(`SELECT title_group_disabled,
		title_playlist_id FROM schedules WHERE stream_id = ?
		ORDER BY id DESC LIMIT 1`, streamID).
		Scan(&disabled, &titleGroup); err != nil {
		t.Fatal(err)
	}
	if disabled != 1 || titleGroup != nil {
		t.Errorf("jadwal ulang disabled=%d grup=%v, mau 1 dan kosong",
			disabled, titleGroup)
	}
	var sessionGroup int64
	if err := e.db.QueryRow(`SELECT yt_title_playlist_id FROM streams
		WHERE id = ?`, streamID).Scan(&sessionGroup); err != nil {
		t.Fatal(err)
	}
	if sessionGroup != groupID {
		t.Errorf("grup sesi berubah jadi %d, mau tetap %d", sessionGroup, groupID)
	}
}

// M5: Edit Jadwal memilih "tidak pakai grup" tidak menghapus grup
// sesi diam-diam; field grup tidak terkirim mempertahankan pilihan
// jadwal lama.
func TestEditJadwalTidakPakaiGrupTidakHapusGrupSesi(t *testing.T) {
	e, c, channelID := youtubeTestEnv(t, false)
	streamID, groupID, _, scheduleID := ytGrupFixture(t, e, channelID)
	_, body := do(t, c, "GET", e.srv.URL+"/live?tab=terjadwal", nil)
	csrf := csrfFrom(t, body)
	form := jadwalForm(csrf)
	form.Set("nama", "Sesi Grup")
	form.Set("platform", "youtube")
	form.Set("judul_playlist_id", "tidak")
	form.Set("thumbnail_playlist_id", "tidak")
	form.Set("yt_enabled", "1")
	form.Set("yt_channel_id", channelID)
	form.Set("yt_title", "Judul Manual")
	form.Set("yt_category_id", "24")
	form.Set("yt_privacy", "unlisted")
	resp, _ := do(t, c, "POST",
		fmt.Sprintf("%s/live/jadwal/%d/ubah", e.srv.URL, scheduleID), form)
	loc, _ := url.QueryUnescape(resp.Header.Get("Location"))
	if strings.Contains(loc, "galat=") {
		t.Fatalf("edit jadwal tidak pakai grup gagal: %q", loc)
	}
	var disabled int
	if err := e.db.QueryRow(`SELECT title_group_disabled FROM schedules
		WHERE id = ?`, scheduleID).Scan(&disabled); err != nil {
		t.Fatal(err)
	}
	if disabled != 1 {
		t.Errorf("edit tidak pakai grup disabled = %d, mau 1", disabled)
	}
	var sessionGroup int64
	if err := e.db.QueryRow(`SELECT yt_title_playlist_id FROM streams
		WHERE id = ?`, streamID).Scan(&sessionGroup); err != nil {
		t.Fatal(err)
	}
	if sessionGroup != groupID {
		t.Errorf("grup sesi terhapus edit: %d, mau tetap %d",
			sessionGroup, groupID)
	}
	// Edit lagi tanpa field grup: pilihan tidak-pakai dipertahankan.
	form.Del("judul_playlist_id")
	form.Del("thumbnail_playlist_id")
	resp, _ = do(t, c, "POST",
		fmt.Sprintf("%s/live/jadwal/%d/ubah", e.srv.URL, scheduleID), form)
	loc, _ = url.QueryUnescape(resp.Header.Get("Location"))
	if strings.Contains(loc, "galat=") {
		t.Fatalf("edit tanpa field grup gagal: %q", loc)
	}
	if err := e.db.QueryRow(`SELECT title_group_disabled FROM schedules
		WHERE id = ?`, scheduleID).Scan(&disabled); err != nil {
		t.Fatal(err)
	}
	if disabled != 1 {
		t.Errorf("field grup absen mengubah pilihan: disabled = %d, mau 1",
			disabled)
	}
}

// Minor: CSRF upload JSON dicek sebelum file diproses — file yang
// datang sebelum csrf_token ditolak 403.
func TestUploadJSONCSRFSebelumFile(t *testing.T) {
	e, c, _ := youtubeTestEnv(t, false)
	_, body := do(t, c, "GET", e.srv.URL+"/youtube-api", nil)
	csrf := csrfFrom(t, body)
	build := func(fileFirst bool, token string) (string, *bytes.Buffer) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		writeFile := func() {
			fw, err := mw.CreateFormFile("client_secret_json", "client_secret.json")
			if err != nil {
				t.Fatal(err)
			}
			fmt.Fprint(fw, `{"installed":{"client_id":"999-baru.apps.googleusercontent.com","client_secret":"s3cret"}}`)
		}
		if fileFirst {
			writeFile()
			mw.WriteField("csrf_token", token)
		} else {
			mw.WriteField("csrf_token", token)
			writeFile()
		}
		mw.Close()
		return mw.FormDataContentType(), &buf
	}
	post := func(ct string, buf *bytes.Buffer) int {
		req, err := http.NewRequest("POST",
			e.srv.URL+"/youtube-api/kredensial-json", buf)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", ct)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	ct, buf := build(true, csrf)
	if code := post(ct, buf); code != http.StatusForbidden {
		t.Errorf("file sebelum CSRF = %d, mau 403", code)
	}
	ct, buf = build(false, "token-salah")
	if code := post(ct, buf); code != http.StatusForbidden {
		t.Errorf("CSRF salah = %d, mau 403", code)
	}
	ct, buf = build(false, csrf)
	if code := post(ct, buf); code != http.StatusSeeOther {
		t.Errorf("CSRF benar + JSON benar = %d, mau 303", code)
	}
}

// Minor: avatar hanya dari host Google yang diizinkan (allowlist
// redirect juga memakai pemeriksa yang sama).
func TestAvatarHostAllowlist(t *testing.T) {
	for _, u := range []string{
		"https://yt3.ggpht.com/a.jpg",
		"https://lh3.googleusercontent.com/a.jpg",
		"https://googleusercontent.com/a.jpg",
	} {
		if !avatarHostAllowed(u) {
			t.Errorf("%s harus diizinkan", u)
		}
	}
	for _, u := range []string{
		"http://yt3.ggpht.com/a.jpg",
		"https://evil.example/a.jpg",
		"https://ggpht.com.evil.example/a.jpg",
		"https://evilggpht.com/a.jpg",
		"https://127.0.0.1/a.jpg",
		"",
	} {
		if avatarHostAllowed(u) {
			t.Errorf("%s harus ditolak", u)
		}
	}
}
