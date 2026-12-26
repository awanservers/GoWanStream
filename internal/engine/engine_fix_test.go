//go:build !windows

package engine

// Tes regresi fixer Task 6: mayor reviewer (restart membekukan
// manager, tujuan dobel URL+key sama), watchdog progress stall,
// pembangunan perintah ffmpeg (Windows), dan minor snapshot basi.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// writeStubFFmpeg menulis skrip shell pengganti ffmpeg untuk tes
// yang butuh perilaku proses deterministik (bandel, frame macet)
// yang tidak bisa dipaksa dari ffmpeg asli. Engine meluncurkannya
// lewat Options.FFmpegPath; argumen ffmpeg diabaikan skrip.
func writeStubFFmpeg(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ffmpeg-stub.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// stubBandel: frame progress maju terus di stdout, tapi mengabaikan
// "q" stdin dan SIGTERM — hanya SIGKILL yang membunuhnya. Stop/
// restart stream ini memakan StopGrace+TermGrace penuh.
const stubBandel = `
trap '' TERM
i=0
while true; do
  i=$((i+1))
  printf 'frame=%s\nbitrate=500kbits/s\nout_time_us=%s\nprogress=continue\n' "$i" "$((i*200000))"
  sleep 0.2
done
`

// Mayor 2: restart stream A yang ffmpeg-nya bandel (kill memakan
// grace penuh) tidak boleh membekukan Snapshot/Start stream lain,
// dan klaim tujuan A tetap berlaku selama restart berjalan.
func TestRestartBandelTidakMembekukanManager(t *testing.T) {
	opts := testOptions()
	opts.FFmpegPath = writeStubFFmpeg(t, stubBandel)
	opts.StopGrace = 1500 * time.Millisecond
	opts.TermGrace = 1500 * time.Millisecond
	opts.StartTimeout = 30 * time.Second
	h := newHarness(t, opts)
	asset := h.makeVideo("bandel.mp4", 4, 440)
	destA := h.makeDest("Tujuan A", "rtmp://127.0.0.1:19351/live", "key-bandel-a-123456")
	destB := h.makeDest("Tujuan B", "rtmp://127.0.0.1:19352/live", "key-bandel-b-123456")
	a := h.makeStreamAsset("Stream A", asset, destA, true)
	b := h.makeStreamAsset("Stream B", asset, destB, true)
	c := h.makeStreamAsset("Stream C", asset, destA, true)

	if err := h.mgr.Start(a, OwnerManual); err != nil {
		t.Fatal(err)
	}
	var pidA int
	waitFor(t, "proses A jalan", 5*time.Second, func() bool {
		pidA = h.snapshot(a).PID
		return pidA != 0
	})

	restartErr := make(chan error, 1)
	go func() { restartErr <- h.mgr.Restart(a, OwnerManual) }()
	// Beri restart waktu masuk killProc (grace 1,5+1,5 dtk).
	time.Sleep(300 * time.Millisecond)

	const batas = 1200 * time.Millisecond
	mulai := time.Now()
	_ = h.snapshot(b)
	if d := time.Since(mulai); d > batas {
		t.Errorf("Snapshot stream B menunggu restart A selama %s (batas %s)", d, batas)
	}
	mulai = time.Now()
	if err := h.mgr.Start(b, OwnerManual); err != nil {
		t.Errorf("Start stream B saat restart A: %v", err)
	}
	if d := time.Since(mulai); d > batas {
		t.Errorf("Start stream B menunggu restart A selama %s (batas %s)", d, batas)
	}
	// Klaim tujuan A tidak boleh lepas selama restart: C tujuan sama
	// ditolak sibuk, dan penolakan itu sendiri tidak menunggu.
	mulai = time.Now()
	if err := h.mgr.Start(c, OwnerManual); !errors.Is(err, ErrDestinationBusy) {
		t.Errorf("Start C tujuan sama saat restart A: err=%v, mau ErrDestinationBusy", err)
	}
	if d := time.Since(mulai); d > batas {
		t.Errorf("Penolakan C menunggu restart A selama %s (batas %s)", d, batas)
	}

	select {
	case err := <-restartErr:
		if err != nil {
			t.Fatalf("restart A: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("restart A tidak selesai")
	}
	snap := h.waitStatus(a, StatusLive, 5*time.Second)
	if snap.PID == 0 || snap.PID == pidA {
		t.Fatalf("PID A sesudah restart: %d (sebelum %d)", snap.PID, pidA)
	}
	// Stop A+B paralel (masing-masing memakan grace penuh).
	var wg sync.WaitGroup
	for _, id := range []int64{a, b} {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			_ = h.mgr.Stop(id)
		}(id)
	}
	wg.Wait()
}

// Balapan start banyak goroutine ke tujuan yang sama (dua stream):
// tepat satu yang sukses, sisanya ditolak sibuk/sudah jalan.
func TestBalapanStartTujuanSamaTepatSatu(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t) // mati: pemenang retrying tetap memegang klaim
	asset := h.makeVideo("balapan.mp4", 4, 440)
	dest := h.makeDest("Bersama", srv.url(), "key-balapan-123456")
	a := h.makeStreamAsset("Stream A", asset, dest, true)
	b := h.makeStreamAsset("Stream B", asset, dest, true)

	const n = 12
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := a
			if i%2 == 1 {
				id = b
			}
			errs[i] = h.mgr.Start(id, OwnerManual)
		}(i)
	}
	wg.Wait()
	sukses := 0
	for i, err := range errs {
		if err == nil {
			sukses++
			continue
		}
		if !errors.Is(err, ErrDestinationBusy) && !errors.Is(err, ErrAlreadyActive) {
			t.Errorf("start balapan %d: err tak terduga %v", i, err)
		}
	}
	if sukses != 1 {
		t.Fatalf("start balapan tujuan sama: %d sukses, mau tepat 1", sukses)
	}
	_ = h.mgr.Stop(a)
	_ = h.mgr.Stop(b)
}

// Mayor 3: dua baris tujuan berbeda dengan URL+key sama persis
// adalah tujuan efektif yang sama — stream kedua ditolak sibuk,
// termasuk varian URL yang ternormalisasi sama (slash ekor).
func TestTujuanDobelURLKeySamaDitolak(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	asset := h.makeVideo("dobel.mp4", 6, 440)
	key := "key-dobel-123456"
	dest1 := h.makeDest("YouTube 1", srv.url(), key)
	dest2 := h.makeDest("YouTube 2", srv.url(), key)
	dest3 := h.makeDest("YouTube 3", srv.url()+"/", key)
	a := h.makeStreamAsset("Stream A", asset, dest1, true)
	b := h.makeStreamAsset("Stream B", asset, dest2, true)
	c := h.makeStreamAsset("Stream C", asset, dest3, true)

	if err := h.mgr.Start(a, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(a, StatusLive, 10*time.Second)
	if err := h.mgr.Start(b, OwnerManual); !errors.Is(err, ErrDestinationBusy) {
		t.Fatalf("B baris tujuan dobel URL+key sama: err=%v, mau ErrDestinationBusy", err)
	}
	if err := h.mgr.Start(c, OwnerManual); !errors.Is(err, ErrDestinationBusy) {
		t.Fatalf("C varian slash ekor URL+key sama: err=%v, mau ErrDestinationBusy", err)
	}
	if got := h.snapshot(b); got.Status != StatusStopped || got.PID != 0 {
		t.Fatalf("B ikut jalan padahal ditolak: %+v", got)
	}
	if err := h.mgr.Stop(a); err != nil {
		t.Fatal(err)
	}
}

// Mayor 3 sisi boleh: URL sama key beda = channel beda, boleh
// bersamaan. Key sama URL beda = server beda, boleh bersamaan.
func TestTujuanURLSamaKeyBedaDanKeySamaURLBedaBoleh(t *testing.T) {
	h := newHarness(t, testOptions())
	asset := h.makeVideo("boleh.mp4", 4, 440)
	// URL mati (tidak ada server): stream retrying tetap memegang
	// klaim, cukup untuk membuktikan start diterima.
	urlMati1 := "rtmp://127.0.0.1:19361/live"
	urlMati2 := "rtmp://127.0.0.1:19362/live"
	destA := h.makeDest("Channel 1", urlMati1, "key-channel-1-123456")
	destB := h.makeDest("Channel 2", urlMati1, "key-channel-2-123456")
	destC := h.makeDest("Server Lain", urlMati2, "key-channel-1-123456")
	a := h.makeStreamAsset("Stream A", asset, destA, true)
	b := h.makeStreamAsset("Stream B", asset, destB, true)
	c := h.makeStreamAsset("Stream C", asset, destC, true)

	if err := h.mgr.Start(a, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(a, StatusRetrying, 10*time.Second)
	if err := h.mgr.Start(b, OwnerManual); err != nil {
		t.Fatalf("B URL sama key beda ditolak: %v", err)
	}
	if err := h.mgr.Start(c, OwnerManual); err != nil {
		t.Fatalf("C key sama URL beda ditolak: %v", err)
	}
	for _, id := range []int64{a, b, c} {
		if err := h.mgr.Stop(id); err != nil {
			t.Fatal(err)
		}
	}
}

// Minor: snapshot stream stopped mengikuti edit nama/tujuan di DB,
// stream terhapus tidak mengembalikan snapshot lama, dan
// bitrate/frame/LastError tidak basi sesudah stop.
func TestSnapshotSegarSesudahEditHapusDanStop(t *testing.T) {
	opts := testOptions()
	opts.MaxRetries = -1 // gagal langsung, untuk LastError
	h := newHarness(t, opts)
	srv := newRTMPServer(t)
	srv.start()
	asset := h.makeVideo("segar.mp4", 6, 440)
	dest1 := h.makeDest("Tujuan Lama", srv.url(), "key-segar-123456")
	dest2 := h.makeDest("Tujuan Baru", "rtmp://127.0.0.1:19371/live", "key-segar-2-123456")
	stream := h.makeStreamAsset("Nama Lama", asset, dest1, true)

	// Supervisor lahir lewat snapshot, lalu stream diedit saat stopped.
	_ = h.snapshot(stream)
	if _, err := h.db.Exec(`UPDATE streams SET name = 'Nama Baru',
		destination_id = ? WHERE id = ?`, dest2, stream); err != nil {
		t.Fatal(err)
	}
	snap := h.snapshot(stream)
	if snap.Name != "Nama Baru" || snap.DestinationID != dest2 {
		t.Errorf("snapshot basi sesudah edit: nama=%q dest=%d, mau Nama Baru/%d",
			snap.Name, snap.DestinationID, dest2)
	}

	// Stream terhapus: snapshot lama tidak boleh dikembalikan.
	if _, err := h.db.Exec(`DELETE FROM streams WHERE id = ?`, stream); err != nil {
		t.Fatal(err)
	}
	if _, err := h.mgr.Snapshot(stream); !errors.Is(err, ErrNotFound) {
		t.Errorf("snapshot stream terhapus: err=%v, mau ErrNotFound", err)
	}

	// Bitrate/frame bersih sesudah stop dari live.
	live := h.makeStreamAsset("Stream Live", asset, dest1, true)
	if err := h.mgr.Start(live, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(live, StatusLive, 10*time.Second)
	waitFor(t, "bitrate terisi", 5*time.Second, func() bool {
		return h.snapshot(live).BitrateKbps > 0
	})
	if err := h.mgr.Stop(live); err != nil {
		t.Fatal(err)
	}
	snap = h.snapshot(live)
	if snap.BitrateKbps != 0 || snap.Frame != 0 || snap.OutTime != 0 {
		t.Errorf("angka progress basi sesudah stop: bitrate=%v frame=%d out=%s",
			snap.BitrateKbps, snap.Frame, snap.OutTime)
	}
	if snap.LastError != "" {
		t.Errorf("LastError basi sesudah stop bersih: %q", snap.LastError)
	}

	// LastError gagal dibersihkan saat stop mengakui failed.
	gagal := h.makeStreamAsset("Stream Gagal", asset, dest2, true)
	if err := h.mgr.Start(gagal, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap = h.waitStatus(gagal, StatusFailed, 15*time.Second)
	if snap.LastError == "" || strings.Contains(snap.LastError, "key-segar") {
		t.Fatalf("LastError failed: %q", snap.LastError)
	}
	if err := h.mgr.Stop(gagal); err != nil {
		t.Fatal(err)
	}
	if snap = h.snapshot(gagal); snap.Status != StatusStopped || snap.LastError != "" {
		t.Errorf("sesudah stop mengakui failed: status=%s LastError=%q",
			snap.Status, snap.LastError)
	}
}

// stubMaju: frame progress maju terus, mati normal kena SIGTERM.
const stubMaju = `
i=0
while true; do
  i=$((i+1))
  printf 'frame=%s\nbitrate=500kbits/s\nout_time_us=%s\nprogress=continue\n' "$i" "$((i*200000))"
  sleep 0.2
done
`

// Mayor 1: perintah ffmpeg tidak boleh memakai ExtraFiles/fd 3
// (tidak didukung Windows, EWINDOWS): -progress harus ke stdout
// (pipe:1 + cmd.Stdout), stderr tetap pipe sendiri yang dikuras.
func TestPerintahFFmpegProgressStdoutTanpaExtraFiles(t *testing.T) {
	s := &supervisor{mgr: &Manager{opts: testOptions().withDefaults()}}
	cfgs := []*runConfig{
		{files: []string{"/tmp/video.mp4"}, loop: true,
			fullURL: "rtmp://127.0.0.1/live/key-123456"},
		{isPlaylist: true, files: []string{"/tmp/a.mp4", "/tmp/b.mp4"}, loop: true,
			fullURL: "rtmp://127.0.0.1/live/key-123456"},
	}
	for i, cfg := range cfgs {
		cmd, pipes, concatPath, err := s.buildCmd(cfg)
		if err != nil {
			t.Fatal(err)
		}
		args := strings.Join(cmd.Args, " ")
		if !strings.Contains(args, "-progress pipe:1") {
			t.Errorf("cfg %d: argumen tanpa '-progress pipe:1': %s", i, args)
		}
		if strings.Contains(args, "pipe:3") {
			t.Errorf("cfg %d: argumen masih pipe:3 (mati di Windows): %s", i, args)
		}
		if len(cmd.ExtraFiles) != 0 {
			t.Errorf("cfg %d: ExtraFiles terisi %d file (EWINDOWS di Windows)",
				i, len(cmd.ExtraFiles))
		}
		if cmd.Stdout == nil {
			t.Errorf("cfg %d: cmd.Stdout kosong, progress tidak terbaca", i)
		}
		if cmd.Stderr == nil {
			t.Errorf("cfg %d: cmd.Stderr kosong, stderr tidak dikuras", i)
		}
		if f, ok := cmd.Stdout.(*os.File); ok {
			f.Close()
		}
		if f, ok := cmd.Stderr.(*os.File); ok {
			f.Close()
		}
		pipes.closeAll()
		removeFiles(concatPath)
	}
}

// Watchdog stall: sesudah live, frame berhenti maju melewati batas
// inject = percobaan gagal, di-retry backoff, lalu pulih live pada
// percobaan berikutnya (stub: panggilan pertama macet sesudah
// ~1 dtk, panggilan berikutnya maju terus). Stop manual sesudahnya
// menang: tidak bangkit lagi.
func TestWatchdogProgressStallRetryLaluPulih(t *testing.T) {
	dir := t.TempDir()
	countFile := filepath.Join(dir, "panggilan")
	stub := writeStubFFmpeg(t, `
count_file="`+countFile+`"
n=0
[ -f "$count_file" ] && n=$(cat "$count_file")
n=$((n+1))
echo "$n" > "$count_file"
i=0
while true; do
  if [ "$n" -eq 1 ] && [ "$i" -ge 5 ]; then
    printf 'frame=5\nbitrate=500kbits/s\nout_time_us=1000000\nprogress=continue\n'
  else
    i=$((i+1))
    printf 'frame=%s\nbitrate=500kbits/s\nout_time_us=%s\nprogress=continue\n' "$i" "$((i*200000))"
  fi
  sleep 0.2
done
`)
	opts := testOptions()
	opts.FFmpegPath = stub
	opts.ProgressStallTimeout = 900 * time.Millisecond
	opts.Backoff = []time.Duration{200 * time.Millisecond}
	opts.MaxRetries = 3
	opts.StopGrace = 400 * time.Millisecond
	opts.TermGrace = 400 * time.Millisecond
	opts.StartTimeout = 10 * time.Second
	h := newHarness(t, opts)
	asset := h.makeVideo("stall.mp4", 4, 440)
	key := "key-stall-123456"
	dest := h.makeDest("Tujuan Stall", "rtmp://127.0.0.1:19381/live", key)
	stream := h.makeStreamAsset("Stream Stall", asset, dest, true)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(stream, StatusLive, 10*time.Second)
	var snap Snapshot
	waitFor(t, "watchdog stall memicu retry", 10*time.Second, func() bool {
		snap = h.snapshot(stream)
		return snap.RetryCount >= 1 &&
			strings.Contains(snap.LastError, "berhenti mengalir")
	})
	assertLogNoKey(t, snap, key)
	// Pulih: percobaan retry live lagi, masih run yang sama.
	snap = h.waitStatus(stream, StatusLive, 10*time.Second)
	runs := h.runs(stream)
	if len(runs) != 1 || runs[0].Result.Valid {
		t.Fatalf("runs stall: %+v, mau 1 run masih terbuka", runs)
	}
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond)
	if snap = h.snapshot(stream); snap.Status != StatusStopped || snap.PID != 0 {
		t.Fatalf("stream bangkit sesudah stop manual: %+v", snap)
	}
}

// Watchdog tidak membunuh stream sehat: frame maju terus melewati
// beberapa kali batas stall tetap live tanpa retry.
func TestWatchdogTidakMembunuhStreamSehat(t *testing.T) {
	opts := testOptions()
	opts.FFmpegPath = writeStubFFmpeg(t, stubMaju)
	opts.ProgressStallTimeout = 700 * time.Millisecond
	opts.StopGrace = 400 * time.Millisecond
	opts.TermGrace = 400 * time.Millisecond
	h := newHarness(t, opts)
	asset := h.makeVideo("sehat.mp4", 4, 440)
	dest := h.makeDest("Tujuan Sehat", "rtmp://127.0.0.1:19382/live", "key-sehat-123456")
	stream := h.makeStreamAsset("Stream Sehat", asset, dest, true)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(stream, StatusLive, 10*time.Second)
	time.Sleep(2200 * time.Millisecond)
	snap := h.snapshot(stream)
	if snap.Status != StatusLive || snap.RetryCount != 0 {
		t.Fatalf("stream sehat kena watchdog: status=%s retry=%d err=%q",
			snap.Status, snap.RetryCount, snap.LastError)
	}
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
}

// Klaim tidak bocor/rusak oleh operasi yang ditolak: start dobel
// stream yang sama ditolak tapi klaimnya tetap berlaku untuk
// stream lain; restart pindah tujuan melepas klaim tujuan lama.
func TestKlaimSesudahStartDobelDanRestartPindahTujuan(t *testing.T) {
	h := newHarness(t, testOptions())
	asset := h.makeVideo("klaim.mp4", 4, 440)
	dest1 := h.makeDest("Tujuan 1", "rtmp://127.0.0.1:19391/live", "key-klaim-1-123456")
	dest2 := h.makeDest("Tujuan 2", "rtmp://127.0.0.1:19392/live", "key-klaim-2-123456")
	a := h.makeStreamAsset("Stream A", asset, dest1, true)
	b := h.makeStreamAsset("Stream B", asset, dest1, true)

	if err := h.mgr.Start(a, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(a, StatusRetrying, 10*time.Second)
	if err := h.mgr.Start(a, OwnerManual); !errors.Is(err, ErrAlreadyActive) {
		t.Fatalf("start dobel A: err=%v, mau ErrAlreadyActive", err)
	}
	if err := h.mgr.Start(b, OwnerManual); !errors.Is(err, ErrDestinationBusy) {
		t.Fatalf("B sesudah start dobel A ditolak: err=%v, mau ErrDestinationBusy (klaim A rusak)", err)
	}

	// A pindah ke tujuan 2 lalu restart: klaim tujuan 1 lepas.
	if _, err := h.db.Exec(`UPDATE streams SET destination_id = ? WHERE id = ?`,
		dest2, a); err != nil {
		t.Fatal(err)
	}
	if err := h.mgr.Restart(a, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(a, StatusRetrying, 10*time.Second)
	if err := h.mgr.Start(b, OwnerManual); err != nil {
		t.Fatalf("B ke tujuan lama sesudah A restart pindah: %v (klaim lama bocor)", err)
	}
	for _, id := range []int64{a, b} {
		if err := h.mgr.Stop(id); err != nil {
			t.Fatal(err)
		}
	}
}

// Residual re-reviewer ronde 2: port nol-depan (:01935, :0443,
// :01936) diterima ValidateRTMP dan menunjuk port efektif yang
// sama, jadi identitas tujuannya harus sama dengan bentuk
// kanoniknya — kalau tidak, dua baris tujuan efektif sama + key
// sama bisa live bersamaan. Port bawaan hanya dibuang untuk
// skemanya sendiri (rtmp 1935, rtmps 443).
func TestIdentitasTujuanPortNolDepan(t *testing.T) {
	key := "key-nol-depan-123456"
	sama := [][2]string{
		{"rtmp://example.com:01935/live", "rtmp://example.com/live"},
		{"rtmp://example.com:0001935/live", "rtmp://example.com:1935/live"},
		{"rtmps://example.com:0443/live", "rtmps://example.com/live"},
		{"rtmps://example.com:000443/live", "rtmps://example.com:443/live"},
		{"rtmp://example.com:01936/live", "rtmp://example.com:1936/live"},
		{"rtmp://[::1]:01935/live", "rtmp://[::1]/live"},
		{"rtmps://[::1]:0443/live", "rtmps://[::1]/live"},
		{"rtmp://[::1]:01936/live", "rtmp://[::1]:1936/live"},
		// Perilaku lama yang tidak boleh berubah: slash ekor dan
		// huruf skema/host tidak membedakan identitas.
		{"RTMP://EXAMPLE.COM:01935/live//", "rtmp://example.com/live"},
		{"rtmp://[::ABCD]:01936/live/", "rtmp://[::abcd]:1936/live"},
		// Port bukan bawaan skema tetap dipertahankan (kanonik).
		{"rtmp://example.com:0443/live", "rtmp://example.com:443/live"},
		{"rtmps://example.com:01935/live", "rtmps://example.com:1935/live"},
	}
	for _, p := range sama {
		if a, b := destinationIdentity(p[0], key), destinationIdentity(p[1], key); a != b {
			t.Errorf("identitas %q != %q, mau sama (tujuan efektif sama)", p[0], p[1])
		}
	}
	beda := [][2]string{
		{"rtmp://example.com:0443/live", "rtmp://example.com/live"},
		{"rtmps://example.com:01935/live", "rtmps://example.com/live"},
		{"rtmp://example.com:01936/live", "rtmp://example.com:1937/live"},
		{"rtmp://example.com/live", "rtmps://example.com/live"},
		{"rtmp://example.com/live", "rtmp://lain.example.com/live"},
	}
	for _, p := range beda {
		if a, b := destinationIdentity(p[0], key), destinationIdentity(p[1], key); a == b {
			t.Errorf("identitas %q == %q, mau beda", p[0], p[1])
		}
	}
	// URL sama key beda = channel beda, identitas beda.
	if destinationIdentity("rtmp://example.com:01935/live", key) ==
		destinationIdentity("rtmp://example.com/live", "key-lain-123456") {
		t.Error("URL sama key beda menghasilkan identitas sama, mau beda")
	}
}

// Residual re-reviewer ronde 2 (e2e): dua baris tujuan yang hanya
// beda nol depan port + key sama adalah tujuan efektif sama —
// stream kedua ditolak ErrDestinationBusy, tidak ikut jalan.
func TestTujuanDobelPortNolDepanDitolak(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	asset := h.makeVideo("noldepan.mp4", 6, 440)
	key := "key-nol-depan-123456"
	urlNolDepan := strings.Replace(srv.url(), "127.0.0.1:", "127.0.0.1:0", 1)
	dest1 := h.makeDest("YouTube 1", srv.url(), key)
	dest2 := h.makeDest("YouTube 2", urlNolDepan, key)
	a := h.makeStreamAsset("Stream A", asset, dest1, true)
	b := h.makeStreamAsset("Stream B", asset, dest2, true)

	if err := h.mgr.Start(a, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(a, StatusLive, 10*time.Second)
	errB := h.mgr.Start(b, OwnerManual)
	snapB := h.snapshot(b)
	// Bersihkan dulu apa pun hasilnya (di kode lama B ikut jalan),
	// baru nilai, supaya tidak ada proses tertinggal saat gagal.
	_ = h.mgr.Stop(a)
	_ = h.mgr.Stop(b)
	if !errors.Is(errB, ErrDestinationBusy) {
		t.Fatalf("B tujuan port nol-depan %q key sama: err=%v, mau ErrDestinationBusy", urlNolDepan, errB)
	}
	if snapB.Status != StatusStopped || snapB.PID != 0 {
		t.Fatalf("B ikut jalan padahal ditolak: %+v", snapB)
	}
}

// Mayor 1 fixer Task 8: stop kondisional scheduler yang antre di
// belakang restart manual (ffmpeg bandel, kill memakan grace penuh,
// run lama masih terbuka saat scheduler mengecek) ditolak sopan
// ErrRunChanged dan run manual baru tidak dibunuh. Stop kondisional
// dengan ekspektasi yang masih cocok tetap menghentikan.
func TestStopKondisionalTidakMembunuhRestartManual(t *testing.T) {
	opts := testOptions()
	opts.FFmpegPath = writeStubFFmpeg(t, stubBandel)
	opts.StopGrace = 1200 * time.Millisecond
	opts.TermGrace = 1200 * time.Millisecond
	opts.StartTimeout = 30 * time.Second
	h := newHarness(t, opts)
	asset := h.makeVideo("kondisional.mp4", 4, 440)
	dest := h.makeDest("Tujuan", "rtmp://127.0.0.1:19371/live", "key-kondisional-123456")
	a := h.makeStreamAsset("Stream A", asset, dest, true)
	// Baris jadwal untuk runs.schedule_id.
	res, err := h.db.Exec(`INSERT INTO schedules
		(stream_id, kind, start_time, duration_minutes, days, enabled)
		VALUES (?, 'harian', '19:00', 60, 127, 1)`, a)
	if err != nil {
		t.Fatal(err)
	}
	schedID, _ := res.LastInsertId()

	if err := h.mgr.StartWithOptions(a, StartOptions{
		Owner: OwnerJadwal, ScheduleID: &schedID,
	}); err != nil {
		t.Fatal(err)
	}
	snapJadwal := h.waitStatus(a, StatusLive, 5*time.Second)
	if snapJadwal.RunID == 0 || snapJadwal.ScheduleID == nil ||
		*snapJadwal.ScheduleID != schedID {
		t.Fatalf("snapshot run jadwal tanpa RunID/ScheduleID: %+v", snapJadwal)
	}
	expect := snapJadwal.Expectation()

	// Restart manual mulai membunuh ffmpeg bandel (grace penuh);
	// stop durasi scheduler antre di belakangnya dengan ekspektasi
	// run jadwal lama.
	restartErr := make(chan error, 1)
	go func() { restartErr <- h.mgr.Restart(a, OwnerManual) }()
	time.Sleep(300 * time.Millisecond)
	stopErr := make(chan error, 1)
	go func() {
		stopErr <- h.mgr.StopIfCurrent(a, "Durasi jadwal selesai", expect)
	}()
	if err := <-restartErr; err != nil {
		t.Fatalf("restart manual: %v", err)
	}
	if err := <-stopErr; !errors.Is(err, ErrRunChanged) {
		t.Fatalf("stop kondisional basi: err=%v, mau ErrRunChanged", err)
	}
	snap := h.waitStatus(a, StatusLive, 5*time.Second)
	if snap.Owner != OwnerManual || snap.RunID == snapJadwal.RunID {
		t.Fatalf("run manual ikut mati/berubah: %+v", snap)
	}
	// Riwayat: run jadwal tertutup Restart manual, run manual terbuka.
	rows, err := h.db.Query(`SELECT owner, COALESCE(result, ''),
		error_message FROM runs ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type runRow struct{ owner, result, reason string }
	var runs []runRow
	for rows.Next() {
		var r runRow
		if err := rows.Scan(&r.owner, &r.result, &r.reason); err != nil {
			t.Fatal(err)
		}
		runs = append(runs, r)
	}
	if len(runs) != 2 || runs[0].owner != OwnerJadwal ||
		runs[0].result != "dihentikan" || runs[0].reason != "Restart manual" ||
		runs[1].owner != OwnerManual || runs[1].result != "" {
		t.Fatalf("runs = %+v", runs)
	}
	// Ekspektasi yang masih cocok: stop kondisional bekerja.
	if err := h.mgr.StopIfCurrent(a, "Durasi jadwal selesai",
		snap.Expectation()); err != nil {
		t.Fatalf("stop kondisional cocok: %v", err)
	}
	if got := h.snapshot(a); got.Status != StatusStopped {
		t.Fatalf("status sesudah stop kondisional cocok: %s", got.Status)
	}
}
