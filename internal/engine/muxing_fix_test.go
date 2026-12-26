//go:build !windows

package engine

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// makeAudioCodec file audio tes codec tertentu + baris aset.
// durationDB false = duration_seconds NULL (durasi belum tersimpan,
// engine wajib ffprobe sendiri termasuk mode loop).
func (h *harness) makeAudioCodec(file string, dur float64, freq int,
	codec string, channels int, durationDB bool) int64 {
	h.t.Helper()
	rel := "assets/audio/" + file
	abs := filepath.Join(h.dataDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		h.t.Fatal(err)
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i",
		fmt.Sprintf("sine=frequency=%d:duration=%v", freq, dur),
		"-ac", strconv.Itoa(channels)}
	switch codec {
	case "mp3":
		args = append(args, "-c:a", "libmp3lame", "-b:a", "128k")
	case "wav":
		args = append(args, "-c:a", "pcm_s16le", "-ar", "44100")
	case "flac":
		args = append(args, "-c:a", "flac", "-ar", "22050")
	case "m4a":
		args = append(args, "-c:a", "aac", "-b:a", "128k", "-ar", "48000")
	default:
		h.t.Fatalf("codec tes tidak dikenal %q", codec)
	}
	args = append(args, abs)
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		h.t.Fatalf("buat audio %s: %v\n%s", file, err, out)
	}
	var durVal any
	if durationDB {
		durVal = dur
	}
	res, err := h.db.Exec(`INSERT INTO assets
		(kind, name, path, duration_seconds, audio_codec,
		 readiness, probe_status)
		VALUES ('audio', ?, ?, ?, ?, 'ready', 'selesai')`,
		file, rel, durVal, codec)
	if err != nil {
		h.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// segmentMeanVolumeDB energi rata-rata segmen [start,start+1.6)
// sesudah bandpass di frekuensi yang diharapkan: nada sine bersih
// di frekuensi itu lolos keras, noise/hilang/salah frekuensi jauh
// lebih pelan.
func segmentMeanVolumeDB(t *testing.T, file string, start float64, freq int) float64 {
	t.Helper()
	out, err := exec.Command("ffmpeg", "-hide_banner",
		"-ss", fmt.Sprintf("%.2f", start), "-t", "1.6", "-i", file,
		"-map", "0:a",
		"-af", fmt.Sprintf("bandpass=f=%d:w=60,volumedetect", freq),
		"-f", "null", "-").CombinedOutput()
	if err != nil {
		t.Fatalf("analisis segmen %.1f: %v\n%s", start, err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if i := strings.Index(line, "mean_volume:"); i >= 0 {
			fields := strings.Fields(line[i+len("mean_volume:"):])
			if len(fields) > 0 {
				if v, err := strconv.ParseFloat(fields[0], 64); err == nil {
					return v
				}
			}
		}
	}
	t.Fatalf("mean_volume tidak ditemukan segmen %.1f:\n%s", start, out)
	return 0
}

// M1: muxing campuran mp3+wav+flac+m4a (sample rate/channel beda)
// bunyi bersih tiap segmen di RTMP lokal: durasi ~total audio dan
// energi nada tiap segmen utuh, bukan noise/hilang seperti concat
// demuxer satu decoder.
func TestMuxingCampuranCodecBunyiBersih(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	video := h.makeVideo("loop-campuran.mp4", 2, 220)
	specs := []struct {
		file     string
		codec    string
		freq     int
		channels int
	}{
		{"campur-1.mp3", "mp3", 440, 1},
		{"campur-2.wav", "wav", 880, 2},
		{"campur-3.flac", "flac", 1320, 1},
		{"campur-4.m4a", "m4a", 1760, 2},
	}
	var audios []int64
	for _, sp := range specs {
		audios = append(audios,
			h.makeAudioCodec(sp.file, 2, sp.freq, sp.codec, sp.channels, true))
	}
	dest := h.makeDest("Lokal", srv.url(), "key-muxing-campuran-123456")
	_, stream := h.makeMuxing("Muxing Campuran", PlayTanpaLoop, dest,
		[]int64{video}, audios)
	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(stream, StatusLive, 10*time.Second)
	snap := h.waitStatus(stream, StatusStopped, 20*time.Second)
	if snap.RetryCount != 0 {
		t.Fatalf("muxing campuran tidak boleh retry: %+v", snap)
	}
	srv.waitExit(5 * time.Second)
	if d := srv.lastDuration(); d < 7.2 || d > 9.5 {
		t.Fatalf("durasi muxing campuran %.2f detik, mau ~8", d)
	}
	srv.mu.Lock()
	received := srv.files[len(srv.files)-1]
	srv.mu.Unlock()
	for i, sp := range specs {
		start := float64(i*2) + 0.2
		got := segmentMeanVolumeDB(t, received, start, sp.freq)
		// Sine bersih sesudah bandpass sekitar -24 dB; noise/
		// hilang/salah nada jauh di bawah -40 dB.
		if got < -38 {
			t.Errorf("segmen %s (%s %dHz) mean_volume %.1f dB, mau > -38 (bunyi bersih)",
				sp.file, sp.codec, sp.freq, got)
		}
	}
}

// M2: mode loop dengan durasi audio TIDAK tersimpan di DB: engine
// mem-probe durasi, satu siklus pendek selesai lalu supervisor
// memulai siklus berikutnya (PID baru, run sama, retry 0, media
// mengalir lagi) — bukan bisu selamanya status live.
func TestMuxingLoopSiklusBerikutnyaBukanBisu(t *testing.T) {
	opts := testOptions()
	opts.muxingCycleTargetSeconds = 3 // siklus = 2 putaran x 2 dtk
	h := newHarness(t, opts)
	srv := newRTMPServer(t)
	srv.start()
	// Listener RTMP tes satu koneksi: nyalakan lagi tiap publisher
	// siklus berikutnya menyambung.
	stopWatcher := make(chan struct{})
	defer close(stopWatcher)
	go func() {
		for {
			select {
			case <-stopWatcher:
				return
			case <-time.After(100 * time.Millisecond):
			}
			srv.mu.Lock()
			down := srv.cmd == nil
			srv.mu.Unlock()
			if down {
				srv.start()
			}
		}
	}()
	video := h.makeVideo("loop-siklus.mp4", 2, 220)
	a1 := h.makeAudioCodec("siklus-1.mp3", 2, 440, "mp3", 1, false)
	a2 := h.makeAudioCodec("siklus-2.wav", 2, 880, "wav", 2, false)
	dest := h.makeDest("Lokal", srv.url(), "key-muxing-siklus-123456")
	_, stream := h.makeMuxing("Muxing Siklus", PlayLoopUrut, dest,
		[]int64{video}, []int64{a1, a2})
	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatalf("start loop durasi kosong harus mem-probe, bukan gagal: %v", err)
	}
	snap := h.waitStatus(stream, StatusLive, 10*time.Second)
	firstPID := snap.PID
	runID := snap.RunID
	srv.waitBytes(40_000, 10*time.Second)
	bytesFirst := srv.totalBytes()
	// Siklus pertama 4 detik; sesudah itu PID harus berganti dan
	// live lagi dengan media baru mengalir.
	waitFor(t, "siklus berikutnya live PID baru", 25*time.Second, func() bool {
		s := h.snapshot(stream)
		return s.Status == StatusLive && s.PID != 0 && s.PID != firstPID
	})
	waitFor(t, "media siklus berikutnya mengalir", 15*time.Second, func() bool {
		return srv.totalBytes() > bytesFirst+20_000
	})
	snap = h.snapshot(stream)
	// Run harus sama. RetryCount boleh 1 bila publisher siklus
	// berikutnya datang sebelum listener tes bangun lagi
	// (connection refused lalu retry backoff) — itu retry
	// terkendali, bukan bisu.
	if snap.RunID != runID || snap.RetryCount > 1 {
		t.Fatalf("siklus berikutnya harus run sama: RunID=%d mau %d, RetryCount=%d",
			snap.RunID, runID, snap.RetryCount)
	}
	found := false
	for _, line := range snap.Log {
		if strings.Contains(line.Text, "siklus berikutnya") {
			found = true
		}
	}
	if !found {
		t.Errorf("log siklus berikutnya tidak ada: %+v", snap.Log)
	}
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
	if got := h.snapshot(stream); got.Status != StatusStopped {
		t.Fatalf("sesudah stop: %+v", got)
	}
	runs := h.runs(stream)
	if len(runs) != 1 {
		t.Fatalf("siklus loop harus satu run: %+v", runs)
	}
}

// Unit: batas pengulangan siklus + escape path filter.
func TestMuxingRepeatsDanEscapeFilterPath(t *testing.T) {
	cases := []struct {
		files    int
		dur      float64
		target   float64
		maxInst  int
		wantReps int
	}{
		{1, 180, 24 * 3600, 256, 256},  // dibatasi instance
		{10, 1800, 24 * 3600, 256, 25}, // dibatasi instance
		{2, 4, 3, 256, 1},              // target sudah tercapai
		{2, 2, 3, 256, 2},              // kejar target
		{300, 3600, 24 * 3600, 256, 1}, // daftar besar: 1 putaran
		{1, 0, 24 * 3600, 256, 1},      // durasi tak diketahui: 1 putaran, siklus diulang supervisor
		{0, 10, 24 * 3600, 256, 1},     // kosong aman
	}
	for _, tc := range cases {
		if got := muxingRepeats(tc.files, tc.dur, tc.target, tc.maxInst); got != tc.wantReps {
			t.Errorf("muxingRepeats(%d,%v,%v,%d)=%d mau %d",
				tc.files, tc.dur, tc.target, tc.maxInst, got, tc.wantReps)
		}
	}
	// Escape dua lapis: kutip/spasi/kurung/titik-koma/titik-dua/
	// backslash/koma/sama-dengan semua ter-escape di hasil akhir.
	got := escapeFilterPath(`C:\data\we'ird [x];y:z,a=b.mp3`)
	for _, want := range []string{`\\`, `\'`, `\ `, `\[`, `\]`, `\;`, `\:`, `\,`, `\=`} {
		if !strings.Contains(got, want) {
			t.Errorf("escapeFilterPath %q tidak memuat %q", got, want)
		}
	}
	f := muxingAudioFilter([]string{"/a/b.mp3", "/a/c.wav"}, 2)
	if !strings.Contains(f, "concat=n=4:v=0:a=1[aout]") ||
		strings.Count(f, "amovie=") != 4 {
		t.Errorf("filter muxing salah: %s", f)
	}
}
