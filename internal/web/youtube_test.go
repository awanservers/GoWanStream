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
)

// fakeGoogleWeb server Google palsu untuk tes menu/modal YouTube API.
func fakeGoogleWeb(t *testing.T, quota bool) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"akses","refresh_token":"refresh","expires_in":3600,"scope":"https://www.googleapis.com/auth/youtube.force-ssl https://www.googleapis.com/auth/youtube.readonly"}`)
	})
	mux.HandleFunc("POST /revoke", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /youtube/v3/channels", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"items":[{"id":"UCweb123","snippet":{"title":"Channel Web","thumbnails":{"medium":{"url":"https://yt3.ggpht.com/a.jpg"}}}}]}`)
	})
	mux.HandleFunc("POST /youtube/v3/liveBroadcasts", func(w http.ResponseWriter, r *http.Request) {
		if quota {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"error":{"code":403,"message":"quota","errors":[{"reason":"quotaExceeded"}]}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"video-web-1"}`)
	})
	mux.HandleFunc("POST /youtube/v3/liveStreams", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"stream-1","cdn":{"ingestionInfo":{"streamName":"kunci-web","ingestionAddress":"rtmp://127.0.0.1:9/live"}}}`)
	})
	mux.HandleFunc("POST /youtube/v3/liveBroadcasts/bind", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{}`)
	})
	mux.HandleFunc("GET /youtube/v3/liveStreams", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"items":[{"status":{"streamStatus":"active"}}]}`)
	})
	mux.HandleFunc("POST /youtube/v3/liveBroadcasts/transition", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func youtubeTestEnv(t *testing.T, quota bool) (*testEnv, *http.Client, string) {
	t.Helper()
	google := fakeGoogleWeb(t, quota)
	e := newTestEnvMutate(t, func(s *Server) {
		s.youtube.AuthURL = google.URL + "/auth"
		s.youtube.TokenURL = google.URL + "/token"
		s.youtube.RevokeURL = google.URL + "/revoke"
		s.youtube.APIBase = google.URL + "/youtube/v3"
		s.youtube.UploadBase = google.URL + "/upload/youtube/v3"
		s.youtube.PollInterval = time.Millisecond
	})
	c := newClient(t)
	e.setupAdmin(t, c)
	_, body := do(t, c, "GET", e.srv.URL+"/youtube-api", nil)
	csrf := csrfFrom(t, body)
	if !strings.Contains(body, e.srv.URL+"/youtube-api/callback") {
		t.Fatalf("redirect URI persis origin tidak tampil:\n%s", body)
	}
	resp, _ := do(t, c, "POST", e.srv.URL+"/youtube-api/kredensial", url.Values{
		"csrf_token":    {csrf},
		"client_id":     {"123-web.apps.googleusercontent.com"},
		"client_secret": {"secret-web-palsu"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("simpan kredensial = %d", resp.StatusCode)
	}
	_, body = do(t, c, "GET", e.srv.URL+"/youtube-api", nil)
	if strings.Contains(body, "secret-web-palsu") {
		t.Fatal("client secret tampil polos di menu YouTube API")
	}
	if !strings.Contains(body, "••••") {
		t.Fatal("client secret tidak tampil ••••")
	}
	// Tautkan: ambil state dari redirect otorisasi, lalu callback.
	resp, _ = do(t, c, "GET", e.srv.URL+"/youtube-api/tautkan", nil)
	loc := resp.Header.Get("Location")
	parsed, err := url.Parse(loc)
	if err != nil || !strings.HasPrefix(loc, google.URL+"/auth?") {
		t.Fatalf("redirect tautkan = %q", loc)
	}
	state := parsed.Query().Get("state")
	if state == "" || parsed.Query().Get("access_type") != "offline" {
		t.Fatalf("parameter OAuth kurang: %q", loc)
	}
	if parsed.Query().Get("redirect_uri") != e.srv.URL+"/youtube-api/callback" {
		t.Fatalf("redirect_uri OAuth = %q", parsed.Query().Get("redirect_uri"))
	}
	// State salah ditolak, tidak ada channel tertaut.
	resp, _ = do(t, c, "GET",
		e.srv.URL+"/youtube-api/callback?code=x&state=salah", nil)
	if !strings.Contains(resp.Header.Get("Location"), "galat=") {
		t.Fatalf("callback state salah tidak ditolak: %q", resp.Header.Get("Location"))
	}
	// State benar (yang tadi belum terpakai karena state salah beda).
	resp, _ = do(t, c, "GET",
		e.srv.URL+"/youtube-api/callback?code=kode&state="+state, nil)
	if !strings.Contains(resp.Header.Get("Location"), "pesan=") {
		t.Fatalf("callback benar gagal: %q", resp.Header.Get("Location"))
	}
	_, body = do(t, c, "GET", e.srv.URL+"/youtube-api", nil)
	if !strings.Contains(body, "Channel Web") ||
		!strings.Contains(body, "UCweb123") ||
		!strings.Contains(body, "Terhubung") {
		t.Fatalf("daftar channel tidak tampil:\n%s", body)
	}
	var channelID int64
	if err := e.db.QueryRow(`SELECT id FROM youtube_channels
		WHERE channel_id = 'UCweb123'`).Scan(&channelID); err != nil {
		t.Fatal(err)
	}
	return e, c, fmt.Sprint(channelID)
}

func TestMenuYouTubeAPIOAuthCallback(t *testing.T) {
	youtubeTestEnv(t, false)
}

func TestModalManualYouTubeAPIKuotaRunGagal(t *testing.T) {
	e, c, channelID := youtubeTestEnv(t, true)
	// Video siap pakai untuk sumber manual.
	dir := filepath.Join(e.dataDir, "assets", "video")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ambient.mp4"),
		[]byte("bukan-video-asli"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := e.db.Exec(`INSERT INTO assets
		(kind, name, path, duration_seconds, video_codec, audio_codec,
		 readiness, probe_status)
		VALUES ('video', 'ambient.mp4', 'assets/video/ambient.mp4',
		 60, 'h264', 'aac', 'ready', 'selesai')`)
	if err != nil {
		t.Fatal(err)
	}
	videoID, _ := res.LastInsertId()
	_, body := do(t, c, "GET", e.srv.URL+"/live", nil)
	if !strings.Contains(body, "Buat siaran YouTube otomatis") ||
		!strings.Contains(body, "Channel Web") ||
		!strings.Contains(body, "Pengungkapan AI") ||
		!strings.Contains(body, "Sisipkan iklan live berkala") {
		t.Fatal("blok YouTube API modal manual tidak lengkap")
	}
	csrf := csrfFrom(t, body)
	resp, _ := do(t, c, "POST", e.srv.URL+"/live/manual", url.Values{
		"csrf_token": {csrf}, "nama": {"Sesi API Web"},
		"sumber": {"manual"}, "video_id": {fmt.Sprint(videoID)},
		"mode_putar": {"loop-urut"}, "platform": {"youtube"},
		"yt_enabled": {"1"}, "yt_channel_id": {channelID},
		"yt_title": {"Judul Web"}, "yt_category_id": {"10"},
		"yt_privacy": {"public"}, "yt_ai_disclosure": {"ya"},
	})
	loc := resp.Header.Get("Location")
	decoded, _ := url.QueryUnescape(loc)
	// Persiapan asinkron: request tidak menunggu Google; pesan
	// jujur "sedang disiapkan", kegagalan kuota tercatat run gagal.
	if !strings.Contains(decoded, "sedang disiapkan") {
		t.Fatalf("pesan modal manual async = %q", decoded)
	}
	var result, reason string
	deadline := time.Now().Add(10 * time.Second)
	for {
		if err := e.db.QueryRow(`SELECT COALESCE(result, ''), error_message
			FROM runs ORDER BY id DESC LIMIT 1`).Scan(&result, &reason); err != nil {
			t.Fatal(err)
		}
		if result != "" || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if result != "gagal" || !strings.Contains(reason, "Kuota") {
		t.Errorf("run = %q/%q, mau gagal kuota tercatat", result, reason)
	}
	var ytEnabled int
	if err := e.db.QueryRow(`SELECT yt_enabled FROM streams
		WHERE name = 'Sesi API Web'`).Scan(&ytEnabled); err != nil {
		t.Fatal(err)
	}
	if ytEnabled != 1 {
		t.Error("konfigurasi API sesi tidak tersimpan")
	}
}

func TestJadwalkanMultiSlotYouTubeAPI(t *testing.T) {
	e, c, channelID := youtubeTestEnv(t, false)
	// Playlist video + grup judul 3 item.
	res, err := e.db.Exec(`INSERT INTO playlists (name, kind, order_mode, loop)
		VALUES ('Playlist Tes', 'video', 'urut', 1)`)
	if err != nil {
		t.Fatal(err)
	}
	playlistID, _ := res.LastInsertId()
	res, err = e.db.Exec(`INSERT INTO assets
		(kind, name, path, duration_seconds, video_codec, audio_codec,
		 readiness, probe_status)
		VALUES ('video', 'a.mp4', 'assets/video/a.mp4', 60,
		 'h264', 'aac', 'ready', 'selesai')`)
	if err != nil {
		t.Fatal(err)
	}
	assetID, _ := res.LastInsertId()
	if _, err := e.db.Exec(`INSERT INTO playlist_items
		(playlist_id, asset_id, side, position) VALUES (?, ?, 'video', 1)`,
		playlistID, assetID); err != nil {
		t.Fatal(err)
	}
	res, err = e.db.Exec(`INSERT INTO playlists (name, kind)
		VALUES ('Grup Judul Web', 'judul')`)
	if err != nil {
		t.Fatal(err)
	}
	titleGroup, _ := res.LastInsertId()
	for i, title := range []string{"Satu", "Dua", "Tiga"} {
		if _, err := e.db.Exec(`INSERT INTO title_items
			(playlist_id, position, title) VALUES (?, ?, ?)`,
			titleGroup, i+1, title); err != nil {
			t.Fatal(err)
		}
	}
	_, body := do(t, c, "GET", e.srv.URL+"/live?tab=terjadwal", nil)
	csrf := csrfFrom(t, body)
	resp, _ := do(t, c, "POST", e.srv.URL+"/live/jadwalkan", url.Values{
		"csrf_token": {csrf}, "nama": {"Jadwal API"},
		"playlist_id": {fmt.Sprint(playlistID)},
		"mode_putar":  {"loop"}, "platform": {"youtube"},
		"tipe": {"setiap-hari"}, "jam": {"19:00"},
		"durasi_chip": {"60"}, "multi_slot": {"1"},
		"jumlah_sesi": {"3"}, "jeda_menit": {"30"},
		"judul_playlist_id": {fmt.Sprint(titleGroup)},
		"yt_enabled":        {"1"}, "yt_channel_id": {channelID},
		"yt_title": {"Cadangan"}, "yt_category_id": {"24"},
		"yt_privacy": {"unlisted"},
	})
	loc := resp.Header.Get("Location")
	decoded, _ := url.QueryUnescape(loc)
	if strings.Contains(decoded, "galat=") {
		t.Fatalf("jadwalkan multi-slot API gagal: %q", decoded)
	}
	var streams, schedules int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM streams
		WHERE yt_enabled = 1 AND yt_title_playlist_id = ?`,
		titleGroup).Scan(&streams); err != nil {
		t.Fatal(err)
	}
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM schedules
		WHERE title_playlist_id = ?`, titleGroup).Scan(&schedules); err != nil {
		t.Fatal(err)
	}
	if streams != 3 || schedules != 3 {
		t.Errorf("slot API = %d stream/%d jadwal, mau 3/3", streams, schedules)
	}
	// Kartu terjadwal + modal Edit menampilkan badge/konfigurasi API.
	_, body = do(t, c, "GET", e.srv.URL+"/live?tab=terjadwal", nil)
	if !strings.Contains(body, "YouTube API · Channel Web") ||
		!strings.Contains(body, "Cadangan") {
		t.Fatal("badge/konfigurasi API kartu terjadwal tidak tampil")
	}
}
