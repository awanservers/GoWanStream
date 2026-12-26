//go:build !windows

package engine

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// makeAudio file audio tes (sine mp3) + baris aset audio.
func (h *harness) makeAudio(file string, dur float64, freq int) int64 {
	h.t.Helper()
	rel := "assets/audio/" + file
	abs := filepath.Join(h.dataDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		h.t.Fatal(err)
	}
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=%d:duration=%v", freq, dur),
		"-c:a", "libmp3lame", "-b:a", "128k", abs)
	if out, err := cmd.CombinedOutput(); err != nil {
		h.t.Fatalf("buat audio tes: %v\n%s", err, out)
	}
	res, err := h.db.Exec(`INSERT INTO assets
		(kind, name, path, duration_seconds, audio_codec,
		 readiness, probe_status)
		VALUES ('audio', ?, ?, ?, 'mp3', 'ready', 'selesai')`,
		file, rel, dur)
	if err != nil {
		h.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// makeMuxing Muxing Playlist + stream mode putar tertentu.
func (h *harness) makeMuxing(name, playMode string, destID int64,
	videoIDs, audioIDs []int64) (playlistID, streamID int64) {
	h.t.Helper()
	res, err := h.db.Exec(`INSERT INTO playlists (name, kind)
		VALUES (?, 'muxing')`, name)
	if err != nil {
		h.t.Fatal(err)
	}
	playlistID, _ = res.LastInsertId()
	for i, id := range videoIDs {
		if _, err := h.db.Exec(`INSERT INTO playlist_items
			(playlist_id, asset_id, side, position) VALUES (?, ?, 'video', ?)`,
			playlistID, id, i+1); err != nil {
			h.t.Fatal(err)
		}
	}
	for i, id := range audioIDs {
		if _, err := h.db.Exec(`INSERT INTO playlist_items
			(playlist_id, asset_id, side, position) VALUES (?, ?, 'audio', ?)`,
			playlistID, id, i+1); err != nil {
			h.t.Fatal(err)
		}
	}
	loop := 1
	if playMode == PlayTanpaLoop {
		loop = 0
	}
	res, err = h.db.Exec(`INSERT INTO streams
		(name, playlist_id, destination_id, loop, play_mode)
		VALUES (?, ?, ?, ?, ?)`, name, playlistID, destID, loop, playMode)
	if err != nil {
		h.t.Fatal(err)
	}
	streamID, _ = res.LastInsertId()
	return playlistID, streamID
}

// Muxing Tanpa Loop: video 2 detik berputar, dua audio 2+2 detik
// berurutan; live selesai sendiri saat audio habis (~4 detik),
// media utuh diterima RTMP lokal, tanpa retry, key tidak bocor.
func TestMuxingTanpaLoopSelesaiSaatAudioHabis(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	video := h.makeVideo("loop-pendek.mp4", 2, 220)
	a1 := h.makeAudio("lagu-1.mp3", 2, 440)
	a2 := h.makeAudio("lagu-2.mp3", 2, 880)
	key := "key-muxing-rahasia-123456"
	dest := h.makeDest("Lokal", srv.url(), key)
	_, stream := h.makeMuxing("Muxing Sekali", PlayTanpaLoop, dest,
		[]int64{video}, []int64{a1, a2})

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusLive, 10*time.Second)
	if fmt.Sprint(snap.PlayOrder) != "[lagu-1.mp3 lagu-2.mp3]" {
		t.Fatalf("PlayOrder muxing = %v", snap.PlayOrder)
	}
	srv.waitBytes(40_000, 10*time.Second)
	snap = h.waitStatus(stream, StatusStopped, 15*time.Second)
	if snap.RetryCount != 0 {
		t.Fatalf("muxing selesai alami tidak boleh retry: %+v", snap)
	}
	assertLogNoKey(t, snap, key)
	runs := h.runs(stream)
	if len(runs) != 1 || runs[0].Result.String != "selesai" ||
		strings.Contains(runs[0].Error, key) {
		t.Fatalf("run muxing: %+v", runs)
	}
	waitFor(t, "file hasil RTMP muxing", 5*time.Second, func() bool {
		return srv.totalBytes() > 40_000
	})
	srv.stop()
	if d := srv.lastDuration(); d < 3.2 || d > 5.5 {
		t.Fatalf("durasi muxing diterima %.2f detik, mau ~4 (total audio)", d)
	}
}

// Muxing Loop/Urut: audio 2 detik habis tapi live terus (audio
// loop lagi), stop bersih tanpa proses yatim, key tidak bocor.
func TestMuxingLoopMelewatiAkhirAudioStopBersih(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	video := h.makeVideo("loop-pendek.mp4", 2, 220)
	a1 := h.makeAudio("lagu-1.mp3", 2, 440)
	key := "key-muxing-loop-123456"
	dest := h.makeDest("Lokal", srv.url(), key)
	_, stream := h.makeMuxing("Muxing Loop", PlayLoopUrut, dest,
		[]int64{video}, []int64{a1})

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusLive, 10*time.Second)
	pid := snap.PID
	waitFor(t, "out_time melewati akhir audio (loop)", 15*time.Second, func() bool {
		return h.snapshot(stream).OutTime > 3500*time.Millisecond
	})
	srv.waitBytes(60_000, 5*time.Second)
	assertLogNoKey(t, h.snapshot(stream), key)
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
	if pidAlive(pid) {
		t.Fatalf("proses ffmpeg muxing %d masih hidup sesudah stop", pid)
	}
	if got := h.snapshot(stream); got.Status != StatusStopped || got.PID != 0 {
		t.Fatalf("snapshot sesudah stop muxing: %+v", got)
	}
}

// Muxing Loop/Acak mengacak urutan audio saat start (shuffle
// deterministik dibalik), video tetap.
func TestMuxingAcakMengacakAudio(t *testing.T) {
	opts := testOptions()
	opts.Shuffle = func(n int, swap func(i, j int)) {
		for i, j := 0, n-1; i < j; i, j = i+1, j-1 {
			swap(i, j)
		}
	}
	h := newHarness(t, opts)
	srv := newRTMPServer(t)
	srv.start()
	video := h.makeVideo("loop-pendek.mp4", 2, 220)
	var audios []int64
	for i := 0; i < 3; i++ {
		audios = append(audios, h.makeAudio(
			fmt.Sprintf("acak-%d.mp3", i), 2, 440+i*110))
	}
	dest := h.makeDest("Lokal", srv.url(), "key-muxing-acak-123456")
	_, stream := h.makeMuxing("Muxing Acak", PlayLoopAcak, dest,
		[]int64{video}, audios)
	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusLive, 10*time.Second)
	want := "[acak-2.mp3 acak-1.mp3 acak-0.mp3]"
	if fmt.Sprint(snap.PlayOrder) != want {
		t.Fatalf("urutan audio acak %v, mau %s", snap.PlayOrder, want)
	}
	srv.waitBytes(30_000, 10*time.Second)
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
}

// Start berikutnya membaca isi playlist terkini (snapshot saat
// start): audio diganti di DB, start baru memakai yang baru.
func TestMuxingStartBerikutnyaBacaIsiTerkini(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	video := h.makeVideo("loop-pendek.mp4", 2, 220)
	a1 := h.makeAudio("lama.mp3", 2, 440)
	a2 := h.makeAudio("baru.mp3", 2, 880)
	dest := h.makeDest("Lokal", srv.url(), "key-muxing-snapshot-123456")
	playlist, stream := h.makeMuxing("Muxing Snapshot", PlayLoopUrut, dest,
		[]int64{video}, []int64{a1})
	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(stream, StatusLive, 10*time.Second)
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
	srv.waitExit(5 * time.Second)
	srv.start()
	if _, err := h.db.Exec(`UPDATE playlist_items SET asset_id = ?
		WHERE playlist_id = ? AND side = 'audio'`, a2, playlist); err != nil {
		t.Fatal(err)
	}
	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusLive, 10*time.Second)
	if fmt.Sprint(snap.PlayOrder) != "[baru.mp3]" {
		t.Fatalf("start baru harus baca isi terkini: %v", snap.PlayOrder)
	}
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
}

// Argumen ffmpeg muxing: video concat demuxer loop, audio concat
// FILTER per file (amovie + normalisasi), tanpa -shortest dan
// tanpa concat demuxer audio; -t membatasi satu siklus (tanpa loop
// = total audio, loop = total x pengulangan siklus).
func TestMuxingArgumenFFmpegTanpaShortest(t *testing.T) {
	dir := t.TempDir()
	video := filepath.Join(dir, "v.mp4")
	audio := filepath.Join(dir, "a.mp3")
	for _, f := range []string{video, audio} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sup := &supervisor{mgr: &Manager{}}
	for _, tc := range []struct {
		mode string
		loop bool
	}{
		{PlayLoopUrut, true},
		{PlayTanpaLoop, false},
	} {
		cfg := &runConfig{
			files: []string{video}, audioFiles: []string{audio},
			isMuxing: true, playMode: tc.mode, loop: tc.loop,
			audioDuration: 4.5, fullURL: "rtmp://127.0.0.1/live/key",
		}
		cmd, _, concatPaths, err := sup.buildCmd(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer removeFiles(concatPaths)
		joined := strings.Join(cmd.Args, " ")
		if strings.Contains(joined, "-shortest") {
			t.Errorf("mode %s memakai -shortest: %s", tc.mode, joined)
		}
		for _, mau := range []string{
			"-stream_loop -1", "-map 0:v:0", "-map [aout]",
			"-c:v copy", "-c:a aac", "-filter_complex",
			"amovie=", "aresample=48000", "concat=n=",
		} {
			if !strings.Contains(joined, mau) {
				t.Errorf("mode %s argumen tidak memuat %q: %s", tc.mode, mau, joined)
			}
		}
		if n := strings.Count(joined, "-stream_loop"); n != 1 {
			t.Errorf("mode %s stream_loop harus tepat 1 (video): %s", tc.mode, joined)
		}
		if n := strings.Count(joined, "-f concat"); n != 1 {
			t.Errorf("mode %s concat demuxer harus tepat 1 (video saja): %s", tc.mode, joined)
		}
		if tc.loop {
			// 1 file 4,5 dtk: pengulangan dibatasi 256 instance,
			// siklus = 256 x 4,5 = 1152 dtk, lalu supervisor
			// memulai siklus berikutnya.
			if !strings.Contains(joined, "-t 1152.000") ||
				!strings.Contains(joined, "concat=n=256:") {
				t.Errorf("mode loop harus -t satu siklus penuh: %s", joined)
			}
		}
		if !tc.loop && !strings.Contains(joined, "-t 4.500") {
			t.Errorf("tanpa loop harus -t total audio: %s", joined)
		}
	}
}
