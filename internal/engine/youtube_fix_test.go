//go:build !windows

package engine

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// blockingPreparer persiapan yang tertahan sampai konteks dibatalkan
// (atau dilepas manual), meniru panggilan Google yang lambat.
type blockingPreparer struct {
	entered   chan struct{}
	release   chan struct{} // bila terisi, Prepare menunggu ini lalu sukses
	session   *fakeYTSession
	mu        sync.Mutex
	cancelled bool
}

func (p *blockingPreparer) PrepareYouTube(ctx context.Context,
	req YouTubeRunRequest) (YouTubeSession, error) {
	if req.OnBroadcastCreated != nil {
		req.OnBroadcastCreated("video-block", req.ChannelName)
	}
	select {
	case p.entered <- struct{}{}:
	default:
	}
	if p.release != nil {
		<-p.release
		return p.session, nil
	}
	<-ctx.Done()
	p.mu.Lock()
	p.cancelled = true
	p.mu.Unlock()
	return nil, ctx.Err()
}

func (p *blockingPreparer) wasCancelled() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cancelled
}

// M1: start tidak terblokir persiapan 90 detik; stop saat persiapan
// membatalkan konteksnya bersih, tanpa ffmpeg, run ditutup
// dihentikan, video id sudah tercatat untuk cleanup boot.
func TestPersiapanYouTubeAsyncStopMembatalkan(t *testing.T) {
	h := newHarness(t, testOptions())
	video := h.makeVideo("yt-block.mp4", 3, 440)
	streamID := h.makeYTStream("Sesi Block", video)
	preparer := &blockingPreparer{entered: make(chan struct{}, 1)}
	h.mgr.SetYouTubePreparer(preparer)

	start := time.Now()
	if err := h.mgr.Start(streamID, OwnerManual); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("start terblokir persiapan selama %s", elapsed)
	}
	<-preparer.entered
	snap := h.snapshot(streamID)
	if snap.Status != StatusStarting || snap.PID != 0 {
		t.Fatalf("snapshot saat persiapan = %q PID %d, mau starting tanpa ffmpeg",
			snap.Status, snap.PID)
	}
	// Video id tercatat segera sesudah broadcast terbuat.
	var videoID string
	if err := h.db.QueryRow(`SELECT yt_video_id FROM runs
		WHERE stream_id = ? ORDER BY id DESC LIMIT 1`, streamID).
		Scan(&videoID); err != nil {
		t.Fatal(err)
	}
	if videoID != "video-block" {
		t.Errorf("yt_video_id saat persiapan = %q, mau video-block", videoID)
	}

	start = time.Now()
	if err := h.mgr.Stop(streamID); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("stop terblokir persiapan selama %s", elapsed)
	}
	waitFor(t, "konteks persiapan dibatalkan", 5*time.Second,
		preparer.wasCancelled)
	snap = h.snapshot(streamID)
	if snap.Status != StatusStopped || snap.PID != 0 {
		t.Errorf("sesudah stop = %q PID %d, mau stopped tanpa ffmpeg",
			snap.Status, snap.PID)
	}
	if snap.YouTubeVideoID != "" {
		t.Errorf("tautan video basi tampil sesudah stop: %q", snap.YouTubeVideoID)
	}
	runs := h.runs(streamID)
	if len(runs) != 1 || runs[0].Result.String != "dihentikan" {
		t.Fatalf("runs = %+v, mau satu dihentikan", runs)
	}
}

// M1: shutdown saat persiapan membatalkan dan kembali dalam batas,
// run ditutup alasan server berhenti (cleanup boot menemukan
// broadcast-nya dari yt_video_id).
func TestPersiapanYouTubeShutdownMembatalkan(t *testing.T) {
	h := newHarness(t, testOptions())
	video := h.makeVideo("yt-shutdown.mp4", 3, 440)
	streamID := h.makeYTStream("Sesi Shutdown", video)
	preparer := &blockingPreparer{entered: make(chan struct{}, 1)}
	h.mgr.SetYouTubePreparer(preparer)
	if err := h.mgr.Start(streamID, OwnerManual); err != nil {
		t.Fatal(err)
	}
	<-preparer.entered
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	start := time.Now()
	if err := h.mgr.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown saat persiapan: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("shutdown terblokir persiapan selama %s", elapsed)
	}
	if !preparer.wasCancelled() {
		t.Error("konteks persiapan tidak dibatalkan shutdown")
	}
	runs := h.runs(streamID)
	if len(runs) != 1 || runs[0].Result.String != "dihentikan" ||
		!strings.HasPrefix(runs[0].Error, "Server berhenti") {
		t.Fatalf("runs = %+v, mau dihentikan server berhenti", runs)
	}
}

// M1: persiapan yang selesai sesudah stop menang tidak spawn
// ffmpeg; broadcast-nya ditutup (Complete), bukan yatim.
func TestPersiapanSelesaiSesudahStopBroadcastDitutup(t *testing.T) {
	h := newHarness(t, testOptions())
	server := newRTMPServer(t)
	server.start()
	video := h.makeVideo("yt-race.mp4", 3, 440)
	streamID := h.makeYTStream("Sesi Race", video)
	session := &fakeYTSession{rtmpURL: server.url()}
	preparer := &blockingPreparer{
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
		session: session,
	}
	h.mgr.SetYouTubePreparer(preparer)
	if err := h.mgr.Start(streamID, OwnerManual); err != nil {
		t.Fatal(err)
	}
	<-preparer.entered
	if err := h.mgr.Stop(streamID); err != nil {
		t.Fatal(err)
	}
	close(preparer.release)
	waitFor(t, "broadcast basi ditutup", 10*time.Second, func() bool {
		_, done := session.counts()
		return done == 1
	})
	snap := h.snapshot(streamID)
	if snap.Status != StatusStopped || snap.PID != 0 {
		t.Errorf("sesudah race stop = %q PID %d, mau stopped tanpa ffmpeg",
			snap.Status, snap.PID)
	}
}
