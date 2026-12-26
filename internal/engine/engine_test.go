//go:build !windows

package engine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/awanservers/GoWanStream/internal/db"
	"github.com/awanservers/GoWanStream/internal/destinations"
)

// ---------- harness ----------

type harness struct {
	t       *testing.T
	dataDir string
	db      *sql.DB
	dests   *destinations.Store
	mgr     *Manager
}

func testOptions() Options {
	return Options{
		Backoff:      []time.Duration{150 * time.Millisecond, 300 * time.Millisecond, 600 * time.Millisecond},
		MaxRetries:   5,
		StableAfter:  30 * time.Second,
		StopGrace:    2 * time.Second,
		TermGrace:    time.Second,
		StartTimeout: 8 * time.Second,
	}
}

func newHarness(t *testing.T, opts Options) *harness {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg tidak ada di PATH")
	}
	dataDir := t.TempDir()
	database, err := db.Open(filepath.Join(dataDir, "gowanstream.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	cipher, err := destinations.NewCipher("secret-tes-engine-123456", dataDir)
	if err != nil {
		t.Fatal(err)
	}
	dests := destinations.NewStore(database, cipher)
	mgr, err := New(database, dataDir, dests, opts)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, dataDir: dataDir, db: database, dests: dests, mgr: mgr}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = mgr.Shutdown(ctx)
		database.Close()
	})
	return h
}

// makeVideo membuat file video H.264+AAC asli di assets/video/<file>
// dan baris asetnya. file boleh mengandung spasi/kutip untuk tes
// escape concat.
func (h *harness) makeVideo(file string, dur float64, freq int) int64 {
	h.t.Helper()
	rel := "assets/video/" + file
	abs := filepath.Join(h.dataDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		h.t.Fatal(err)
	}
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=320x240:rate=15:duration=%v", dur),
		"-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=%d:duration=%v", freq, dur),
		"-c:v", "libx264", "-b:v", "600k", "-g", "30", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-shortest", abs)
	if out, err := cmd.CombinedOutput(); err != nil {
		h.t.Fatalf("buat video tes: %v\n%s", err, out)
	}
	res, err := h.db.Exec(`INSERT INTO assets
		(kind, name, path, duration_seconds, video_codec, audio_codec,
		 readiness, probe_status)
		VALUES ('video', ?, ?, ?, 'h264', 'aac', 'ready', 'selesai')`,
		file, rel, dur)
	if err != nil {
		h.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func (h *harness) makeDest(name, url, key string) int64 {
	h.t.Helper()
	d, err := h.dests.Create(name, url, key)
	if err != nil {
		h.t.Fatal(err)
	}
	return d.ID
}

func (h *harness) makePlaylist(name, mode string, loop bool, assetIDs ...int64) int64 {
	h.t.Helper()
	res, err := h.db.Exec(`INSERT INTO playlists (name, order_mode, loop)
		VALUES (?, ?, ?)`, name, mode, boolToInt(loop))
	if err != nil {
		h.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	for i, assetID := range assetIDs {
		if _, err := h.db.Exec(`INSERT INTO playlist_items
			(playlist_id, asset_id, position) VALUES (?, ?, ?)`,
			id, assetID, i+1); err != nil {
			h.t.Fatal(err)
		}
	}
	return id
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func playModeFor(mode string, loop bool) string {
	if !loop {
		return "tanpa-loop"
	}
	if mode == "acak" {
		return "loop-acak"
	}
	return "loop-urut"
}

func (h *harness) makeStreamAsset(name string, assetID, destID int64, loop bool) int64 {
	h.t.Helper()
	res, err := h.db.Exec(`INSERT INTO streams
		(name, asset_id, destination_id, loop, play_mode) VALUES (?, ?, ?, ?, ?)`,
		name, assetID, destID, boolToInt(loop), playModeFor("urut", loop))
	if err != nil {
		h.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func (h *harness) makeStreamPlaylist(name string, playlistID, destID int64) int64 {
	h.t.Helper()
	// Mode putar kini milik stream: turunkan dari order_mode/loop
	// playlist yang dibuat makePlaylist (semantik tes lama).
	var mode string
	var loop int
	if err := h.db.QueryRow(`SELECT order_mode, loop FROM playlists WHERE id = ?`,
		playlistID).Scan(&mode, &loop); err != nil {
		h.t.Fatal(err)
	}
	res, err := h.db.Exec(`INSERT INTO streams
		(name, playlist_id, destination_id, loop, play_mode) VALUES (?, ?, ?, ?, ?)`,
		name, playlistID, destID, loop, playModeFor(mode, loop == 1))
	if err != nil {
		h.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

type streamRow struct {
	Status     string
	Generation int64
	Owner      string
	Reason     string
}

func (h *harness) streamRow(id int64) streamRow {
	h.t.Helper()
	var r streamRow
	err := h.db.QueryRow(`SELECT status, generation, owner, stop_reason
		FROM streams WHERE id = ?`, id).
		Scan(&r.Status, &r.Generation, &r.Owner, &r.Reason)
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}

type runRow struct {
	ID         int64
	Owner      string
	ScheduleID sql.NullInt64
	Result     sql.NullString
	Error      string
	Finished   sql.NullString
}

func (h *harness) runs(streamID int64) []runRow {
	h.t.Helper()
	rows, err := h.db.Query(`SELECT id, owner, schedule_id, result,
		error_message, finished_at FROM runs WHERE stream_id = ? ORDER BY id`,
		streamID)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out []runRow
	for rows.Next() {
		var r runRow
		if err := rows.Scan(&r.ID, &r.Owner, &r.ScheduleID, &r.Result,
			&r.Error, &r.Finished); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

func (h *harness) snapshot(id int64) Snapshot {
	h.t.Helper()
	snap, err := h.mgr.Snapshot(id)
	if err != nil {
		h.t.Fatal(err)
	}
	return snap
}

func waitFor(t *testing.T, desc string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout menunggu %s (%s)", desc, timeout)
}

func (h *harness) waitStatus(id int64, want Status, timeout time.Duration) Snapshot {
	h.t.Helper()
	var snap Snapshot
	waitFor(h.t, fmt.Sprintf("status %s stream %d", want, id), timeout, func() bool {
		snap = h.snapshot(id)
		return snap.Status == want
	})
	return snap
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

func assertLogNoKey(t *testing.T, snap Snapshot, key string) {
	t.Helper()
	for _, line := range snap.Log {
		if strings.Contains(line.Text, key) {
			t.Fatalf("stream key bocor di log: %q", line.Text)
		}
	}
	if strings.Contains(snap.LastError, key) {
		t.Fatalf("stream key bocor di LastError: %q", snap.LastError)
	}
}

// ---------- RTMP server tes (ffmpeg listen) ----------

// rtmpServer server RTMP lokal dari ffmpeg mode listen: tiap sesi
// publish diterima ke file FLV sendiri, jadi media yang benar-benar
// mengalir terbukti dari byte/durasi file hasil, bukan cuma proses
// publisher hidup. Listener keluar sendiri sesudah publisher putus;
// start() bisa dipanggil lagi untuk sesi berikutnya (tes retry).
type rtmpServer struct {
	t     *testing.T
	dir   string
	port  int
	mu    sync.Mutex
	cmd   *exec.Cmd
	done  chan struct{}
	files []string
	seq   int
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return port
}

func newRTMPServer(t *testing.T) *rtmpServer {
	t.Helper()
	s := &rtmpServer{t: t, dir: t.TempDir(), port: freePort(t)}
	t.Cleanup(s.stop)
	return s
}

func (s *rtmpServer) url() string {
	return "rtmp://127.0.0.1:" + strconv.Itoa(s.port) + "/live"
}

func (s *rtmpServer) start() {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cmd != nil {
		return
	}
	s.seq++
	file := filepath.Join(s.dir, fmt.Sprintf("terima-%d.flv", s.seq))
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-listen", "1", "-i", s.url(), "-c", "copy", file)
	if err := cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	s.cmd = cmd
	s.files = append(s.files, file)
	done := make(chan struct{})
	s.done = done
	go func() {
		_ = cmd.Wait()
		s.mu.Lock()
		if s.cmd == cmd {
			s.cmd = nil
		}
		s.mu.Unlock()
		close(done)
	}()
	// Listener tidak mencetak apa pun saat siap; beri waktu bind.
	// Publisher yang datang kepagian ditolak lalu di-retry engine,
	// jadi ini tidak flaky.
	time.Sleep(300 * time.Millisecond)
	if !pidAlive(cmd.Process.Pid) {
		s.t.Fatalf("RTMP server tes gagal listen di port %d", s.port)
	}
}

func (s *rtmpServer) stop() {
	s.mu.Lock()
	cmd, done := s.cmd, s.done
	s.mu.Unlock()
	if cmd == nil {
		return
	}
	_ = cmd.Process.Kill()
	<-done
}

// waitExit menunggu listener keluar sendiri (publisher putus),
// supaya start() berikutnya benar-benar listener baru.
func (s *rtmpServer) waitExit(timeout time.Duration) {
	s.t.Helper()
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(timeout):
		s.t.Fatal("RTMP server tes tidak keluar sesudah publisher putus")
	}
}

func (s *rtmpServer) totalBytes() int64 {
	s.mu.Lock()
	files := append([]string(nil), s.files...)
	s.mu.Unlock()
	var total int64
	for _, f := range files {
		if info, err := os.Stat(f); err == nil {
			total += info.Size()
		}
	}
	return total
}

func (s *rtmpServer) waitBytes(min int64, timeout time.Duration) int64 {
	s.t.Helper()
	var got int64
	waitFor(s.t, fmt.Sprintf("media diterima RTMP server >= %d byte", min),
		timeout, func() bool {
			got = s.totalBytes()
			return got >= min
		})
	return got
}

// duration file hasil terima terakhir (ffprobe).
func (s *rtmpServer) lastDuration() float64 {
	s.t.Helper()
	s.mu.Lock()
	file := s.files[len(s.files)-1]
	s.mu.Unlock()
	out, err := exec.Command("ffprobe", "-v", "error",
		"-show_entries", "format=duration", "-of", "csv=p=0", file).Output()
	if err != nil {
		s.t.Fatalf("ffprobe hasil RTMP: %v", err)
	}
	d, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil {
		s.t.Fatalf("durasi hasil RTMP %q: %v", out, err)
	}
	return d
}

// ---------- unit: redactor + concat ----------

func TestRedactorKeyTerbelahChunk(t *testing.T) {
	key := "kunci-rahasia-1234567890"
	url := "rtmp://a.rtmp.youtube.com/live2/" + key
	full := "Error opening output " + url + ": Connection refused\n" +
		"key saja: " + key + " selesai\n"
	// Umpan satu byte sekali: key terbelah di semua posisi.
	r := newRedactor(url, key)
	var out []byte
	for i := 0; i < len(full); i++ {
		out = append(out, r.Write([]byte{full[i]})...)
	}
	out = append(out, r.Flush()...)
	got := string(out)
	if strings.Contains(got, key) || strings.Contains(got, "kunci-rahasia") {
		t.Fatalf("key bocor sesudah redaksi per byte: %q", got)
	}
	if !strings.Contains(got, redactionMark) ||
		!strings.Contains(got, "Connection refused") ||
		!strings.Contains(got, "selesai") {
		t.Fatalf("hasil redaksi kehilangan isi lain: %q", got)
	}
	// Chunk besar sekaligus juga bersih.
	r2 := newRedactor(url, key)
	got2 := string(r2.Write([]byte(full))) + string(r2.Flush())
	if strings.Contains(got2, key) {
		t.Fatalf("key bocor chunk utuh: %q", got2)
	}
	// Aliran terpotong di tengah key: ekor prefix key diredaksi.
	r3 := newRedactor(url, key)
	got3 := string(r3.Write([]byte("url "+url[:len(url)-5]))) + string(r3.Flush())
	if strings.Contains(got3, "kunci-rahasia-12345") {
		t.Fatalf("key parsial bocor saat flush: %q", got3)
	}
	// Teks biasa yang mirip awal key tapi bukan key tetap keluar.
	r4 := newRedactor(url, key)
	got4 := string(r4.Write([]byte("kunci pintu dibuka\n"))) + string(r4.Flush())
	if got4 != "kunci pintu dibuka\n" {
		t.Fatalf("teks biasa berubah: %q", got4)
	}
}

func TestWriteConcatListEscape(t *testing.T) {
	path, err := writeConcatList([]string{
		"/data/assets/video/biasa.mp4",
		"/data/assets/video/a b'c.mp4",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "file '/data/assets/video/biasa.mp4'\n" +
		`file '/data/assets/video/a b'\''c.mp4'` + "\n"
	if string(body) != want {
		t.Fatalf("isi concat list:\n%q\nmau:\n%q", body, want)
	}
}

// ---------- inti: start → live → stop ----------

func TestStartLiveStopMediaMengalir(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	asset := h.makeVideo("loop.mp4", 6, 440)
	key := "key-live-abcdef123456"
	dest := h.makeDest("Lokal", srv.url(), key)
	stream := h.makeStreamAsset("Stream Loop", asset, dest, true)

	events, unsub := h.mgr.Subscribe()
	defer unsub()

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusLive, 10*time.Second)
	if snap.PID <= 0 || !pidAlive(snap.PID) {
		t.Fatalf("PID live tidak hidup: %+v", snap)
	}
	if pgid, err := syscall.Getpgid(snap.PID); err != nil || pgid != snap.PID {
		t.Fatalf("ffmpeg bukan pemimpin process group sendiri: pgid=%d pid=%d err=%v",
			pgid, snap.PID, err)
	}
	if snap.Generation != 1 || snap.Owner != OwnerManual || snap.DestinationID != dest {
		t.Fatalf("snapshot live salah: %+v", snap)
	}
	// Media benar-benar mengalir: byte diterima server + progress.
	srv.waitBytes(50_000, 10*time.Second)
	waitFor(t, "progress bitrate/frame/out_time", 5*time.Second, func() bool {
		s := h.snapshot(stream)
		return s.BitrateKbps > 0 && s.Frame > 0 && s.OutTime > 0 && s.Uptime > 0
	})
	row := h.streamRow(stream)
	if row.Status != "live" || row.Generation != 1 || row.Owner != "manual" {
		t.Fatalf("DB sesudah live: %+v", row)
	}
	runs := h.runs(stream)
	if len(runs) != 1 || runs[0].Result.Valid {
		t.Fatalf("run live harus satu dan masih terbuka: %+v", runs)
	}
	assertLogNoKey(t, h.snapshot(stream), key)

	// Start dobel ditolak, proses yang sama tetap jalan.
	if err := h.mgr.Start(stream, OwnerManual); !errors.Is(err, ErrAlreadyActive) {
		t.Fatalf("start dobel: err=%v, mau ErrAlreadyActive", err)
	}
	if got := h.snapshot(stream); got.PID != snap.PID || got.Status != StatusLive {
		t.Fatalf("start dobel mengganggu proses: %+v", got)
	}

	pid := snap.PID
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
	if pidAlive(pid) {
		t.Fatalf("proses ffmpeg %d masih hidup sesudah stop", pid)
	}
	snap = h.snapshot(stream)
	if snap.Status != StatusStopped || snap.PID != 0 || snap.Generation != 2 {
		t.Fatalf("snapshot sesudah stop: %+v", snap)
	}
	row = h.streamRow(stream)
	if row.Status != "stopped" || row.Generation != 2 {
		t.Fatalf("DB sesudah stop: %+v", row)
	}
	runs = h.runs(stream)
	if len(runs) != 1 || runs[0].Result.String != "dihentikan" ||
		!runs[0].Finished.Valid || strings.Contains(runs[0].Error, key) {
		t.Fatalf("run sesudah stop: %+v", runs)
	}
	// Stop lagi = no-op sopan, generasi tidak bergerak.
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatalf("stop stopped harus no-op: %v", err)
	}
	if got := h.snapshot(stream); got.Generation != 2 || got.Status != StatusStopped {
		t.Fatalf("stop no-op mengubah keadaan: %+v", got)
	}
	// Tidak bangkit sendiri.
	time.Sleep(600 * time.Millisecond)
	if got := h.snapshot(stream); got.Status != StatusStopped || got.PID != 0 {
		t.Fatalf("stream bangkit sesudah stop: %+v", got)
	}

	// Event transisi sampai ke subscriber.
	var seen []Status
drain:
	for {
		select {
		case ev := <-events:
			seen = append(seen, ev.Status)
		default:
			break drain
		}
	}
	joined := fmt.Sprint(seen)
	if !strings.Contains(joined, "live") || !strings.Contains(joined, "stopped") {
		t.Fatalf("event tidak lengkap: %v", seen)
	}
}

func TestSelesaiAlamiLoopOffTanpaRetry(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	asset := h.makeVideo("pendek.mp4", 2, 440)
	dest := h.makeDest("Lokal", srv.url(), "key-selesai-123456")
	stream := h.makeStreamAsset("Sekali Putar", asset, dest, false)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusStopped, 15*time.Second)
	if snap.RetryCount != 0 {
		t.Fatalf("selesai alami tidak boleh retry: %+v", snap)
	}
	runs := h.runs(stream)
	if len(runs) != 1 || runs[0].Result.String != "selesai" {
		t.Fatalf("run selesai alami: %+v", runs)
	}
	if row := h.streamRow(stream); row.Status != "stopped" {
		t.Fatalf("DB selesai alami: %+v", row)
	}
	// Media utuh diterima server (durasi mendekati 2 detik).
	waitFor(t, "file hasil RTMP terfinalisasi", 5*time.Second, func() bool {
		return srv.totalBytes() > 20_000
	})
	srv.stop()
	if d := srv.lastDuration(); d < 1.4 || d > 3.5 {
		t.Fatalf("durasi media diterima %.2f detik, mau ~2", d)
	}
	// Tetap berhenti, tidak ada run kedua.
	time.Sleep(700 * time.Millisecond)
	if got := h.snapshot(stream); got.Status != StatusStopped {
		t.Fatalf("status berubah sesudah selesai: %+v", got)
	}
	if runs := h.runs(stream); len(runs) != 1 {
		t.Fatalf("run bertambah sesudah selesai: %+v", runs)
	}
}

func TestPlaylistLoopMelewatiAkhirDaftar(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	a := h.makeVideo("satu.mp4", 1.5, 440)
	b := h.makeVideo("dua.mp4", 1.5, 880)
	pl := h.makePlaylist("Dua Video", "urut", true, a, b)
	dest := h.makeDest("Lokal", srv.url(), "key-playlist-123456")
	stream := h.makeStreamPlaylist("Playlist Loop", pl, dest)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(stream, StatusLive, 10*time.Second)
	// Total daftar 3 detik; out_time melewati 4,5 detik membuktikan
	// concat loop mengulang melewati akhir daftar dalam satu koneksi.
	waitFor(t, "out_time melewati akhir playlist", 15*time.Second, func() bool {
		return h.snapshot(stream).OutTime > 4500*time.Millisecond
	})
	srv.waitBytes(80_000, 5*time.Second)
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
}

func TestPlaylistAcakDiacakSaatStart(t *testing.T) {
	opts := testOptions()
	opts.Shuffle = func(n int, swap func(i, j int)) {
		for i, j := 0, n-1; i < j; i, j = i+1, j-1 {
			swap(i, j)
		}
	}
	h := newHarness(t, opts)
	srv := newRTMPServer(t)
	srv.start()
	var ids []int64
	for i := 0; i < 4; i++ {
		ids = append(ids, h.makeVideo(fmt.Sprintf("acak-%d.mp4", i), 2, 440+i*110))
	}
	pl := h.makePlaylist("Acak", "acak", true, ids...)
	dest := h.makeDest("Lokal", srv.url(), "key-acak-123456")
	stream := h.makeStreamPlaylist("Stream Acak", pl, dest)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusLive, 10*time.Second)
	want := []string{"acak-3.mp4", "acak-2.mp4", "acak-1.mp4", "acak-0.mp4"}
	if fmt.Sprint(snap.PlayOrder) != fmt.Sprint(want) {
		t.Fatalf("urutan acak snapshot %v, mau %v", snap.PlayOrder, want)
	}
	srv.waitBytes(30_000, 10*time.Second)
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
}

func TestConcatNamaFileAneh(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	asset := h.makeVideo("a b'c.mp4", 4, 440)
	pl := h.makePlaylist("Aneh", "urut", true, asset)
	dest := h.makeDest("Lokal", srv.url(), "key-aneh-123456")
	stream := h.makeStreamPlaylist("Stream Aneh", pl, dest)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(stream, StatusLive, 10*time.Second)
	srv.waitBytes(30_000, 10*time.Second)
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
}

// ---------- stop di keadaan sulit + generasi ----------

// holdListener menerima TCP tapi tidak pernah menjawab RTMP:
// ffmpeg nyangkut di starting (handshake tidak selesai).
func holdListener(t *testing.T) (url string, closeFn func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	return "rtmp://" + ln.Addr().String() + "/live", func() {
		ln.Close()
		mu.Lock()
		for _, c := range conns {
			c.Close()
		}
		mu.Unlock()
	}
}

func TestStopSaatStarting(t *testing.T) {
	opts := testOptions()
	opts.StartTimeout = 30 * time.Second
	h := newHarness(t, opts)
	url, closeFn := holdListener(t)
	defer closeFn()
	asset := h.makeVideo("starting.mp4", 6, 440)
	dest := h.makeDest("Menggantung", url, "key-starting-123456")
	stream := h.makeStreamAsset("Stream Starting", asset, dest, true)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusStarting, 5*time.Second)
	waitFor(t, "PID starting", 5*time.Second, func() bool {
		snap = h.snapshot(stream)
		return snap.PID > 0
	})
	pid := snap.PID
	start := time.Now()
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Fatalf("stop saat starting terlalu lama: %s", elapsed)
	}
	if pidAlive(pid) {
		t.Fatalf("proses %d masih hidup sesudah stop saat starting", pid)
	}
	if got := h.snapshot(stream); got.Status != StatusStopped {
		t.Fatalf("status sesudah stop starting: %+v", got)
	}
	runs := h.runs(stream)
	if len(runs) != 1 || runs[0].Result.String != "dihentikan" {
		t.Fatalf("run stop starting: %+v", runs)
	}
	time.Sleep(500 * time.Millisecond)
	if got := h.snapshot(stream); got.Status != StatusStopped || got.PID != 0 {
		t.Fatalf("bangkit sesudah stop starting: %+v", got)
	}
}

func TestStopSaatRetryingDanGenerasiBasi(t *testing.T) {
	opts := testOptions()
	opts.Backoff = []time.Duration{400 * time.Millisecond, 400 * time.Millisecond}
	h := newHarness(t, opts)
	srv := newRTMPServer(t) // belum start: tujuan mati
	asset := h.makeVideo("retry.mp4", 6, 440)
	dest := h.makeDest("Mati Lalu Hidup", srv.url(), "key-retry-123456")
	stream := h.makeStreamAsset("Stream Retry", asset, dest, true)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusRetrying, 10*time.Second)
	if snap.RetryCount < 1 || snap.NextRetryAt == nil {
		t.Fatalf("snapshot retrying: %+v", snap)
	}
	oldGen := snap.Generation
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
	if got := h.snapshot(stream); got.Status != StatusStopped ||
		got.Generation != oldGen+1 {
		t.Fatalf("sesudah stop retrying: %+v (gen lama %d)", got, oldGen)
	}
	// Start baru ke tujuan yang kini hidup.
	srv.start()
	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap = h.waitStatus(stream, StatusLive, 10*time.Second)
	pid, gen := snap.PID, snap.Generation
	// Suntik event basi generasi lama: retry, stabil, timeout-start.
	// Tidak satu pun boleh menyentuh run baru.
	sup := h.mgr.sups[stream]
	sup.timerCh <- timerEvent{kind: "retry", generation: oldGen, retrySeq: 1}
	sup.timerCh <- timerEvent{kind: "start-timeout", generation: oldGen, attempt: 1}
	sup.timerCh <- timerEvent{kind: "stable", generation: oldGen, attempt: 1}
	// Tunggu melewati backoff lama juga (timer retry asli run lama).
	time.Sleep(900 * time.Millisecond)
	got := h.snapshot(stream)
	if got.Status != StatusLive || got.PID != pid || got.Generation != gen {
		t.Fatalf("event/timer basi mengganggu run baru: %+v (pid %d gen %d)",
			got, pid, gen)
	}
	srv.waitBytes(30_000, 10*time.Second)
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
	if pidAlive(pid) {
		t.Fatal("proses masih hidup sesudah stop akhir")
	}
}

func TestRetryTujuanMatiLaluHidup(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t) // mati dulu
	asset := h.makeVideo("bangkit.mp4", 6, 440)
	key := "key-bangkit-123456"
	dest := h.makeDest("Bangkit", srv.url(), key)
	stream := h.makeStreamAsset("Stream Bangkit", asset, dest, true)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusRetrying, 10*time.Second)
	assertLogNoKey(t, snap, key)
	srv.start()
	snap = h.waitStatus(stream, StatusLive, 15*time.Second)
	if snap.RetryCount < 1 {
		t.Fatalf("retry tidak tercatat: %+v", snap)
	}
	srv.waitBytes(50_000, 10*time.Second)
	if runs := h.runs(stream); len(runs) != 1 || runs[0].Result.Valid {
		t.Fatalf("retry harus tetap satu run terbuka: %+v", runs)
	}
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
}

func TestRetryHabisFailed(t *testing.T) {
	opts := testOptions()
	opts.Backoff = []time.Duration{100 * time.Millisecond, 100 * time.Millisecond}
	opts.MaxRetries = 2
	h := newHarness(t, opts)
	dead := "rtmp://127.0.0.1:" + strconv.Itoa(freePort(t)) + "/live"
	asset := h.makeVideo("gagal.mp4", 6, 440)
	key := "key-gagal-123456789"
	dest := h.makeDest("Mati", dead, key)
	stream := h.makeStreamAsset("Stream Gagal", asset, dest, true)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusFailed, 15*time.Second)
	if snap.RetryCount != 2 || snap.PID != 0 || snap.LastError == "" {
		t.Fatalf("snapshot failed: %+v", snap)
	}
	assertLogNoKey(t, snap, key)
	runs := h.runs(stream)
	if len(runs) != 1 || runs[0].Result.String != "gagal" ||
		runs[0].Error == "" || strings.Contains(runs[0].Error, key) {
		t.Fatalf("run gagal: %+v", runs)
	}
	if row := h.streamRow(stream); row.Status != "failed" ||
		strings.Contains(row.Reason, key) {
		t.Fatalf("DB failed: %+v", row)
	}
	// Stop mengakui failed menjadi stopped.
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
	if got := h.snapshot(stream); got.Status != StatusStopped {
		t.Fatalf("stop failed: %+v", got)
	}
}

func TestResetRetrySesudahStabil(t *testing.T) {
	opts := testOptions()
	opts.StableAfter = 1200 * time.Millisecond
	h := newHarness(t, opts)
	srv := newRTMPServer(t)
	asset := h.makeVideo("stabil.mp4", 8, 440)
	dest := h.makeDest("Stabil", srv.url(), "key-stabil-123456")
	stream := h.makeStreamAsset("Stream Stabil", asset, dest, true)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(stream, StatusRetrying, 10*time.Second)
	srv.start()
	snap := h.waitStatus(stream, StatusLive, 15*time.Second)
	if snap.RetryCount < 1 {
		t.Fatalf("belum ada retry tercatat: %+v", snap)
	}
	waitFor(t, "hitungan retry reset sesudah stabil", 6*time.Second, func() bool {
		s := h.snapshot(stream)
		return s.Status == StatusLive && s.RetryCount == 0
	})
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
}

func TestStartTimeoutRetryLaluFailed(t *testing.T) {
	opts := testOptions()
	opts.StartTimeout = 800 * time.Millisecond
	opts.Backoff = []time.Duration{150 * time.Millisecond}
	opts.MaxRetries = 1
	opts.StopGrace = 500 * time.Millisecond
	h := newHarness(t, opts)
	url, closeFn := holdListener(t)
	defer closeFn()
	asset := h.makeVideo("timeout.mp4", 6, 440)
	dest := h.makeDest("Menggantung", url, "key-timeout-123456")
	stream := h.makeStreamAsset("Stream Timeout", asset, dest, true)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusFailed, 20*time.Second)
	if !strings.Contains(snap.LastError, "tidak ada frame") {
		t.Fatalf("alasan failed timeout: %q", snap.LastError)
	}
	runs := h.runs(stream)
	if len(runs) != 1 || runs[0].Result.String != "gagal" {
		t.Fatalf("run timeout: %+v", runs)
	}
}

// ---------- bentrok tujuan, validasi, snapshot ----------

func TestSatuTujuanSatuLive(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t) // mati dulu: A retrying tetap memegang tujuan
	asset := h.makeVideo("bentrok.mp4", 6, 440)
	dest := h.makeDest("Bersama", srv.url(), "key-bentrok-123456")
	a := h.makeStreamAsset("Stream A", asset, dest, true)
	b := h.makeStreamAsset("Stream B", asset, dest, true)

	if err := h.mgr.Start(a, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(a, StatusRetrying, 10*time.Second)
	if err := h.mgr.Start(b, OwnerManual); !errors.Is(err, ErrDestinationBusy) {
		t.Fatalf("B saat A retrying: err=%v, mau ErrDestinationBusy", err)
	}
	srv.start()
	h.waitStatus(a, StatusLive, 15*time.Second)
	if err := h.mgr.Start(b, OwnerManual); !errors.Is(err, ErrDestinationBusy) {
		t.Fatalf("B saat A live: err=%v, mau ErrDestinationBusy", err)
	}
	if got := h.snapshot(b); got.Status != StatusStopped || got.PID != 0 {
		t.Fatalf("B ikut jalan padahal ditolak: %+v", got)
	}
	if err := h.mgr.Stop(a); err != nil {
		t.Fatal(err)
	}
	// Listener pertama keluar sesudah A putus; sesi B butuh listener baru.
	srv.waitExit(5 * time.Second)
	srv.start()
	if err := h.mgr.Start(b, OwnerManual); err != nil {
		t.Fatalf("B sesudah A stop: %v", err)
	}
	h.waitStatus(b, StatusLive, 15*time.Second)
	srv.waitBytes(50_000, 10*time.Second)
	if err := h.mgr.Stop(b); err != nil {
		t.Fatal(err)
	}
}

func TestValidasiStart(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	asset := h.makeVideo("valid.mp4", 4, 440)
	dest := h.makeDest("Lokal", srv.url(), "key-valid-123456")

	// Stream tidak ada.
	if err := h.mgr.Start(99999, OwnerManual); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stream asing: %v", err)
	}
	if _, err := h.mgr.Snapshot(99999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("snapshot asing: %v", err)
	}
	// Owner tidak valid.
	stream := h.makeStreamAsset("Stream Valid", asset, dest, true)
	var ve *ErrValidation
	if err := h.mgr.Start(stream, "siapa"); !errors.As(err, &ve) {
		t.Fatalf("owner asing: %v", err)
	}
	// Playlist kosong.
	empty := h.makePlaylist("Kosong", "urut", true)
	sEmpty := h.makeStreamPlaylist("Stream Kosong", empty, dest)
	if err := h.mgr.Start(sEmpty, OwnerManual); !errors.As(err, &ve) ||
		!strings.Contains(ve.Message, "kosong") {
		t.Fatalf("playlist kosong: %v", err)
	}
	// File sumber hilang dari disk.
	ghost := h.makeVideo("hantu.mp4", 2, 440)
	if err := os.Remove(filepath.Join(h.dataDir, "assets/video/hantu.mp4")); err != nil {
		t.Fatal(err)
	}
	sGhost := h.makeStreamAsset("Stream Hantu", ghost, dest, true)
	if err := h.mgr.Start(sGhost, OwnerManual); !errors.As(err, &ve) ||
		!strings.Contains(ve.Message, "tidak ada di server") {
		t.Fatalf("file hilang: %v", err)
	}
	// Aset audio bukan sumber live.
	res, err := h.db.Exec(`INSERT INTO assets (kind, name, path, readiness, probe_status)
		VALUES ('audio', 'lagu.mp3', 'assets/audio/lagu.mp3', 'ready', 'selesai')`)
	if err != nil {
		t.Fatal(err)
	}
	audioID, _ := res.LastInsertId()
	sAudio := h.makeStreamAsset("Stream Audio", audioID, dest, true)
	if err := h.mgr.Start(sAudio, OwnerManual); !errors.As(err, &ve) {
		t.Fatalf("aset audio: %v", err)
	}
	// Stream key tidak bisa didekripsi (ciphertext rusak).
	destRusak := h.makeDest("Rusak", srv.url(), "key-rusak-123456")
	if _, err := h.db.Exec(`UPDATE destinations
		SET stream_key_encrypted = X'00112233445566778899AABBCCDDEEFF'
		WHERE id = ?`, destRusak); err != nil {
		t.Fatal(err)
	}
	sRusak := h.makeStreamAsset("Stream Rusak", asset, destRusak, true)
	if err := h.mgr.Start(sRusak, OwnerManual); !errors.As(err, &ve) ||
		!strings.Contains(ve.Message, "tidak bisa dibaca") {
		t.Fatalf("key rusak: %v", err)
	}
	// Semua kegagalan validasi: status tidak nyangkut, tidak ada run.
	for _, id := range []int64{sEmpty, sGhost, sAudio, sRusak} {
		if got := h.snapshot(id); got.Status != StatusStopped || got.PID != 0 {
			t.Fatalf("validasi gagal tapi status bergerak: %+v", got)
		}
		if runs := h.runs(id); len(runs) != 0 {
			t.Fatalf("validasi gagal tapi run tercatat: %+v", runs)
		}
		if row := h.streamRow(id); row.Status != "stopped" {
			t.Fatalf("validasi gagal tapi DB bergerak: %+v", row)
		}
	}
	// BELUM READY tetap boleh live (keputusan §12.7): engine tidak
	// menolak, peringatan urusan halaman Live.
	if _, err := h.db.Exec(`UPDATE assets SET readiness = 'not_ready',
		readiness_reason = 'GOP terlalu panjang' WHERE id = ?`, asset); err != nil {
		t.Fatal(err)
	}
	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatalf("BELUM READY ditolak engine: %v", err)
	}
	h.waitStatus(stream, StatusLive, 10*time.Second)
	srv.waitBytes(30_000, 10*time.Second)
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotEditSaatLiveRetryTetapLama(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	a := h.makeVideo("lama.mp4", 6, 440)
	b := h.makeVideo("baru.mp4", 6, 880)
	pl := h.makePlaylist("Edit", "urut", true, a)
	key := "key-snapshot-123456"
	dest := h.makeDest("Snapshot", srv.url(), key)
	stream := h.makeStreamPlaylist("Stream Snapshot", pl, dest)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(stream, StatusLive, 10*time.Second)
	srv.waitBytes(40_000, 10*time.Second)

	// Edit saat live: tujuan dipindah ke port mati, key diganti,
	// isi playlist diganti. Semua berlaku start berikutnya saja.
	dead := "rtmp://127.0.0.1:" + strconv.Itoa(freePort(t)) + "/live"
	if err := h.dests.Update(dest, "Snapshot", dead, "key-baru-999999"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(`DELETE FROM playlist_items WHERE playlist_id = ?`, pl); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(`INSERT INTO playlist_items (playlist_id, asset_id, position)
		VALUES (?, ?, 1)`, pl, b); err != nil {
		t.Fatal(err)
	}
	if got := h.snapshot(stream); got.Status != StatusLive ||
		fmt.Sprint(got.PlayOrder) != "[lama.mp4]" {
		t.Fatalf("edit saat live mengganggu snapshot: %+v", got)
	}

	// Putuskan server: publisher mati, retry harus tetap memakai
	// snapshot lama (URL+key lama), bukan tujuan mati hasil edit.
	bytesBefore := srv.totalBytes()
	srv.stop()
	waitFor(t, "retry tercatat sesudah server putus", 15*time.Second, func() bool {
		return h.snapshot(stream).RetryCount >= 1
	})
	srv.start() // listener baru di port lama
	snap := h.waitStatus(stream, StatusLive, 20*time.Second)
	if fmt.Sprint(snap.PlayOrder) != "[lama.mp4]" {
		t.Fatalf("retry memakai playlist baru: %v", snap.PlayOrder)
	}
	// Media mengalir lagi ke server lama.
	waitFor(t, "media mengalir lagi ke tujuan lama", 10*time.Second, func() bool {
		return srv.totalBytes() > bytesBefore+20_000
	})
	assertLogNoKey(t, h.snapshot(stream), key)
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
}

func TestRestartRunBaruKonfigurasiSegar(t *testing.T) {
	h := newHarness(t, testOptions())
	srv1 := newRTMPServer(t)
	srv1.start()
	srv2 := newRTMPServer(t)
	srv2.start()
	asset := h.makeVideo("restart.mp4", 6, 440)
	dest := h.makeDest("Pindah", srv1.url(), "key-restart-123456")
	stream := h.makeStreamAsset("Stream Restart", asset, dest, true)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusLive, 10*time.Second)
	srv1.waitBytes(30_000, 10*time.Second)
	genLive := snap.Generation

	// Tujuan diganti lalu restart: run baru ke server 2.
	if err := h.dests.Update(dest, "Pindah", srv2.url(), ""); err != nil {
		t.Fatal(err)
	}
	if err := h.mgr.Restart(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap = h.waitStatus(stream, StatusLive, 15*time.Second)
	if snap.Generation <= genLive {
		t.Fatalf("generasi tidak naik saat restart: %d -> %d", genLive, snap.Generation)
	}
	srv2.waitBytes(30_000, 10*time.Second)
	runs := h.runs(stream)
	if len(runs) != 2 || runs[0].Result.String != "dihentikan" ||
		!strings.Contains(runs[0].Error, "Restart") || runs[1].Result.Valid {
		t.Fatalf("runs restart: %+v", runs)
	}
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
	// Restart dari stopped = start biasa.
	srv2.waitExit(5 * time.Second)
	srv2.start()
	if err := h.mgr.Restart(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(stream, StatusLive, 15*time.Second)
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
}

// ---------- banjir stderr, shutdown, status basi, owner ----------

func TestStderrBanjirTidakDeadlock(t *testing.T) {
	opts := testOptions()
	opts.extraArgs = []string{"-loglevel", "debug"}
	opts.LogLines = 50
	h := newHarness(t, opts)
	srv := newRTMPServer(t)
	srv.start()
	asset := h.makeVideo("banjir.mp4", 6, 440)
	dest := h.makeDest("Banjir", srv.url(), "key-banjir-123456")
	stream := h.makeStreamAsset("Stream Banjir", asset, dest, true)

	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusLive, 15*time.Second)
	frame1 := snap.Frame
	// Progress terus maju walau stderr banjir debug: pipe terkuras.
	waitFor(t, "frame maju di tengah banjir stderr", 10*time.Second, func() bool {
		return h.snapshot(stream).Frame > frame1+30
	})
	srv.waitBytes(50_000, 10*time.Second)
	snap = h.snapshot(stream)
	if len(snap.Log) > 50 {
		t.Fatalf("ring log melebihi kapasitas: %d baris", len(snap.Log))
	}
	pid := snap.PID
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
	if pidAlive(pid) {
		t.Fatal("proses banjir masih hidup sesudah stop")
	}
}

func TestShutdownSemuaStream(t *testing.T) {
	h := newHarness(t, testOptions())
	srv1 := newRTMPServer(t)
	srv1.start()
	srv2 := newRTMPServer(t)
	srv2.start()
	asset := h.makeVideo("shutdown.mp4", 6, 440)
	d1 := h.makeDest("Satu", srv1.url(), "key-satu-123456")
	d2 := h.makeDest("Dua", srv2.url(), "key-dua-123456")
	s1 := h.makeStreamAsset("Stream Satu", asset, d1, true)
	s2 := h.makeStreamAsset("Stream Dua", asset, d2, true)
	for _, id := range []int64{s1, s2} {
		if err := h.mgr.Start(id, OwnerManual); err != nil {
			t.Fatal(err)
		}
		h.waitStatus(id, StatusLive, 10*time.Second)
	}
	pids := []int{h.snapshot(s1).PID, h.snapshot(s2).PID}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := h.mgr.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	for _, pid := range pids {
		if pidAlive(pid) {
			t.Fatalf("proses %d yatim sesudah shutdown", pid)
		}
	}
	for _, id := range []int64{s1, s2} {
		if row := h.streamRow(id); row.Status != "stopped" {
			t.Fatalf("DB sesudah shutdown: %+v", row)
		}
		runs := h.runs(id)
		if len(runs) != 1 || runs[0].Result.String != "dihentikan" ||
			!strings.Contains(runs[0].Error, "Server berhenti") {
			t.Fatalf("run shutdown: %+v", runs)
		}
		// Snapshot tetap bisa dibaca sesudah shutdown.
		if snap := h.snapshot(id); snap.Status != StatusStopped {
			t.Fatalf("snapshot sesudah shutdown: %+v", snap)
		}
	}
	if err := h.mgr.Start(s1, OwnerManual); !errors.Is(err, ErrClosed) {
		t.Fatalf("start sesudah shutdown: %v", err)
	}
	// Idempoten.
	if err := h.mgr.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown kedua: %v", err)
	}
}

func TestStatusBasiBootTidakMenolakStart(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	asset := h.makeVideo("basi.mp4", 4, 440)
	dest := h.makeDest("Basi", srv.url(), "key-basi-123456")
	stream := h.makeStreamAsset("Stream Basi", asset, dest, true)
	other := h.makeStreamAsset("Stream Basi Dua", asset, dest, true)
	// Sisa boot sebelumnya: DB mengaku live/retrying, generasi lama.
	// Supervisor belum dibuat (lazy), jadi ini persis keadaan boot.
	if _, err := h.db.Exec(`UPDATE streams SET status = 'live', generation = 7
		WHERE id = ?`, stream); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(`UPDATE streams SET status = 'retrying', generation = 3
		WHERE id = ?`, other); err != nil {
		t.Fatal(err)
	}
	snap := h.snapshot(stream)
	if snap.Status != StatusStopped || snap.Generation != 7 || snap.PID != 0 {
		t.Fatalf("status basi harus dilaporkan stopped jujur: %+v", snap)
	}
	if !strings.Contains(snap.LastError, "server restart") {
		t.Fatalf("penjelasan status basi: %q", snap.LastError)
	}
	// Start tidak ditolak status basi; generasi lanjut dari DB.
	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatalf("start ditolak status basi: %v", err)
	}
	snap = h.waitStatus(stream, StatusLive, 10*time.Second)
	if snap.Generation != 8 {
		t.Fatalf("generasi sesudah start dari basi: %d, mau 8", snap.Generation)
	}
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
	// Stop pada status basi menulisnya stopped di DB.
	if err := h.mgr.Stop(other); err != nil {
		t.Fatal(err)
	}
	if row := h.streamRow(other); row.Status != "stopped" || row.Generation != 4 {
		t.Fatalf("stop status basi: %+v", row)
	}
}

func TestOwnerJadwalTercatat(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	asset := h.makeVideo("jadwal.mp4", 4, 440)
	dest := h.makeDest("Jadwal", srv.url(), "key-jadwal-123456")
	stream := h.makeStreamAsset("Stream Jadwal", asset, dest, true)
	res, err := h.db.Exec(`INSERT INTO schedules
		(stream_id, kind, start_time, duration_minutes) VALUES (?, 'harian', '20:00', 60)`,
		stream)
	if err != nil {
		t.Fatal(err)
	}
	scheduleID, _ := res.LastInsertId()

	if err := h.mgr.StartWithOptions(stream, StartOptions{
		Owner: OwnerJadwal, ScheduleID: &scheduleID,
	}); err != nil {
		t.Fatal(err)
	}
	snap := h.waitStatus(stream, StatusLive, 10*time.Second)
	if snap.Owner != OwnerJadwal {
		t.Fatalf("owner snapshot: %+v", snap)
	}
	if row := h.streamRow(stream); row.Owner != "jadwal" {
		t.Fatalf("owner DB: %+v", row)
	}
	runs := h.runs(stream)
	if len(runs) != 1 || runs[0].Owner != "jadwal" ||
		!runs[0].ScheduleID.Valid || runs[0].ScheduleID.Int64 != scheduleID {
		t.Fatalf("run jadwal: %+v", runs)
	}
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
}

func TestVideoTanpaAudioTetapLive(t *testing.T) {
	h := newHarness(t, testOptions())
	srv := newRTMPServer(t)
	srv.start()
	// Aset video bisu langsung di disk + DB (BELUM READY di panel,
	// tapi engine tetap jalan; map audio opsional tidak menggagalkan).
	rel := "assets/video/bisu.mp4"
	abs := filepath.Join(h.dataDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=15:duration=4",
		"-c:v", "libx264", "-b:v", "600k", "-g", "30", "-pix_fmt", "yuv420p", abs)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("buat video bisu: %v\n%s", err, out)
	}
	res, err := h.db.Exec(`INSERT INTO assets
		(kind, name, path, duration_seconds, video_codec, readiness, probe_status)
		VALUES ('video', 'bisu.mp4', ?, 4, 'h264', 'not_ready', 'selesai')`, rel)
	if err != nil {
		t.Fatal(err)
	}
	asset, _ := res.LastInsertId()
	dest := h.makeDest("Bisu", srv.url(), "key-bisu-123456")
	stream := h.makeStreamAsset("Stream Bisu", asset, dest, true)
	if err := h.mgr.Start(stream, OwnerManual); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(stream, StatusLive, 10*time.Second)
	srv.waitBytes(20_000, 10*time.Second)
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
}

// Perintah start/stop/restart bersamaan ke stream yang sama harus
// terserialisasi supervisor: tidak ada dua proses, tidak ada run
// menggantung, keadaan akhir konsisten. Tujuan mati supaya attempt
// cepat gagal/retry dan balapannya rapat.
func TestPerintahBersamaanTerserialisasi(t *testing.T) {
	opts := testOptions()
	opts.Backoff = []time.Duration{50 * time.Millisecond}
	h := newHarness(t, opts)
	dead := "rtmp://127.0.0.1:" + strconv.Itoa(freePort(t)) + "/live"
	asset := h.makeVideo("balapan.mp4", 4, 440)
	dest := h.makeDest("Balapan", dead, "key-balapan-123456")
	stream := h.makeStreamAsset("Stream Balapan", asset, dest, true)

	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			switch i % 3 {
			case 0:
				_ = h.mgr.Start(stream, OwnerManual)
			case 1:
				_ = h.mgr.Stop(stream)
			case 2:
				_ = h.mgr.Restart(stream, OwnerManual)
			}
		}(i)
	}
	wg.Wait()
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
	snap := h.snapshot(stream)
	if snap.Status != StatusStopped && snap.Status != StatusFailed {
		t.Fatalf("keadaan akhir balapan: %+v", snap)
	}
	if snap.PID != 0 {
		t.Fatalf("proses tersisa sesudah balapan: %+v", snap)
	}
	if err := h.mgr.Stop(stream); err != nil {
		t.Fatal(err)
	}
	if got := h.snapshot(stream); got.Status != StatusStopped {
		t.Fatalf("stop akhir balapan: %+v", got)
	}
	for _, run := range h.runs(stream) {
		if !run.Result.Valid || !run.Finished.Valid {
			t.Fatalf("run menggantung sesudah balapan: %+v", run)
		}
	}
	if row := h.streamRow(stream); row.Status != "stopped" {
		t.Fatalf("DB akhir balapan: %+v", row)
	}
	// Tidak bangkit sesudahnya.
	time.Sleep(400 * time.Millisecond)
	if got := h.snapshot(stream); got.Status != StatusStopped || got.PID != 0 {
		t.Fatalf("bangkit sesudah balapan selesai: %+v", got)
	}
}
