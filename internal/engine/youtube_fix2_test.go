//go:build !windows

package engine

import (
	"context"
	"sync"
	"testing"
	"time"
)

// blockingCompleteSession sesi palsu yang Complete-nya tertahan
// sampai dilepas, meniru panggilan Google penutupan yang lambat.
type blockingCompleteSession struct {
	rtmpURL         string
	completeEntered chan struct{}
	completeRelease chan struct{}
	mu              sync.Mutex
	done            int
}

func (s *blockingCompleteSession) VideoID() string     { return "video-basi" }
func (s *blockingCompleteSession) ChannelName() string { return "Channel Engine" }
func (s *blockingCompleteSession) RTMPURL() string     { return s.rtmpURL }
func (s *blockingCompleteSession) StreamKey() string   { return "kunci-basi-rahasia" }
func (s *blockingCompleteSession) GoLive(context.Context) error {
	return nil
}
func (s *blockingCompleteSession) Complete(context.Context) error {
	if s.completeEntered != nil {
		select {
		case s.completeEntered <- struct{}{}:
		default:
		}
	}
	if s.completeRelease != nil {
		<-s.completeRelease
	}
	s.mu.Lock()
	s.done++
	s.mu.Unlock()
	return nil
}
func (s *blockingCompleteSession) completed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

// restartPreparer panggilan pertama tertahan (mengabaikan konteks
// batal, seperti cleanup Google yang tetap jalan), panggilan
// berikutnya langsung sukses.
type restartPreparer struct {
	entered1 chan struct{}
	release1 chan struct{}
	session1 YouTubeSession
	session2 YouTubeSession
	mu       sync.Mutex
	calls    int
}

func (p *restartPreparer) PrepareYouTube(ctx context.Context,
	req YouTubeRunRequest) (YouTubeSession, error) {
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.mu.Unlock()
	if call == 1 {
		close(p.entered1)
		<-p.release1 // sengaja abaikan ctx: cleanup tetap berjalan
		return p.session1, nil
	}
	return p.session2, nil
}

// Minor drain: shutdown menunggu SEMUA goroutine persiapan, bukan
// hanya yang terakhir. Restart meninggalkan persiapan lama yang
// masih membersihkan broadcast-nya; shutdown tidak boleh kembali
// (proses keluar) sebelum persiapan lama + penutupan broadcast
// basinya selesai.
func TestShutdownMenungguSemuaPersiapanRestart(t *testing.T) {
	h := newHarness(t, testOptions())
	server := newRTMPServer(t)
	server.start()
	video := h.makeVideo("yt-drain.mp4", 3, 440)
	streamID := h.makeYTStream("Sesi Drain", video)
	session1 := &blockingCompleteSession{
		rtmpURL:         server.url(),
		completeEntered: make(chan struct{}, 1),
		completeRelease: make(chan struct{}),
	}
	session2 := &fakeYTSession{rtmpURL: server.url()}
	preparer := &restartPreparer{
		entered1: make(chan struct{}),
		release1: make(chan struct{}),
		session1: session1,
		session2: session2,
	}
	h.mgr.SetYouTubePreparer(preparer)
	if err := h.mgr.Start(streamID, OwnerManual); err != nil {
		t.Fatal(err)
	}
	<-preparer.entered1
	if err := h.mgr.Restart(streamID, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(streamID, StatusLive, 15*time.Second)

	shutdownDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		shutdownDone <- h.mgr.Shutdown(ctx)
	}()
	// Persiapan lama masih tertahan: shutdown belum boleh kembali.
	select {
	case err := <-shutdownDone:
		t.Fatalf("shutdown kembali (%v) selagi persiapan lama restart masih berjalan", err)
	case <-time.After(2 * time.Second):
	}
	// Lepas persiapan lama: broadcast basinya ditutup, dan shutdown
	// tetap menunggu penutupan itu selesai.
	close(preparer.release1)
	<-session1.completeEntered
	select {
	case err := <-shutdownDone:
		t.Fatalf("shutdown kembali (%v) selagi completeSession basi masih berjalan", err)
	case <-time.After(500 * time.Millisecond):
	}
	close(session1.completeRelease)
	select {
	case err := <-shutdownDone:
		if err != nil {
			t.Fatalf("shutdown: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("shutdown tidak kembali sesudah semua persiapan selesai")
	}
	if session1.completed() != 1 {
		t.Errorf("broadcast basi ditutup %d kali, mau 1", session1.completed())
	}
	if _, done := session2.counts(); done != 1 {
		t.Errorf("broadcast run terakhir ditutup %d kali, mau 1", done)
	}
}

// Minor drain: completeSession basi dari handlePrepEvent (event
// generasi lama) terlacak WaitGroup yang sama, jadi drainPrep
// menunggunya walau goroutine persiapannya sendiri sudah selesai.
func TestDrainPrepMenungguCompleteSessionBasi(t *testing.T) {
	h := newHarness(t, testOptions())
	server := newRTMPServer(t)
	server.start()
	video := h.makeVideo("yt-drain-basi.mp4", 3, 440)
	streamID := h.makeYTStream("Sesi Drain Basi", video)
	session := &fakeYTSession{rtmpURL: server.url()}
	h.mgr.SetYouTubePreparer(&fakeYTPreparer{session: session})
	if err := h.mgr.Start(streamID, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(streamID, StatusLive, 15*time.Second)
	if err := h.mgr.Stop(streamID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := h.mgr.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	h.mgr.mu.Lock()
	sup := h.mgr.sups[streamID]
	h.mgr.mu.Unlock()
	if sup == nil {
		t.Fatal("supervisor tidak ditemukan")
	}
	// Loop supervisor sudah mati sesudah shutdown: panggil langsung
	// jalur event basi supaya deterministik.
	stale := &blockingCompleteSession{
		rtmpURL:         server.url(),
		completeEntered: make(chan struct{}, 1),
		completeRelease: make(chan struct{}),
	}
	sup.handlePrepEvent(prepEvent{generation: 9999, session: stale})
	<-stale.completeEntered
	drainDone := make(chan struct{})
	go func() {
		sup.drainPrep(10 * time.Second)
		close(drainDone)
	}()
	select {
	case <-drainDone:
		t.Fatal("drainPrep kembali selagi completeSession basi masih berjalan")
	case <-time.After(500 * time.Millisecond):
	}
	close(stale.completeRelease)
	select {
	case <-drainDone:
	case <-time.After(5 * time.Second):
		t.Fatal("drainPrep tidak kembali sesudah completeSession basi selesai")
	}
	if stale.completed() != 1 {
		t.Errorf("broadcast basi ditutup %d kali, mau 1", stale.completed())
	}
}
