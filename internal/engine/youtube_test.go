//go:build !windows

package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeYTSession sesi YouTube palsu untuk tes engine: RTMP menunjuk
// server RTMP lokal, GoLive/Complete dicatat.
type fakeYTSession struct {
	rtmpURL string
	mu      sync.Mutex
	goLive  int
	done    int
	liveErr error
}

func (s *fakeYTSession) VideoID() string     { return "video-engine-1" }
func (s *fakeYTSession) ChannelName() string { return "Channel Engine" }
func (s *fakeYTSession) RTMPURL() string     { return s.rtmpURL }
func (s *fakeYTSession) StreamKey() string   { return "kunci-api-engine-rahasia" }
func (s *fakeYTSession) GoLive(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.goLive++
	return s.liveErr
}
func (s *fakeYTSession) Complete(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done++
	return nil
}
func (s *fakeYTSession) counts() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.goLive, s.done
}

type fakeYTPreparer struct {
	session *fakeYTSession
	err     error
	mu      sync.Mutex
	reqs    []YouTubeRunRequest
}

func (p *fakeYTPreparer) PrepareYouTube(ctx context.Context,
	req YouTubeRunRequest) (YouTubeSession, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	p.mu.Unlock()
	if p.err != nil {
		return nil, p.err
	}
	return p.session, nil
}

// makeYTStream sesi YouTube API: channel + tujuan placeholder +
// konfigurasi yt_* di stream.
func (h *harness) makeYTStream(name string, assetID int64) int64 {
	h.t.Helper()
	res, err := h.db.Exec(`INSERT INTO youtube_channels
		(channel_id, title, status) VALUES ('UCengine', 'Channel Engine', 'terhubung')`)
	if err != nil {
		h.t.Fatal(err)
	}
	channelID, _ := res.LastInsertId()
	dest, err := h.dests.EnsureYouTubeDestination(channelID, "Channel Engine")
	if err != nil {
		h.t.Fatal(err)
	}
	streamID := h.makeStreamAsset(name, assetID, dest.ID, true)
	if _, err := h.db.Exec(`UPDATE streams SET yt_enabled = 1,
		yt_channel_id = ?, yt_title = 'Judul Engine',
		yt_category_id = '10', yt_privacy = 'public'
		WHERE id = ?`, channelID, streamID); err != nil {
		h.t.Fatal(err)
	}
	return streamID
}

func TestYouTubeAPILifecycleEngineRTMPLokal(t *testing.T) {
	h := newHarness(t, testOptions())
	server := newRTMPServer(t)
	server.start()
	video := h.makeVideo("yt.mp4", 3, 440)
	streamID := h.makeYTStream("Sesi API", video)
	session := &fakeYTSession{rtmpURL: server.url()}
	preparer := &fakeYTPreparer{session: session}
	h.mgr.SetYouTubePreparer(preparer)

	if err := h.mgr.Start(streamID, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(streamID, StatusLive, 15*time.Second)
	if snap.YouTubeVideoID != "video-engine-1" {
		t.Errorf("snapshot video id = %q", snap.YouTubeVideoID)
	}
	if snap.YouTubeChannelName != "Channel Engine" {
		t.Errorf("snapshot channel = %q", snap.YouTubeChannelName)
	}
	assertLogNoKey(t, snap, "kunci-api-engine-rahasia")
	server.waitBytes(10_000, 15*time.Second)
	waitFor(t, "GoLive dipanggil", 10*time.Second, func() bool {
		live, _ := session.counts()
		return live == 1
	})
	if len(preparer.reqs) != 1 || preparer.reqs[0].Title != "Judul Engine" {
		t.Errorf("request preparer = %+v", preparer.reqs)
	}
	if err := h.mgr.Stop(streamID); err != nil {
		t.Fatal(err)
	}
	live, done := session.counts()
	if live != 1 || done != 1 {
		t.Errorf("GoLive/Complete = %d/%d, mau 1/1", live, done)
	}
	runs := h.runs(streamID)
	if len(runs) != 1 || !runs[0].Result.Valid || runs[0].Result.String != "dihentikan" {
		t.Fatalf("runs = %+v", runs)
	}
	var videoID, channelName string
	if err := h.db.QueryRow(`SELECT yt_video_id, yt_channel_name
		FROM runs WHERE id = ?`, runs[0].ID).Scan(&videoID, &channelName); err != nil {
		t.Fatal(err)
	}
	if videoID != "video-engine-1" || channelName != "Channel Engine" {
		t.Errorf("snapshot riwayat = %q/%q", videoID, channelName)
	}
	if strings.Contains(runs[0].Error, "kunci-api-engine-rahasia") {
		t.Error("stream key API bocor ke riwayat")
	}
}

func TestYouTubeAPIGagalPersiapanRunGagalTercatat(t *testing.T) {
	h := newHarness(t, testOptions())
	video := h.makeVideo("yt-gagal.mp4", 3, 440)
	streamID := h.makeYTStream("Sesi Kuota", video)
	h.mgr.SetYouTubePreparer(&fakeYTPreparer{
		err: fmt.Errorf("membuat siaran YouTube: Kuota YouTube Data API proyek Google ini habis untuk hari ini"),
	})
	// Persiapan asinkron: start kembali segera, kegagalan tercatat
	// run gagal sesudahnya (bukan memblokir pemanggil).
	if err := h.mgr.Start(streamID, OwnerManual); err != nil {
		t.Fatalf("start async harus kembali tanpa error: %v", err)
	}
	snap := h.waitStatus(streamID, StatusFailed, 10*time.Second)
	if snap.PID != 0 {
		t.Errorf("ffmpeg jalan padahal persiapan API gagal, PID %d", snap.PID)
	}
	runs := h.runs(streamID)
	if len(runs) != 1 || !runs[0].Result.Valid || runs[0].Result.String != "gagal" {
		t.Fatalf("runs = %+v, mau tepat satu run gagal", runs)
	}
	if !strings.Contains(runs[0].Error, "Kuota YouTube Data API") {
		t.Errorf("alasan run = %q", runs[0].Error)
	}
}

func TestYouTubeAPIGoLiveGagalRunGagal(t *testing.T) {
	h := newHarness(t, testOptions())
	server := newRTMPServer(t)
	server.start()
	video := h.makeVideo("yt-live-gagal.mp4", 3, 440)
	streamID := h.makeYTStream("Sesi Live Gagal", video)
	session := &fakeYTSession{rtmpURL: server.url(),
		liveErr: fmt.Errorf("YouTube menolak perubahan status broadcast")}
	h.mgr.SetYouTubePreparer(&fakeYTPreparer{session: session})
	if err := h.mgr.Start(streamID, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(streamID, StatusFailed, 20*time.Second)
	_, done := session.counts()
	if done != 1 {
		t.Errorf("Complete dipanggil %d kali, mau 1", done)
	}
	runs := h.runs(streamID)
	if len(runs) != 1 || runs[0].Result.String != "gagal" ||
		!strings.Contains(runs[0].Error, "gagal dibuat live") {
		t.Errorf("runs = %+v", runs)
	}
}
