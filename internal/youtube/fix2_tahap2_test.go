package youtube_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// M6 residual: persiapan yang sedang jalan (broadcast insert
// tertahan di Google) tidak boleh didahului disconnect/ganti
// kredensial. Run engine memang sudah terbuka saat persiapan, tapi
// guard tidak boleh bergantung pada baris run saja: start yang
// balapan sebelum run tercatat harus tetap aman.
func TestDisconnectGantiKredensialSaatPersiapanDitolak(t *testing.T) {
	h := newHarness(t)
	block := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(block) }) }
	t.Cleanup(release)
	entered := make(chan struct{}, 1)
	h.fake.mu.Lock()
	h.fake.broadcastBlock = block
	h.fake.broadcastEntered = entered
	h.fake.mu.Unlock()

	type hasil struct {
		err error
	}
	done := make(chan hasil, 1)
	go func() {
		_, err := h.svc.PrepareYouTube(context.Background(), h.request())
		done <- hasil{err}
	}()
	<-entered

	if err := h.svc.Disconnect(context.Background(), h.channel.ID); err == nil ||
		!strings.Contains(err.Error(), "disiapkan") {
		t.Errorf("disconnect saat persiapan err = %v, mau ditolak jelas", err)
	}
	if err := h.svc.SaveConfig("456-baru.apps.googleusercontent.com",
		"secret-baru"); err == nil ||
		!strings.Contains(err.Error(), "disiapkan") {
		t.Errorf("ganti kredensial saat persiapan err = %v, mau ditolak jelas", err)
	}
	// Token + kredensial utuh selagi persiapan berjalan.
	var blob []byte
	if err := h.db.QueryRow(`SELECT refresh_token_encrypted
		FROM youtube_channels WHERE id = ?`, h.channel.ID).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	if len(blob) == 0 {
		t.Error("refresh token terhapus selagi persiapan berjalan")
	}
	cfg, err := h.svc.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ClientID != "123-abc.apps.googleusercontent.com" {
		t.Errorf("client ID berubah selagi persiapan: %q", cfg.ClientID)
	}

	release()
	if r := <-done; r.err != nil {
		t.Fatalf("persiapan sesudah disconnect ditolak harus sukses: %v", r.err)
	}
}

// M6 residual arah sebaliknya: disconnect yang sudah jalan (revoke
// tertahan di Google) tidak boleh didahului start/persiapan baru.
// Persiapan gagal jujur tanpa membuat broadcast, token terhapus
// hanya oleh disconnect yang menang.
func TestPersiapanSaatDisconnectBerjalanDitolak(t *testing.T) {
	h := newHarness(t)
	block := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(block) }) }
	t.Cleanup(release)
	entered := make(chan struct{}, 1)
	h.fake.mu.Lock()
	h.fake.revokeBlock = block
	h.fake.revokeEntered = entered
	h.fake.mu.Unlock()

	done := make(chan error, 1)
	go func() {
		done <- h.svc.Disconnect(context.Background(), h.channel.ID)
	}()
	<-entered

	if _, err := h.svc.PrepareYouTube(context.Background(), h.request()); err == nil ||
		!strings.Contains(err.Error(), "diputus") {
		t.Errorf("persiapan saat disconnect berjalan err = %v, mau gagal jujur", err)
	}
	h.fake.mu.Lock()
	broadcasts := h.fake.broadcasts
	h.fake.mu.Unlock()
	if broadcasts != 0 {
		t.Errorf("broadcast terbuat %d selagi disconnect berjalan, mau 0", broadcasts)
	}

	release()
	if err := <-done; err != nil {
		t.Fatalf("disconnect yang menang harus sukses: %v", err)
	}
	ch, err := h.svc.GetChannel(h.channel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ch.Status != "terputus" {
		t.Errorf("status sesudah disconnect = %q, mau terputus", ch.Status)
	}
	var blob []byte
	if err := h.db.QueryRow(`SELECT refresh_token_encrypted
		FROM youtube_channels WHERE id = ?`, h.channel.ID).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	if len(blob) != 0 {
		t.Error("refresh token masih ada sesudah disconnect")
	}
}

// Minor: cleanup boot menjangkau run yang ditutup restart/manual
// (crash di tengah stop/restart mempertahankan alasan itu di run,
// broadcast-nya bisa belum tertutup), bukan hanya "Server
// berhenti". Run selesai normal dan run lama >48 jam tidak disentuh.
func TestCleanupBootRunRestartManual(t *testing.T) {
	h := newHarness(t)
	now := time.Now().UTC()
	recent := now.Add(-time.Hour).Format(time.RFC3339)
	old := now.Add(-72 * time.Hour).Format(time.RFC3339)
	rows := []struct {
		video, result, reason, finished string
	}{
		{"video-restart", "dihentikan", "Restart manual", recent},
		{"video-manual", "dihentikan", "Dihentikan manual", recent},
		{"video-server", "dihentikan", "Server berhenti", recent},
		{"video-gagal-tutup", "gagal", "ffmpeg berhenti. Broadcast YouTube gagal ditutup otomatis (x); tutup manual di YouTube Studio.", recent},
		{"video-selesai", "selesai", "", recent},
		{"video-lama", "dihentikan", "Restart manual", old},
	}
	for _, r := range rows {
		if _, err := h.db.Exec(`INSERT INTO runs
			(stream_name, owner, started_at, finished_at, result,
			 error_message, yt_channel_id, yt_video_id)
			VALUES ('Sesi', 'manual', ?, ?, ?, ?, ?, ?)`,
			recent, r.finished, r.result, r.reason, h.channel.ID, r.video); err != nil {
			t.Fatal(err)
		}
	}
	h.svc.CompleteStaleBroadcasts(context.Background())
	h.fake.mu.Lock()
	transitions := append([]string(nil), h.fake.transitions...)
	h.fake.mu.Unlock()
	// Empat run basi ditutup (transition complete masing-masing);
	// selesai normal + lama tidak.
	if len(transitions) != 4 {
		t.Errorf("transition complete cleanup boot = %v, mau 4 (restart/manual/server/gagal-tutup)", transitions)
	}
	for _, tr := range transitions {
		if tr != "complete" {
			t.Errorf("transition cleanup boot = %q, mau complete", tr)
		}
	}
}

// Disconnect dobel bersamaan (klik ganda) terserialisasi: yang
// kedua menunggu yang pertama, lalu sukses idempoten — bukan
// ditolak seolah persiapan berjalan.
func TestDisconnectDobelBersamaanIdempoten(t *testing.T) {
	h := newHarness(t)
	block := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(block) }) }
	t.Cleanup(release)
	entered := make(chan struct{}, 1)
	h.fake.mu.Lock()
	h.fake.revokeBlock = block
	h.fake.revokeEntered = entered
	h.fake.mu.Unlock()

	done := make(chan error, 2)
	go func() { done <- h.svc.Disconnect(context.Background(), h.channel.ID) }()
	<-entered
	go func() { done <- h.svc.Disconnect(context.Background(), h.channel.ID) }()
	select {
	case err := <-done:
		t.Fatalf("disconnect selesai (%v) selagi revoke pertama tertahan", err)
	case <-time.After(300 * time.Millisecond):
	}
	release()
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Errorf("disconnect ke-%d err = %v, mau sukses idempoten", i+1, err)
		}
	}
}
