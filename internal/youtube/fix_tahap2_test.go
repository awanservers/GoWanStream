package youtube_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/awanservers/GoWanStream/internal/youtube"
)

// M2: error transien poll + transition live (liveStarting) dicoba
// lagi sampai PollTimeout, tidak langsung membunuh run.
func TestGoLiveRetryTransien(t *testing.T) {
	h := newHarness(t)
	session, err := h.svc.PrepareYouTube(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	h.fake.mu.Lock()
	h.fake.pollErrs = 2
	h.fake.transitionErrs = map[string]int{"live": 2}
	h.fake.broadcastStates = []string{"liveStarting"}
	h.fake.mu.Unlock()
	if err := session.GoLive(context.Background()); err != nil {
		t.Fatalf("GoLive transien harus sembuh dengan retry: %v", err)
	}
	h.fake.mu.Lock()
	transitions := append([]string(nil), h.fake.transitions...)
	h.fake.mu.Unlock()
	if strings.Join(transitions, ",") != "live,live,live" {
		t.Errorf("transition live dicoba %v, mau 3 kali", transitions)
	}
}

// M3: Complete retry transition complete saat status masih
// liveStarting/live, dan jalur hapus broadcast belum-live retry
// delete transien; kegagalan akhir jujur menyebut percobaan.
func TestCompleteRetryTransien(t *testing.T) {
	h := newHarness(t)
	session, err := h.svc.PrepareYouTube(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	h.fake.mu.Lock()
	h.fake.transitionErrs = map[string]int{"complete": 2}
	h.fake.broadcastStates = []string{"liveStarting", "live"}
	h.fake.mu.Unlock()
	if err := session.Complete(context.Background()); err != nil {
		t.Fatalf("Complete transien harus sembuh dengan retry: %v", err)
	}
	h.fake.mu.Lock()
	transitions := append([]string(nil), h.fake.transitions...)
	h.fake.mu.Unlock()
	if strings.Join(transitions, ",") != "complete,complete,complete" {
		t.Errorf("transition complete dicoba %v, mau 3 kali", transitions)
	}
}

func TestCompleteHapusBroadcastRetryDanVideoRemoved(t *testing.T) {
	h := newHarness(t)
	session, err := h.svc.PrepareYouTube(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	h.fake.mu.Lock()
	h.fake.transitionErrs = map[string]int{"complete": 5}
	h.fake.broadcastStates = []string{"ready"}
	h.fake.deleteErrs = 1
	h.fake.mu.Unlock()
	if err := session.Complete(context.Background()); err != nil {
		t.Fatalf("Complete jalur hapus harus retry delete: %v", err)
	}
	vr, ok := session.(interface{ VideoRemoved() bool })
	if !ok || !vr.VideoRemoved() {
		t.Error("broadcast terhapus harus dilaporkan VideoRemoved")
	}
	h.fake.mu.Lock()
	deleted := append([]string(nil), h.fake.deleted...)
	h.fake.mu.Unlock()
	if len(deleted) != 1 {
		t.Errorf("broadcast terhapus = %v, mau 1", deleted)
	}
}

func TestCompleteTetapGagalJujur(t *testing.T) {
	h := newHarness(t)
	session, err := h.svc.PrepareYouTube(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	h.fake.mu.Lock()
	h.fake.transitionErrs = map[string]int{"complete": 99}
	h.fake.broadcastStates = []string{"live"}
	h.fake.mu.Unlock()
	err = session.Complete(context.Background())
	if err == nil || !strings.Contains(err.Error(), "percobaan") {
		t.Fatalf("Complete gagal akhir harus jujur: %v", err)
	}
	h.fake.mu.Lock()
	n := len(h.fake.transitions)
	h.fake.mu.Unlock()
	if n != 6 {
		t.Errorf("percobaan complete = %d, mau terbatas 6", n)
	}
}

func makeTitleGroup(t *testing.T, h *harness, titles ...string) int64 {
	t.Helper()
	res, err := h.db.Exec(`INSERT INTO playlists (name, kind)
		VALUES ('Grup Judul', 'judul')`)
	if err != nil {
		t.Fatal(err)
	}
	group, _ := res.LastInsertId()
	for i, title := range titles {
		if _, err := h.db.Exec(`INSERT INTO title_items
			(playlist_id, position, title) VALUES (?, ?, ?)`,
			group, i+1, title); err != nil {
			t.Fatal(err)
		}
	}
	return group
}

// M4 probe reviewer: dua klaim bersamaan sama-sama gagal, indeks
// kembali ke 0 (item pertama tidak terbakar).
func TestKlaimRotasiBersamaanGagalIndeksKembaliNol(t *testing.T) {
	h := newHarness(t)
	group := makeTitleGroup(t, h, "Judul Satu", "Judul Dua", "Judul Tiga")
	h.fake.mu.Lock()
	h.fake.quota = true
	h.fake.mu.Unlock()
	req := h.request()
	req.Title = ""
	req.TitlePlaylistID = group
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = h.svc.PrepareYouTube(context.Background(), req)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err == nil {
			t.Fatalf("klaim %d harus gagal kuota", i)
		}
	}
	info, err := h.svc.RotationInfo(group, "judul")
	if err != nil {
		t.Fatal(err)
	}
	if info.NextIndex != 0 || info.NextLabel != "Judul Satu" {
		t.Fatalf("sesudah 2 klaim gagal berikutnya = %+v, mau indeks 0 Judul Satu", info)
	}
	h.fake.mu.Lock()
	h.fake.quota = false
	h.fake.mu.Unlock()
	if _, err := h.svc.PrepareYouTube(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	h.fake.mu.Lock()
	last := h.fake.titles[len(h.fake.titles)-1]
	h.fake.mu.Unlock()
	if last != "Judul Satu" {
		t.Errorf("judul sesudah klaim gagal = %q, mau Judul Satu", last)
	}
}

// M4: Advance manual saat persiapan berjalan tidak membakar item
// yang sedang diklaim bila persiapan itu gagal; item yang dilewati
// Advance tetap terlewati.
func TestAdvanceSaatPersiapanTidakMembakarKlaim(t *testing.T) {
	h := newHarness(t)
	group := makeTitleGroup(t, h, "Judul Satu", "Judul Dua", "Judul Tiga")
	block := make(chan struct{})
	entered := make(chan struct{}, 1)
	h.fake.mu.Lock()
	h.fake.broadcastBlock = block
	h.fake.broadcastEntered = entered
	h.fake.mu.Unlock()
	req := h.request()
	req.Title = ""
	req.TitlePlaylistID = group
	done := make(chan error, 1)
	go func() {
		_, err := h.svc.PrepareYouTube(context.Background(), req)
		done <- err
	}()
	<-entered // klaim Judul Satu sudah diambil, insert broadcast tertahan
	info, err := h.svc.AdvanceRotation(group, "judul")
	if err != nil {
		t.Fatal(err)
	}
	if info.NextLabel != "Judul Tiga" {
		t.Fatalf("Advance saat persiapan: berikutnya = %+v, mau Judul Tiga (Dua dilewati)", info)
	}
	h.fake.mu.Lock()
	h.fake.quota = true
	h.fake.broadcastBlock = nil
	h.fake.mu.Unlock()
	close(block)
	if err := <-done; err == nil {
		t.Fatal("persiapan harus gagal kuota")
	}
	info, err = h.svc.RotationInfo(group, "judul")
	if err != nil {
		t.Fatal(err)
	}
	if info.NextIndex != 0 || info.NextLabel != "Judul Satu" {
		t.Fatalf("klaim gagal sesudah Advance: berikutnya = %+v, mau indeks 0 Judul Satu", info)
	}
	h.fake.mu.Lock()
	h.fake.quota = false
	h.fake.mu.Unlock()
	if _, err := h.svc.PrepareYouTube(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	info, err = h.svc.RotationInfo(group, "judul")
	if err != nil {
		t.Fatal(err)
	}
	if info.NextLabel != "Judul Tiga" {
		t.Errorf("sesudah Satu terpakai berikutnya = %+v, mau Judul Tiga (Dua terlewati Advance)", info)
	}
}

// M6: disconnect/ganti kredensial ditolak selagi sesi API aktif;
// ganti client menandai channel perlu taut ulang invalid_client.
func TestDisconnectDanGantiKredensialSaatLiveDitolak(t *testing.T) {
	h := newHarness(t)
	res, err := h.db.Exec(`INSERT INTO runs
		(stream_name, owner, started_at, yt_channel_id, yt_video_id)
		VALUES ('Sesi Live API', 'manual', '2026-12-27T00:00:00Z', ?, 'video-1')`,
		h.channel.ID)
	if err != nil {
		t.Fatal(err)
	}
	runID, _ := res.LastInsertId()
	if err := h.svc.Disconnect(context.Background(), h.channel.ID); err == nil ||
		!strings.Contains(err.Error(), "sedang berjalan") {
		t.Errorf("disconnect saat live err = %v, mau ditolak jelas", err)
	}
	if err := h.svc.SaveConfig("456-baru.apps.googleusercontent.com",
		"secret-baru"); err == nil ||
		!strings.Contains(err.Error(), "sedang berjalan") {
		t.Errorf("ganti kredensial saat live err = %v, mau ditolak jelas", err)
	}
	// Run selesai: ganti client boleh, channel ditandai jujur.
	if _, err := h.db.Exec(`UPDATE runs SET result = 'dihentikan',
		finished_at = '2026-12-27T01:00:00Z' WHERE id = ?`, runID); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.SaveConfig("456-baru.apps.googleusercontent.com",
		"secret-baru"); err != nil {
		t.Fatal(err)
	}
	ch, err := h.svc.GetChannel(h.channel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ch.Status != youtube.StatusKedaluwarsa ||
		!strings.Contains(ch.StatusDetail, "invalid_client") ||
		!strings.Contains(ch.StatusLabel(), "tautkan ulang") {
		t.Errorf("status sesudah ganti client = %q %q, mau kedaluwarsa invalid_client tautkan ulang",
			ch.Status, ch.StatusDetail)
	}
}

// M6: refresh invalid_client menandai status jujur.
func TestRefreshInvalidClientStatusJujur(t *testing.T) {
	h := newHarness(t)
	h.fake.mu.Lock()
	h.fake.tokenErr = "invalid_client"
	h.fake.mu.Unlock()
	svc := youtube.New(h.db, mustCipher(t, h.dataDir), h.dests, h.dataDir, "")
	svc.TokenURL = h.svc.TokenURL
	svc.APIBase = h.svc.APIBase
	svc.UploadBase = h.svc.UploadBase
	if err := svc.CheckChannel(context.Background(), h.channel.ID); err == nil {
		t.Fatal("cek channel invalid_client harus error")
	}
	ch, err := svc.GetChannel(h.channel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ch.Status != youtube.StatusKedaluwarsa ||
		!strings.Contains(ch.StatusDetail, "invalid_client") {
		t.Errorf("status = %q %q, mau kedaluwarsa invalid_client", ch.Status, ch.StatusDetail)
	}
}

// Minor: state OAuth dikonsumsi atomik, tepat satu pemenang.
func TestOAuthStateKonsumsiAtomik(t *testing.T) {
	h := newHarness(t)
	if _, err := h.db.Exec(`INSERT INTO users (id, username, password_hash)
		VALUES (1, 'admin', 'x')`); err != nil {
		t.Fatal(err)
	}
	state, err := h.svc.NewOAuthState(1)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- h.svc.ConsumeOAuthState(state, 1)
		}()
	}
	wg.Wait()
	close(results)
	ok := 0
	for err := range results {
		if err == nil {
			ok++
		}
	}
	if ok != 1 {
		t.Errorf("state dikonsumsi %d kali, mau tepat 1", ok)
	}
}

// Minor: scope consent sebagian ditolak saat tautkan.
func TestScopeConsentSebagianDitolak(t *testing.T) {
	h := newHarness(t)
	h.fake.mu.Lock()
	h.fake.scopeOverride = "https://www.googleapis.com/auth/youtube.readonly"
	h.fake.mu.Unlock()
	if _, err := h.svc.LinkChannel(context.Background(), "kode",
		"http://localhost:8080/youtube-api/callback"); err == nil ||
		!strings.Contains(err.Error(), "scope") {
		t.Errorf("scope sebagian err = %v, mau ditolak menyebut scope", err)
	}
}

// Minor: cleanup persiapan gagal menghapus liveStream yatim juga;
// kegagalan hapus broadcast disebut di error; callback video id
// dipanggil segera sesudah broadcast terbuat.
func TestCleanupPersiapanGagalHapusStreamDanCatatError(t *testing.T) {
	h := newHarness(t)
	h.fake.mu.Lock()
	h.fake.bindErr = true
	h.fake.mu.Unlock()
	var created, removed string
	req := h.request()
	req.OnBroadcastCreated = func(videoID, channelName string) { created = videoID }
	req.OnBroadcastRemoved = func() { removed = "ya" }
	if _, err := h.svc.PrepareYouTube(context.Background(), req); err == nil {
		t.Fatal("bind gagal harus error")
	}
	if created != "video-1" {
		t.Errorf("callback broadcast terbuat = %q, mau video-1 segera", created)
	}
	if removed != "ya" {
		t.Error("callback broadcast terhapus tidak dipanggil")
	}
	h.fake.mu.Lock()
	deleted := append([]string(nil), h.fake.deleted...)
	streamDeleted := append([]string(nil), h.fake.streamDeleted...)
	h.fake.mu.Unlock()
	if len(deleted) != 1 || len(streamDeleted) != 1 || streamDeleted[0] != "stream-1" {
		t.Errorf("cleanup yatim broadcast=%v stream=%v, mau masing-masing 1", deleted, streamDeleted)
	}

	h2 := newHarness(t)
	h2.fake.mu.Lock()
	h2.fake.adsReject = true
	h2.fake.deleteErrs = 99
	h2.fake.mu.Unlock()
	_, err := h2.svc.PrepareYouTube(context.Background(), h2.request())
	if err == nil || !strings.Contains(err.Error(), "gagal dihapus otomatis") {
		t.Errorf("hapus broadcast gagal harus disebut di error: %v", err)
	}
}

// Minor: thumbnail raksasa ditolak dari ukuran file sebelum upload.
func TestThumbnailRaksasaDitolakSebelumUpload(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.dataDir, "assets", "gambar")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "raksasa.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(51 << 20); err != nil { // sparse, tidak menulis 51 MiB
		t.Fatal(err)
	}
	f.Close()
	res, err := h.db.Exec(`INSERT INTO assets (kind, name, path, size_bytes)
		VALUES ('gambar', 'raksasa.png', 'assets/gambar/raksasa.png', ?)`,
		51<<20)
	if err != nil {
		t.Fatal(err)
	}
	assetID, _ := res.LastInsertId()
	req := h.request()
	req.ThumbnailAssetID = assetID
	start := time.Now()
	_, err = h.svc.PrepareYouTube(context.Background(), req)
	if err == nil || !strings.Contains(err.Error(), "50 MiB") {
		t.Fatalf("thumbnail raksasa err = %v, mau ditolak 50 MiB", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("penolakan thumbnail raksasa terlalu lama (file dibaca penuh?)")
	}
	h.fake.mu.Lock()
	thumbs := len(h.fake.thumbBodies)
	h.fake.mu.Unlock()
	if thumbs != 0 {
		t.Error("thumbnail raksasa tetap diupload")
	}
}
