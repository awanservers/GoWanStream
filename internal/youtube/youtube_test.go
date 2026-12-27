package youtube_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/awanservers/GoWanStream/internal/db"
	"github.com/awanservers/GoWanStream/internal/destinations"
	"github.com/awanservers/GoWanStream/internal/engine"
	"github.com/awanservers/GoWanStream/internal/youtube"
)

// fakeGoogle server Google palsu lokal: token, channels,
// liveBroadcasts, liveStreams, videos, thumbnails. Mencatat semua
// panggilan supaya urutan lifecycle + payload bisa diasertakan.
type fakeGoogle struct {
	mu          sync.Mutex
	calls       []string
	titles      []string
	transitions []string
	deleted     []string
	thumbTypes  []string
	thumbBodies [][]byte
	videosPut   []map[string]any
	monetizePut []map[string]any
	broadcasts  int
	quota       bool
	revoked     bool
	adsReject   bool
	// Hook fixer tahap 2.
	scopeOverride     string
	tokenErr          string // error OAuth untuk grant refresh_token
	pollErrs          int    // liveStreams.list 500 sekian kali dulu
	transitionErrs    map[string]int
	transitionReason  string
	broadcastStates   []string // antrean lifeCycleStatus, terakhir berulang
	deleteErrs        int
	streamDeleted     []string
	bindErr           bool
	broadcastBlock    chan struct{}
	broadcastEntered  chan struct{}
	revokeBlock       chan struct{}
	revokeEntered     chan struct{}
	transitionBlock   chan struct{}
	transitionEntered chan struct{}
}

func (f *fakeGoogle) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func googleError(w http.ResponseWriter, status int, reason, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"error":{"code":%d,"message":%q,"errors":[{"reason":%q,"message":%q}]}}`,
		status, msg, reason, msg)
}

func (f *fakeGoogle) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.record("token:" + r.PostFormValue("grant_type"))
		f.mu.Lock()
		revoked := f.revoked
		tokenErr := f.tokenErr
		scope := f.scopeOverride
		f.mu.Unlock()
		if tokenErr != "" && r.PostFormValue("grant_type") == "refresh_token" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, `{"error":%q,"error_description":"ditolak"}`, tokenErr)
			return
		}
		if revoked && r.PostFormValue("grant_type") == "refresh_token" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`)
			return
		}
		if scope == "" {
			scope = "https://www.googleapis.com/auth/youtube.force-ssl https://www.googleapis.com/auth/youtube.readonly"
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":"akses-palsu","refresh_token":"refresh-palsu","expires_in":3600,"token_type":"Bearer","scope":%q}`, scope)
	})
	mux.HandleFunc("POST /revoke", func(w http.ResponseWriter, r *http.Request) {
		f.record("revoke")
		f.mu.Lock()
		block, entered := f.revokeBlock, f.revokeEntered
		f.mu.Unlock()
		if entered != nil {
			select {
			case entered <- struct{}{}:
			default:
			}
		}
		if block != nil {
			<-block
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /youtube/v3/channels", func(w http.ResponseWriter, r *http.Request) {
		f.record("channels.list")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"items":[{"id":"UCpalsu123","snippet":{"title":"Channel Tes","thumbnails":{"medium":{"url":"https://yt3.ggpht.com/avatar.jpg"}}}}]}`)
	})
	mux.HandleFunc("POST /youtube/v3/liveBroadcasts", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		quota := f.quota
		f.broadcasts++
		n := f.broadcasts
		if snippet, ok := body["snippet"].(map[string]any); ok {
			f.titles = append(f.titles, fmt.Sprint(snippet["title"]))
		}
		f.mu.Unlock()
		f.record("liveBroadcasts.insert")
		f.mu.Lock()
		block, entered := f.broadcastBlock, f.broadcastEntered
		f.mu.Unlock()
		if entered != nil {
			select {
			case entered <- struct{}{}:
			default:
			}
		}
		if block != nil {
			<-block
			f.mu.Lock()
			quota = f.quota
			f.mu.Unlock()
		}
		if quota {
			googleError(w, http.StatusForbidden, "quotaExceeded",
				"The request cannot be completed because you have exceeded your quota.")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"video-%d"}`, n)
	})
	mux.HandleFunc("PUT /youtube/v3/liveBroadcasts", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.monetizePut = append(f.monetizePut, body)
		reject := f.adsReject
		f.mu.Unlock()
		f.record("liveBroadcasts.update")
		if reject {
			googleError(w, http.StatusForbidden,
				"monetizationDetailsModificationNotAllowed",
				"Monetization details cannot be modified.")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	})
	mux.HandleFunc("DELETE /youtube/v3/liveBroadcasts", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		if f.deleteErrs > 0 {
			f.deleteErrs--
			f.mu.Unlock()
			f.record("liveBroadcasts.delete")
			googleError(w, http.StatusInternalServerError, "backendError", "gagal hapus")
			return
		}
		f.deleted = append(f.deleted, r.URL.Query().Get("id"))
		f.mu.Unlock()
		f.record("liveBroadcasts.delete")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /youtube/v3/liveStreams", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.streamDeleted = append(f.streamDeleted, r.URL.Query().Get("id"))
		f.mu.Unlock()
		f.record("liveStreams.delete")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /youtube/v3/liveBroadcasts", func(w http.ResponseWriter, r *http.Request) {
		f.record("liveBroadcasts.list")
		f.mu.Lock()
		state := "complete"
		if len(f.broadcastStates) > 0 {
			state = f.broadcastStates[0]
			if len(f.broadcastStates) > 1 {
				f.broadcastStates = f.broadcastStates[1:]
			}
		}
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"items":[{"status":{"lifeCycleStatus":%q}}]}`, state)
	})
	mux.HandleFunc("POST /youtube/v3/liveBroadcasts/bind", func(w http.ResponseWriter, r *http.Request) {
		f.record("liveBroadcasts.bind")
		f.mu.Lock()
		bindErr := f.bindErr
		f.mu.Unlock()
		if bindErr {
			googleError(w, http.StatusInternalServerError, "backendError", "bind gagal")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	})
	mux.HandleFunc("POST /youtube/v3/liveBroadcasts/transition", func(w http.ResponseWriter, r *http.Request) {
		status := r.URL.Query().Get("broadcastStatus")
		f.mu.Lock()
		block, entered := f.transitionBlock, f.transitionEntered
		f.mu.Unlock()
		if entered != nil {
			select {
			case entered <- struct{}{}:
			default:
			}
		}
		if block != nil {
			<-block
		}
		f.mu.Lock()
		f.transitions = append(f.transitions, status)
		fail := f.transitionErrs[status] > 0
		if fail {
			f.transitionErrs[status]--
		}
		reason := f.transitionReason
		f.mu.Unlock()
		f.record("liveBroadcasts.transition")
		if fail {
			if reason == "" {
				reason = "invalidBroadcastStatus"
			}
			googleError(w, http.StatusBadRequest, reason, "status belum bisa")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	})
	mux.HandleFunc("PUT /youtube/v3/videos", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.videosPut = append(f.videosPut, body)
		f.mu.Unlock()
		f.record("videos.update:" + r.URL.Query().Get("part"))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	})
	mux.HandleFunc("POST /youtube/v3/liveStreams", func(w http.ResponseWriter, r *http.Request) {
		f.record("liveStreams.insert")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"stream-1","cdn":{"ingestionInfo":{"streamName":"kunci-api-rahasia","ingestionAddress":"rtmp://a.rtmp.youtube.com/live2","rtmpsIngestionAddress":"rtmps://a.rtmps.youtube.com/live2"}}}`)
	})
	mux.HandleFunc("GET /youtube/v3/liveStreams", func(w http.ResponseWriter, r *http.Request) {
		f.record("liveStreams.list")
		f.mu.Lock()
		if f.pollErrs > 0 {
			f.pollErrs--
			f.mu.Unlock()
			googleError(w, http.StatusInternalServerError, "backendError", "poll gagal")
			return
		}
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"items":[{"status":{"streamStatus":"active"}}]}`)
	})
	mux.HandleFunc("POST /upload/youtube/v3/thumbnails/set", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.thumbTypes = append(f.thumbTypes, r.Header.Get("Content-Type"))
		f.thumbBodies = append(f.thumbBodies, body)
		f.mu.Unlock()
		f.record("thumbnails.set")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	})
	return mux
}

type harness struct {
	db      *sql.DB
	dataDir string
	svc     *youtube.Service
	dests   *destinations.Store
	fake    *fakeGoogle
	channel youtube.Channel
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dataDir := t.TempDir()
	database, err := db.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	cipher, err := destinations.NewCipher("secret-tes-panjang-sekali", dataDir)
	if err != nil {
		t.Fatal(err)
	}
	dests := destinations.NewStore(database, cipher)
	fake := &fakeGoogle{}
	server := httptest.NewServer(fake.handler())
	t.Cleanup(server.Close)
	svc := youtube.New(database, cipher, dests, dataDir, "")
	svc.TokenURL = server.URL + "/token"
	svc.RevokeURL = server.URL + "/revoke"
	svc.APIBase = server.URL + "/youtube/v3"
	svc.UploadBase = server.URL + "/upload/youtube/v3"
	svc.PollInterval = time.Millisecond
	svc.PollTimeout = 5 * time.Second
	h := &harness{db: database, dataDir: dataDir, svc: svc,
		dests: dests, fake: fake}
	if err := svc.SaveConfig("123-abc.apps.googleusercontent.com",
		"client-secret-palsu"); err != nil {
		t.Fatal(err)
	}
	channels, err := svc.LinkChannel(context.Background(), "kode-palsu",
		"http://localhost:8080/youtube-api/callback")
	if err != nil {
		t.Fatal(err)
	}
	if len(channels) != 1 {
		t.Fatalf("channel tertaut = %d, mau 1", len(channels))
	}
	h.channel = channels[0]
	return h
}

func (h *harness) request() engine.YouTubeRunRequest {
	return engine.YouTubeRunRequest{
		StreamName: "Sesi Tes", ChannelDBID: h.channel.ID,
		ChannelID: h.channel.ChannelID, ChannelName: h.channel.Title,
		Title: "Hujan Piano", Description: "Ambient",
		CategoryID: "10", Privacy: "public", Tags: "hujan, piano",
		AIDisclosure: "ya", AdsEnabled: true, AdsIntervalMinutes: 12,
	}
}

func (h *harness) imageAsset(t *testing.T, name string, body []byte) int64 {
	t.Helper()
	dir := filepath.Join(h.dataDir, "assets", "gambar")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := h.db.Exec(`INSERT INTO assets (kind, name, path)
		VALUES ('gambar', ?, ?)`, name, "assets/gambar/"+name)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestOAuthCallbackSimpanChannelTerenkripsi(t *testing.T) {
	h := newHarness(t)
	if h.channel.Title != "Channel Tes" || h.channel.ChannelID != "UCpalsu123" {
		t.Errorf("channel = %+v", h.channel)
	}
	if h.channel.Status != youtube.StatusTerhubung {
		t.Errorf("status = %q", h.channel.Status)
	}
	// Refresh token + client secret tersimpan terenkripsi, bukan polos.
	var refreshBlob, secretBlob []byte
	if err := h.db.QueryRow(`SELECT refresh_token_encrypted
		FROM youtube_channels WHERE id = ?`, h.channel.ID).
		Scan(&refreshBlob); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(refreshBlob), "refresh-palsu") {
		t.Error("refresh token tersimpan polos")
	}
	if err := h.db.QueryRow(`SELECT client_secret_encrypted
		FROM youtube_config WHERE id = 1`).Scan(&secretBlob); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(secretBlob), "client-secret-palsu") {
		t.Error("client secret tersimpan polos")
	}
	cfg, err := h.svc.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SecretMask != "••••" || !cfg.HasSecret {
		t.Errorf("config tampil = %+v, mau secret ••••", cfg)
	}
	// Tujuan placeholder ada tapi tidak tampil di daftar tujuan manual.
	list, err := h.dests.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Errorf("daftar tujuan manual berisi placeholder: %+v", list)
	}
	var placeholder int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM destinations
		WHERE youtube_channel_id = ?`, h.channel.ID).Scan(&placeholder); err != nil {
		t.Fatal(err)
	}
	if placeholder != 1 {
		t.Errorf("placeholder channel = %d, mau 1", placeholder)
	}
}

func TestOAuthStateSekaliPakai(t *testing.T) {
	h := newHarness(t)
	if _, err := h.db.Exec(`INSERT INTO users (id, username, password_hash)
		VALUES (1, 'admin', 'x')`); err != nil {
		t.Fatal(err)
	}
	state, err := h.svc.NewOAuthState(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.svc.ConsumeOAuthState("state-salah", 1); err == nil {
		t.Error("state salah diterima")
	}
	if err := h.svc.ConsumeOAuthState(state, 2); err == nil {
		t.Error("state user lain diterima")
	}
	// State yang benar sudah terhabiskan oleh percobaan user lain di
	// atas (sekali pakai apa pun hasilnya).
	if err := h.svc.ConsumeOAuthState(state, 1); err == nil {
		t.Error("state dipakai dua kali")
	}
	state2, err := h.svc.NewOAuthState(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.svc.ConsumeOAuthState(state2, 1); err != nil {
		t.Errorf("state benar ditolak: %v", err)
	}
}

func TestKredensialJSON(t *testing.T) {
	h := newHarness(t)
	if _, err := h.svc.SaveConfigJSON([]byte(
		`{"installed":{"client_id":"x.apps.googleusercontent.com","client_secret":"y"}}`)); err == nil ||
		!strings.Contains(err.Error(), "Web application") {
		t.Errorf("JSON installed harus ditolak jelas, dapat: %v", err)
	}
	uris, err := h.svc.SaveConfigJSON([]byte(`{"web":{
		"client_id":"999-xyz.apps.googleusercontent.com",
		"client_secret":"secret-baru",
		"redirect_uris":["http://localhost:8080/youtube-api/callback"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(uris) != 1 {
		t.Errorf("redirect URIs = %v", uris)
	}
	cfg, _ := h.svc.GetConfig()
	if cfg.ClientID != "999-xyz.apps.googleusercontent.com" {
		t.Errorf("client id sesudah JSON = %q", cfg.ClientID)
	}
}

func TestLifecycleBroadcastPenuh(t *testing.T) {
	h := newHarness(t)
	thumbID := h.imageAsset(t, "thumb.png",
		[]byte("\x89PNG\r\n\x1a\nisi-png-palsu"))
	req := h.request()
	req.ThumbnailAssetID = thumbID
	kids := false
	req.MadeForKids = &kids

	session, err := h.svc.PrepareYouTube(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if session.VideoID() != "video-1" {
		t.Errorf("video id = %q", session.VideoID())
	}
	if session.RTMPURL() != "rtmps://a.rtmps.youtube.com/live2" {
		t.Errorf("RTMP URL = %q, mau RTMPS ingestion", session.RTMPURL())
	}
	if session.StreamKey() != "kunci-api-rahasia" {
		t.Error("stream key API tidak terbaca sesi")
	}
	// Urutan lifecycle: insert broadcast, videos.update (tag+AI),
	// monetisasi, thumbnail, insert stream, bind.
	want := []string{"liveBroadcasts.insert", "videos.update:snippet,status",
		"liveBroadcasts.update", "thumbnails.set", "liveStreams.insert",
		"liveBroadcasts.bind"}
	h.fake.mu.Lock()
	calls := append([]string(nil), h.fake.calls...)
	videosPut := h.fake.videosPut
	monetize := h.fake.monetizePut
	thumbTypes := h.fake.thumbTypes
	h.fake.mu.Unlock()
	joined := strings.Join(calls, " ")
	pos := -1
	for _, w := range want {
		at := strings.Index(joined[pos+1:], w)
		if at < 0 {
			t.Fatalf("panggilan %q tidak ada sesudah posisi %d; calls=%v", w, pos, calls)
		}
		pos += at + 1
	}
	if len(videosPut) != 1 {
		t.Fatalf("videos.update = %d kali", len(videosPut))
	}
	status, _ := videosPut[0]["status"].(map[string]any)
	if status["containsSyntheticMedia"] != true {
		t.Errorf("containsSyntheticMedia = %v, mau true", status["containsSyntheticMedia"])
	}
	if status["embeddable"] != true || status["publicStatsViewable"] != true {
		t.Errorf("status videos.update harus eksplisit embeddable/publicStats: %v", status)
	}
	snippet, _ := videosPut[0]["snippet"].(map[string]any)
	if tags, _ := snippet["tags"].([]any); len(tags) != 2 {
		t.Errorf("tags terkirim = %v", snippet["tags"])
	}
	if len(monetize) != 1 {
		t.Fatalf("monetisasi update = %d kali", len(monetize))
	}
	details, _ := monetize[0]["monetizationDetails"].(map[string]any)
	schedule, _ := details["cuepointSchedule"].(map[string]any)
	config, _ := schedule["creatorCuepointConfig"].(map[string]any)
	if config["repeatIntervalSecs"] != float64(720) {
		t.Errorf("repeatIntervalSecs = %v, mau 720 (12 menit)", config["repeatIntervalSecs"])
	}
	if len(thumbTypes) != 1 || thumbTypes[0] != "image/png" {
		t.Errorf("thumbnail content-type = %v", thumbTypes)
	}

	if err := session.GoLive(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := session.Complete(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Complete idempoten: panggilan kedua tidak transition lagi.
	if err := session.Complete(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.fake.mu.Lock()
	transitions := append([]string(nil), h.fake.transitions...)
	h.fake.mu.Unlock()
	if strings.Join(transitions, ",") != "live,complete" {
		t.Errorf("transitions = %v, mau [live complete]", transitions)
	}
}

func TestRotasiTigaSlotPersisten(t *testing.T) {
	h := newHarness(t)
	res, err := h.db.Exec(`INSERT INTO playlists (name, kind)
		VALUES ('Grup Judul', 'judul')`)
	if err != nil {
		t.Fatal(err)
	}
	titleGroup, _ := res.LastInsertId()
	for i, title := range []string{"Judul Satu", "Judul Dua", "Judul Tiga"} {
		if _, err := h.db.Exec(`INSERT INTO title_items
			(playlist_id, position, title, description, tags)
			VALUES (?, ?, ?, '', '')`, titleGroup, i+1, title); err != nil {
			t.Fatal(err)
		}
	}
	res, err = h.db.Exec(`INSERT INTO playlists (name, kind)
		VALUES ('Grup Thumb', 'thumbnail')`)
	if err != nil {
		t.Fatal(err)
	}
	thumbGroup, _ := res.LastInsertId()
	for i := 0; i < 3; i++ {
		assetID := h.imageAsset(t, fmt.Sprintf("thumb-%d.png", i),
			[]byte("\x89PNG\r\n\x1a\nx"))
		if _, err := h.db.Exec(`INSERT INTO playlist_items
			(playlist_id, asset_id, side, position)
			VALUES (?, ?, 'gambar', ?)`, thumbGroup, assetID, i+1); err != nil {
			t.Fatal(err)
		}
	}
	req := h.request()
	req.Title = ""
	req.Tags = ""
	req.AIDisclosure = ""
	req.AdsEnabled = false
	req.TitlePlaylistID = titleGroup
	req.ThumbnailPlaylistID = thumbGroup
	for slot := 0; slot < 3; slot++ {
		if _, err := h.svc.PrepareYouTube(context.Background(), req); err != nil {
			t.Fatalf("slot %d: %v", slot+1, err)
		}
	}
	h.fake.mu.Lock()
	titles := append([]string(nil), h.fake.titles...)
	thumbs := len(h.fake.thumbBodies)
	h.fake.mu.Unlock()
	if strings.Join(titles, "|") != "Judul Satu|Judul Dua|Judul Tiga" {
		t.Errorf("rotasi judul 3 slot = %v", titles)
	}
	if thumbs != 3 {
		t.Errorf("thumbnail terupload = %d, mau 3", thumbs)
	}
	// Restart (service baru, DB sama): indeks lanjut, bukan ulang
	// dari item pertama selain putaran penuh memang kembali ke awal.
	info, err := h.svc.RotationInfo(titleGroup, "judul")
	if err != nil {
		t.Fatal(err)
	}
	if info.NextIndex != 0 || info.NextLabel != "Judul Satu" {
		t.Errorf("sesudah 3 slot berikutnya = %+v", info)
	}
	// Manual ambil berikutnya melewati Judul Satu.
	info, err = h.svc.AdvanceRotation(titleGroup, "judul")
	if err != nil {
		t.Fatal(err)
	}
	if info.NextLabel != "Judul Dua" {
		t.Errorf("sesudah ambil berikutnya = %+v", info)
	}
	if _, err := h.svc.PrepareYouTube(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	h.fake.mu.Lock()
	last := h.fake.titles[len(h.fake.titles)-1]
	h.fake.mu.Unlock()
	if last != "Judul Dua" {
		t.Errorf("judul sesudah manual advance = %q", last)
	}
}

func TestKuotaGagalKlaimRotasiDilepas(t *testing.T) {
	h := newHarness(t)
	res, err := h.db.Exec(`INSERT INTO playlists (name, kind)
		VALUES ('Grup Judul', 'judul')`)
	if err != nil {
		t.Fatal(err)
	}
	group, _ := res.LastInsertId()
	if _, err := h.db.Exec(`INSERT INTO title_items
		(playlist_id, position, title) VALUES (?, 1, 'Judul Kuota')`,
		group); err != nil {
		t.Fatal(err)
	}
	h.fake.mu.Lock()
	h.fake.quota = true
	h.fake.mu.Unlock()
	req := h.request()
	req.Title = ""
	req.TitlePlaylistID = group
	_, err = h.svc.PrepareYouTube(context.Background(), req)
	if err == nil || !strings.Contains(err.Error(), "Kuota YouTube Data API") {
		t.Fatalf("error kuota = %v", err)
	}
	if strings.Contains(err.Error(), "kunci-api-rahasia") {
		t.Error("stream key bocor ke pesan error")
	}
	info, err := h.svc.RotationInfo(group, "judul")
	if err != nil {
		t.Fatal(err)
	}
	if info.NextIndex != 0 {
		t.Errorf("klaim rotasi tidak dilepas sesudah kuota gagal: %+v", info)
	}
}

func TestTokenRevokedStatusJujur(t *testing.T) {
	h := newHarness(t)
	h.fake.mu.Lock()
	h.fake.revoked = true
	h.fake.mu.Unlock()
	// Service baru = cache access token kosong, refresh dipaksa.
	svc := youtube.New(h.db, mustCipher(t, h.dataDir), h.dests, h.dataDir, "")
	svc.TokenURL = h.svc.TokenURL
	svc.APIBase = h.svc.APIBase
	svc.UploadBase = h.svc.UploadBase
	_, err := svc.PrepareYouTube(context.Background(), h.request())
	if err == nil || !strings.Contains(err.Error(), "kedaluwarsa atau sudah dicabut") {
		t.Fatalf("error revoked = %v", err)
	}
	ch, err := svc.GetChannel(h.channel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ch.Status != youtube.StatusKedaluwarsa {
		t.Errorf("status channel = %q, mau kedaluwarsa", ch.Status)
	}
	if !strings.Contains(ch.StatusLabel(), "tautkan ulang") {
		t.Errorf("label status = %q", ch.StatusLabel())
	}
}

func mustCipher(t *testing.T, dataDir string) *destinations.Cipher {
	t.Helper()
	cipher, err := destinations.NewCipher("secret-tes-panjang-sekali", dataDir)
	if err != nil {
		t.Fatal(err)
	}
	return cipher
}

func TestIklanNonYPPDitolakBroadcastDibersihkan(t *testing.T) {
	h := newHarness(t)
	h.fake.mu.Lock()
	h.fake.adsReject = true
	h.fake.mu.Unlock()
	_, err := h.svc.PrepareYouTube(context.Background(), h.request())
	if err == nil || !strings.Contains(err.Error(), "YouTube Partner Program") {
		t.Fatalf("error iklan non-YPP = %v", err)
	}
	h.fake.mu.Lock()
	deleted := append([]string(nil), h.fake.deleted...)
	h.fake.mu.Unlock()
	if len(deleted) != 1 {
		t.Errorf("broadcast yatim tidak dibersihkan: deleted=%v", deleted)
	}
}

func TestPutuskanTautan(t *testing.T) {
	h := newHarness(t)
	if err := h.svc.Disconnect(context.Background(), h.channel.ID); err != nil {
		t.Fatal(err)
	}
	ch, err := h.svc.GetChannel(h.channel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ch.Status != youtube.StatusTerputus {
		t.Errorf("status = %q, mau terputus", ch.Status)
	}
	var blob []byte
	if err := h.db.QueryRow(`SELECT refresh_token_encrypted
		FROM youtube_channels WHERE id = ?`, h.channel.ID).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	if len(blob) != 0 {
		t.Error("refresh token masih tersimpan sesudah putus")
	}
	// Start sesudah putus gagal jelas, bukan diam-diam jalan.
	svc := youtube.New(h.db, mustCipher(t, h.dataDir), h.dests, h.dataDir, "")
	svc.TokenURL = h.svc.TokenURL
	svc.APIBase = h.svc.APIBase
	svc.UploadBase = h.svc.UploadBase
	if _, err := svc.PrepareYouTube(context.Background(), h.request()); err == nil ||
		!strings.Contains(err.Error(), "belum tertaut") {
		t.Errorf("prepare sesudah putus = %v", err)
	}
}

func TestThumbnailWebPDikonversiJPEG(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.dataDir, "assets", "gambar")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	webp := filepath.Join(dir, "thumb.webp")
	cmd := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi",
		"-i", "color=c=blue:s=64x36", "-frames:v", "1", webp)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("buat webp tes: %v %s", err, out)
	}
	res, err := h.db.Exec(`INSERT INTO assets (kind, name, path)
		VALUES ('gambar', 'thumb.webp', 'assets/gambar/thumb.webp')`)
	if err != nil {
		t.Fatal(err)
	}
	assetID, _ := res.LastInsertId()
	req := h.request()
	req.ThumbnailAssetID = assetID
	if _, err := h.svc.PrepareYouTube(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	h.fake.mu.Lock()
	types := append([]string(nil), h.fake.thumbTypes...)
	bodies := h.fake.thumbBodies
	h.fake.mu.Unlock()
	if len(types) != 1 || types[0] != "image/jpeg" {
		t.Errorf("thumbnail webp terkirim sebagai %v, mau image/jpeg", types)
	}
	if len(bodies) != 1 || len(bodies[0]) < 2 ||
		bodies[0][0] != 0xFF || bodies[0][1] != 0xD8 {
		t.Error("body thumbnail bukan JPEG hasil konversi")
	}
}
