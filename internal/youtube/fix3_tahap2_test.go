package youtube_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// Mayor ronde 3: cleanup boot menjangkau SEMUA run dihentikan
// 48 jam ber-video-id, apa pun alasan stop-nya. Crash di tengah
// stop scheduler (jadwal dinonaktifkan/dihapus, waktu stop, durasi
// selesai) atau alasan polos/kosong sama-sama bisa meninggalkan
// broadcast belum tertutup; Complete idempoten terhadap broadcast
// yang sudah tertutup, jadi tidak ada alasan menyaring per teks.
// Run selesai/gagal biasa, run lama >48 jam, dan run tanpa video
// id tetap tidak disentuh.
func TestCleanupBootSemuaAlasanDihentikan(t *testing.T) {
	h := newHarness(t)
	now := time.Now().UTC()
	recent := now.Add(-time.Hour).Format(time.RFC3339)
	old := now.Add(-72 * time.Hour).Format(time.RFC3339)
	rows := []struct {
		video, result, reason, finished string
	}{
		{"video-server", "dihentikan", "Server berhenti", recent},
		{"video-manual", "dihentikan", "Dihentikan manual", recent},
		{"video-restart", "dihentikan", "Restart manual", recent},
		{"video-jadwal-nonaktif", "dihentikan", "Jadwal dinonaktifkan", recent},
		{"video-jadwal-dihapus", "dihentikan", "Jadwal dihapus", recent},
		{"video-waktu-stop", "dihentikan", "Berhenti sesuai waktu stop yang diubah", recent},
		{"video-durasi", "dihentikan", "Durasi jadwal selesai", recent},
		{"video-polos", "dihentikan", "Dihentikan", recent},
		{"video-kosong", "dihentikan", "", recent},
		{"video-gagal-tutup", "gagal", "ffmpeg berhenti. Broadcast YouTube gagal ditutup otomatis (x); tutup manual di YouTube Studio.", recent},
		{"video-gagal-hapus", "gagal", "persiapan gagal (broadcast video-gagal-hapus gagal dihapus otomatis: x; hapus manual di YouTube Studio)", recent},
		{"video-selesai", "selesai", "", recent},
		{"video-gagal-biasa", "gagal", "ffmpeg berhenti", recent},
		{"video-lama", "dihentikan", "Jadwal dinonaktifkan", old},
		{"", "dihentikan", "Jadwal dihapus", recent},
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
	// 9 dihentikan segala alasan + gagal-tutup + gagal-hapus.
	if len(transitions) != 11 {
		t.Errorf("transition complete cleanup boot = %d %v, mau 11 (semua alasan dihentikan + gagal ditutup/dihapus)", len(transitions), transitions)
	}
	for _, tr := range transitions {
		if tr != "complete" {
			t.Errorf("transition cleanup boot = %q, mau complete", tr)
		}
	}
}

// Minor ronde 3: celah handoff Prepare -> Complete sesi basi.
// Sesi yang persiapannya selesai sesudah stop menang (run sudah
// tertutup dihentikan, jadi cek run aktif tidak lagi melindungi)
// belum di-Complete engine: disconnect/ganti kredensial di celah
// itu tidak boleh mendahului penutupan broadcast-nya. Sesudah
// Complete selesai, disconnect boleh lagi.
func TestHandoffPersiapanCompleteBasiVsDisconnect(t *testing.T) {
	h := newHarness(t)
	session, err := h.svc.PrepareYouTube(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	// Run basi sudah tertutup: tidak ada run terbuka yang
	// melindungi sesi ini, hanya guard handoff.
	if err := h.svc.Disconnect(context.Background(), h.channel.ID); err == nil ||
		!strings.Contains(err.Error(), "disiapkan/ditutup") {
		t.Errorf("disconnect di celah handoff err = %v, mau ditolak jelas", err)
	}
	if err := h.svc.SaveConfig("456-baru.apps.googleusercontent.com",
		"secret-baru"); err == nil ||
		!strings.Contains(err.Error(), "disiapkan/ditutup") {
		t.Errorf("ganti kredensial di celah handoff err = %v, mau ditolak jelas", err)
	}
	var blob []byte
	if err := h.db.QueryRow(`SELECT refresh_token_encrypted
		FROM youtube_channels WHERE id = ?`, h.channel.ID).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	if len(blob) == 0 {
		t.Error("refresh token terhapus di celah handoff")
	}
	cfg, err := h.svc.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ClientID != "123-abc.apps.googleusercontent.com" {
		t.Errorf("client ID berubah di celah handoff: %q", cfg.ClientID)
	}

	if err := session.Complete(context.Background()); err != nil {
		t.Fatalf("Complete sesi basi sesudah disconnect ditolak harus sukses: %v", err)
	}
	// Guard lepas sesudah Complete: disconnect sekarang boleh.
	if err := h.svc.Disconnect(context.Background(), h.channel.ID); err != nil {
		t.Errorf("disconnect sesudah Complete sesi basi err = %v, mau sukses", err)
	}
}

// Minor ronde 3 konkuren: Complete sesi basi yang sedang jalan
// (transition tertahan di Google) menolak disconnect/ganti
// kredensial sampai selesai, lalu keduanya boleh.
func TestCompleteBasiKonkurenVsDisconnect(t *testing.T) {
	h := newHarness(t)
	session, err := h.svc.PrepareYouTube(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	block := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(block) }) }
	t.Cleanup(release)
	entered := make(chan struct{}, 1)
	h.fake.mu.Lock()
	h.fake.transitionBlock = block
	h.fake.transitionEntered = entered
	h.fake.mu.Unlock()

	done := make(chan error, 1)
	go func() { done <- session.Complete(context.Background()) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Complete basi tidak sampai transition")
	}

	if err := h.svc.Disconnect(context.Background(), h.channel.ID); err == nil ||
		!strings.Contains(err.Error(), "disiapkan/ditutup") {
		t.Errorf("disconnect saat Complete basi jalan err = %v, mau ditolak jelas", err)
	}
	if err := h.svc.SaveConfig("456-baru.apps.googleusercontent.com",
		"secret-baru"); err == nil ||
		!strings.Contains(err.Error(), "disiapkan/ditutup") {
		t.Errorf("ganti kredensial saat Complete basi jalan err = %v, mau ditolak jelas", err)
	}
	select {
	case err := <-done:
		t.Fatalf("Complete selesai (%v) selagi transition tertahan", err)
	case <-time.After(200 * time.Millisecond):
	}

	release()
	if err := <-done; err != nil {
		t.Fatalf("Complete basi harus sukses sesudah dilepas: %v", err)
	}
	h.fake.mu.Lock()
	h.fake.transitionBlock = nil
	h.fake.mu.Unlock()
	if err := h.svc.Disconnect(context.Background(), h.channel.ID); err != nil {
		t.Errorf("disconnect sesudah Complete basi err = %v, mau sukses", err)
	}
}

// Guard handoff tidak bocor ke masa live: sesudah GoLive, yang
// menolak disconnect adalah cek run aktif; run tertutup sesudah
// live, disconnect boleh (guard sudah lepas di GoLive).
func TestGuardHandoffLepasSesudahGoLive(t *testing.T) {
	h := newHarness(t)
	res, err := h.db.Exec(`INSERT INTO runs
		(stream_name, owner, started_at, yt_channel_id, yt_video_id)
		VALUES ('Sesi Live API', 'manual', '2026-12-27T00:00:00Z', ?, 'video-1')`,
		h.channel.ID)
	if err != nil {
		t.Fatal(err)
	}
	runID, _ := res.LastInsertId()
	session, err := h.svc.PrepareYouTube(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	if err := session.GoLive(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Disconnect(context.Background(), h.channel.ID); err == nil ||
		!strings.Contains(err.Error(), "sedang berjalan") {
		t.Errorf("disconnect saat live err = %v, mau ditolak cek run aktif", err)
	}
	if _, err := h.db.Exec(`UPDATE runs SET result = 'dihentikan',
		finished_at = '2026-12-27T01:00:00Z' WHERE id = ?`, runID); err != nil {
		t.Fatal(err)
	}
	if err := session.Complete(context.Background()); err != nil {
		t.Fatalf("Complete sesudah live: %v", err)
	}
	if err := h.svc.Disconnect(context.Background(), h.channel.ID); err != nil {
		t.Errorf("disconnect sesudah live selesai err = %v, mau sukses (guard tidak bocor)", err)
	}
}

// Cleanup boot memegang guard melintasi seluruh daftar basi:
// disconnect/ganti kredensial ditolak selama penutupan berjalan
// (termasuk antar-item), sesudahnya boleh.
func TestCleanupBootKonkurenVsDisconnect(t *testing.T) {
	h := newHarness(t)
	recent := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	for _, video := range []string{"video-basi-1", "video-basi-2"} {
		if _, err := h.db.Exec(`INSERT INTO runs
			(stream_name, owner, started_at, finished_at, result,
			 error_message, yt_channel_id, yt_video_id)
			VALUES ('Sesi', 'manual', ?, ?, 'dihentikan',
			 'Jadwal dinonaktifkan', ?, ?)`,
			recent, recent, h.channel.ID, video); err != nil {
			t.Fatal(err)
		}
	}
	block := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(block) }) }
	t.Cleanup(release)
	entered := make(chan struct{}, 1)
	h.fake.mu.Lock()
	h.fake.transitionBlock = block
	h.fake.transitionEntered = entered
	h.fake.mu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.svc.CompleteStaleBroadcasts(context.Background())
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("cleanup boot tidak sampai transition broadcast basi")
	}

	if err := h.svc.Disconnect(context.Background(), h.channel.ID); err == nil ||
		!strings.Contains(err.Error(), "disiapkan/ditutup") {
		t.Errorf("disconnect saat cleanup boot err = %v, mau ditolak jelas", err)
	}
	if err := h.svc.SaveConfig("456-baru.apps.googleusercontent.com",
		"secret-baru"); err == nil ||
		!strings.Contains(err.Error(), "disiapkan/ditutup") {
		t.Errorf("ganti kredensial saat cleanup boot err = %v, mau ditolak jelas", err)
	}

	release()
	<-done
	h.fake.mu.Lock()
	transitions := append([]string(nil), h.fake.transitions...)
	h.fake.transitionBlock = nil
	h.fake.mu.Unlock()
	if len(transitions) != 2 {
		t.Errorf("transition cleanup boot = %v, mau 2 broadcast basi ditutup", transitions)
	}
	if err := h.svc.Disconnect(context.Background(), h.channel.ID); err != nil {
		t.Errorf("disconnect sesudah cleanup boot err = %v, mau sukses", err)
	}
}
