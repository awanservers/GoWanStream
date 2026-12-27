package engine

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Perintah ke supervisor. Semua perintah start/stop/restart/shutdown
// untuk satu stream melewati channel ini dan diproses satu per satu
// oleh goroutine supervisor; tidak ada jalan lain menyentuh proses
// ffmpeg stream tersebut.
type cmdKind int

const (
	cmdStart cmdKind = iota
	cmdStop
	cmdRestart
	cmdShutdown
)

type command struct {
	kind   cmdKind
	cfg    *runConfig // start/restart
	reason string     // stop/shutdown
	// expect ekspektasi stop kondisional (StopIfCurrent): supervisor
	// memeriksa generasi/run/owner/jadwal saat perintah dieksekusi,
	// bukan saat pemanggil mengecek, jadi tidak ada celah balapan
	// dengan restart manual yang antre di depannya.
	expect *StopExpectation
	reply  chan cmdResult
}

type cmdResult struct {
	snap Snapshot
	err  error
}

// exitEvent laporan proses ffmpeg mati dari goroutine koordinator
// Wait. Membawa generasi + attempt supaya event basi (proses lama)
// bisa diabaikan.
type exitEvent struct {
	generation  int64
	attempt     int64
	err         error // hasil cmd.Wait
	concatPaths []string
	endedAt     time.Time
}

// timerEvent timer supervisor (retry/stabil/timeout-start/cek
// stall progress) yang membawa generasi + attempt + urutan retry
// saat dijadwalkan.
type timerEvent struct {
	kind       string // "retry" | "stable" | "start-timeout" | "stall-check"
	generation int64
	attempt    int64
	retrySeq   int
}

// liveEvent frame progress pertama satu attempt (starting → live).
type liveEvent struct {
	generation int64
	attempt    int64
}

// procHandle proses ffmpeg yang sedang berjalan. Hanya supervisor
// yang menulis/mengirim sinyal; goroutine pembaca stderr/progress
// dan koordinator Wait hanya membaca pipe dan melaporkan event.
type procHandle struct {
	cmd         *exec.Cmd
	stdin       io.WriteCloser
	pid         int
	generation  int64
	attempt     int64
	concatPaths []string
	startedAt   time.Time
}

// progressState angka -progress terakhir, ditulis goroutine pembaca
// progress, dibaca snapshot dan watchdog stall. lastAdvance waktu
// frame/out_time terakhir benar-benar maju (blok progress yang
// mengulang angka sama tidak menggesernya).
type progressState struct {
	mu          sync.Mutex
	bitrateKbps float64
	frame       int64
	outTime     time.Duration
	lastAdvance time.Time
}

func (p *progressState) reset() {
	p.mu.Lock()
	p.bitrateKbps, p.frame, p.outTime = 0, 0, 0
	p.lastAdvance = time.Time{}
	p.mu.Unlock()
}

func (p *progressState) set(bitrate float64, frame int64, out time.Duration) {
	p.mu.Lock()
	if bitrate > 0 {
		p.bitrateKbps = bitrate
	}
	advanced := false
	if frame > p.frame {
		p.frame = frame
		advanced = true
	}
	if out > p.outTime {
		p.outTime = out
		advanced = true
	}
	if advanced {
		p.lastAdvance = time.Now()
	}
	p.mu.Unlock()
}

func (p *progressState) get() (float64, int64, time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.bitrateKbps, p.frame, p.outTime
}

func (p *progressState) advanceAt() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastAdvance
}

// supervisor pemilik satu stream. Field tanpa mu hanya disentuh
// goroutine run(); shared (snap/log/progress) aman dibaca dari luar.
type supervisor struct {
	mgr      *Manager
	streamID int64

	cmdCh   chan command
	done    chan struct{} // ditutup saat goroutine run() selesai
	exitCh  chan exitEvent
	timerCh chan timerEvent
	liveCh  chan liveEvent

	// --- hanya goroutine run() ---
	state       Status
	generation  int64
	owner       string
	destID      int64
	staleDB     bool // status DB aktif dari boot sebelumnya, tanpa proses
	cfg         *runConfig
	runID       int64
	startedAt   time.Time
	retryCount  int
	nextRetryAt time.Time
	lastError   string
	proc        *procHandle
	attempt     int64
	timers      []*time.Timer
	// stallTimer timer watchdog tersendiri, diganti tiap cek:
	// rantai cek stall berjalan selama stream live (bisa berhari-
	// hari) dan tidak boleh menumpuk timer mati di s.timers.
	stallTimer *time.Timer

	// --- bersama, dijaga mu ---
	mu       sync.Mutex
	snap     Snapshot
	logs     *logRing
	progress progressState
}

func newSupervisor(m *Manager, streamID int64, name string, dbStatus Status,
	generation int64, owner string, destID int64, stopReason string) *supervisor {
	s := &supervisor{
		mgr:        m,
		streamID:   streamID,
		cmdCh:      make(chan command, 8),
		done:       make(chan struct{}),
		exitCh:     make(chan exitEvent, 4),
		timerCh:    make(chan timerEvent, 16),
		liveCh:     make(chan liveEvent, 4),
		state:      StatusStopped,
		generation: generation,
		owner:      owner,
		destID:     destID,
		logs:       newLogRing(m.opts.LogLines),
	}
	// Status aktif di DB saat supervisor lahir = sisa boot
	// sebelumnya yang lolos ReconcileBoot (tidak ada proses yang
	// kita kenal). Keadaan jujur in-memory stopped; DB tidak
	// ditulis ulang di sini, tapi start tidak ditolak karenanya
	// dan stop akan menuliskannya stopped. Lihat catatan paket.
	if dbStatus.Active() {
		s.staleDB = true
		s.lastError = "Status “" + string(dbStatus) +
			"” di database adalah sisa sebelum server restart; stream tidak berjalan."
	}
	if dbStatus == StatusFailed {
		// Kegagalan terakhir tetap terlihat sesudah restart sampai
		// user start lagi atau stop mengakui jadi stopped.
		s.state = StatusFailed
		s.lastError = stopReason
	}
	s.snap = Snapshot{
		StreamID:      streamID,
		Name:          name,
		Status:        s.state,
		Generation:    generation,
		Owner:         owner,
		DestinationID: destID,
		LastError:     s.lastError,
	}
	return s
}

// command mengirim perintah dan menunggu hasilnya. Dipanggil
// Manager saja. Supervisor yang sudah shutdown (balapan dengan
// perintah lain) mengembalikan ErrClosed, tidak menggantung.
func (s *supervisor) command(c command) cmdResult {
	c.reply = make(chan cmdResult, 1)
	select {
	case s.cmdCh <- c:
	case <-s.done:
		return cmdResult{snap: s.snapshot(), err: ErrClosed}
	}
	select {
	case res := <-c.reply:
		return res
	case <-s.done:
		// Shutdown membalas sebelum keluar; dahulukan balasan itu.
		select {
		case res := <-c.reply:
			return res
		default:
			return cmdResult{snap: s.snapshot(), err: ErrClosed}
		}
	}
}

// snapshot salinan keadaan sekarang (aman dari goroutine mana pun,
// termasuk sesudah supervisor ditutup).
func (s *supervisor) snapshot() Snapshot {
	s.mu.Lock()
	snap := s.snap
	s.mu.Unlock()
	snap.BitrateKbps, snap.Frame, snap.OutTime = s.progress.get()
	if !snap.Status.Active() {
		// Angka percobaan terakhir tidak basi tampil sesudah
		// stop/selesai/gagal: panel tidak boleh mengira media
		// masih mengalir.
		snap.BitrateKbps, snap.Frame, snap.OutTime = 0, 0, 0
	}
	if snap.Status.Active() && snap.StartedAt != nil {
		snap.Uptime = time.Since(*snap.StartedAt)
		if snap.Uptime < 0 {
			snap.Uptime = 0
		}
	}
	snap.Log = s.logs.tail(0)
	if snap.PlayOrder != nil {
		snap.PlayOrder = append([]string(nil), snap.PlayOrder...)
	}
	return snap
}

// refreshIdentity memperbarui nama/tujuan snapshot bersama dari DB
// untuk stream tidak aktif (edit saat stopped). Stream aktif tidak
// disentuh: snapshot run-nya beku (§12.6). Dipanggil Manager saja.
func (s *supervisor) refreshIdentity(name string, destID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.snap.Status.Active() {
		return
	}
	s.snap.Name = name
	s.snap.DestinationID = destID
}

// publishSnapshot memperbarui snapshot bersama dari keadaan
// supervisor dan menyiarkan event transisi. Hanya goroutine run().
func (s *supervisor) publishSnapshot(message string) {
	s.mu.Lock()
	snap := s.snap
	snap.Status = s.state
	snap.Generation = s.generation
	snap.Owner = s.owner
	if s.cfg != nil {
		snap.DestinationID = s.destID
	}
	// cfg nil (tidak aktif): DestinationID hasil refresh DB
	// dipertahankan, bukan destID run lama.
	snap.RetryCount = s.retryCount
	snap.LastError = s.lastError
	if s.state.Active() {
		snap.RunID = s.runID
	} else {
		snap.RunID = 0
	}
	snap.ScheduleID = nil
	if s.cfg != nil && s.cfg.scheduleID != nil {
		id := *s.cfg.scheduleID
		snap.ScheduleID = &id
	}
	if s.cfg != nil {
		// Nama + identitas tujuan run ini (beku sejak start).
		// Sesudah run berakhir cfg nil dan identitas terakhir
		// dipertahankan supaya manager bisa melepas klaimnya.
		snap.Name = s.cfg.streamName
		snap.destIdentity = s.cfg.destIdentity
	}
	if s.proc != nil {
		snap.PID = s.proc.pid
		attemptStart := s.proc.startedAt
		snap.AttemptStartedAt = &attemptStart
	} else {
		snap.PID = 0
		snap.AttemptStartedAt = nil
	}
	if s.cfg != nil && s.state.Active() {
		started := s.startedAt
		snap.StartedAt = &started
		snap.Loop = s.cfg.loop
		snap.PlayOrder = append([]string(nil), s.cfg.playOrder...)
	} else if !s.state.Active() {
		snap.StartedAt = nil
	}
	if s.state == StatusRetrying && !s.nextRetryAt.IsZero() {
		next := s.nextRetryAt
		snap.NextRetryAt = &next
	} else {
		snap.NextRetryAt = nil
	}
	s.snap = snap
	s.mu.Unlock()

	s.mgr.publish(Event{
		StreamID:   s.streamID,
		Status:     s.state,
		Generation: s.generation,
		At:         time.Now(),
		Message:    message,
		Snapshot:   s.snapshot(),
	})
}

// run loop supervisor: satu-satunya goroutine yang mengubah state
// dan menyentuh proses ffmpeg stream ini.
func (s *supervisor) run() {
	defer close(s.done)
	for {
		select {
		case c := <-s.cmdCh:
			if s.handleCommand(c) {
				return // shutdown
			}
		case ev := <-s.exitCh:
			s.handleExit(ev)
		case ev := <-s.timerCh:
			s.handleTimer(ev)
		case ev := <-s.liveCh:
			s.handleLive(ev)
		}
	}
}

// handleCommand memproses satu perintah; true = supervisor selesai
// (shutdown).
func (s *supervisor) handleCommand(c command) bool {
	switch c.kind {
	case cmdStart:
		c.reply <- cmdResult{snap: s.snapshot(), err: s.startRun(c.cfg)}
	case cmdRestart:
		err := s.restartRun(c.cfg)
		c.reply <- cmdResult{snap: s.snapshot(), err: err}
	case cmdStop:
		if c.expect != nil && !s.matchesExpectation(*c.expect) {
			// Run sudah berganti (restart/stop manual menang):
			// tolak sopan, run sekarang tidak disentuh.
			c.reply <- cmdResult{snap: s.snapshot(), err: ErrRunChanged}
			return false
		}
		s.stopRun(c.reason)
		c.reply <- cmdResult{snap: s.snapshot()}
	case cmdShutdown:
		if s.state.Active() {
			s.stopRun(c.reason)
		} else if s.staleDB {
			s.clearStale(c.reason)
		}
		s.cancelTimers()
		c.reply <- cmdResult{snap: s.snapshot()}
		return true
	}
	return false
}

// matchesExpectation true bila run yang sedang jalan masih persis
// run pada ekspektasi stop kondisional. Hanya goroutine run().
func (s *supervisor) matchesExpectation(expect StopExpectation) bool {
	if !s.state.Active() || s.generation != expect.Generation ||
		s.runID != expect.RunID || s.owner != expect.Owner {
		return false
	}
	if expect.ScheduleID != nil {
		if s.cfg == nil || s.cfg.scheduleID == nil ||
			*s.cfg.scheduleID != *expect.ScheduleID {
			return false
		}
	}
	return true
}

// startRun memulai run baru dari stopped/failed.
func (s *supervisor) startRun(cfg *runConfig) error {
	if s.state.Active() {
		return fmt.Errorf("%w (status %s). Stop dulu atau pakai restart",
			ErrAlreadyActive, s.state)
	}
	s.generation++
	s.cfg = cfg
	s.owner = cfg.owner
	s.destID = cfg.destID
	s.staleDB = false
	s.retryCount = 0
	s.lastError = ""
	s.startedAt = time.Now()
	s.progress.reset()

	runID, err := s.insertRun(cfg)
	if err != nil {
		// DB gagal mencatat run: jangan jalankan proses tanpa
		// riwayat. Generasi tetap naik (sudah terlanjur perintah
		// start), status kembali stopped.
		s.state = StatusStopped
		s.cfg = nil
		s.persist("", nil, nil)
		s.publishSnapshot("Gagal mencatat run")
		return fmt.Errorf("catat run stream: %w", err)
	}
	s.runID = runID
	// Run baru: waktu stop yang diubah untuk run lama tidak
	// berlaku lagi (Ubah Stop terikat run persisnya).
	if _, err := s.mgr.db.Exec(`UPDATE streams
		SET stop_at = NULL, stop_run_id = NULL WHERE id = ?`,
		s.streamID); err != nil {
		log.Printf("engine: bersihkan stop_at stream %d: %v", s.streamID, err)
	}
	s.logs.add("engine", fmt.Sprintf("Mulai live dari %s ke tujuan “%s” (pemilik %s).",
		cfg.sourceLabel, cfg.destName, cfg.owner))
	s.spawnAttempt()
	return nil
}

// restartRun menutup run sekarang lalu memulai run baru konfigurasi
// segar. Run lama ditutup dihentikan; generasi naik di stop dan di
// start, jadi tidak ada timer/proses lama yang bisa ikut campur.
func (s *supervisor) restartRun(cfg *runConfig) error {
	if s.state.Active() {
		s.stopRun("Restart manual")
	}
	return s.startRun(cfg)
}

// stopRun menghentikan run aktif sampai proses benar-benar mati.
// No-op sopan pada stopped; failed diakui jadi stopped; status basi
// DB ditulis stopped. Generasi naik di awal stop supaya timer,
// callback, dan event lama tidak bisa menghidupkan lagi.
func (s *supervisor) stopRun(reason string) {
	switch s.state {
	case StatusStopped:
		if s.staleDB {
			s.clearStale(reason)
		}
		return
	case StatusFailed:
		s.generation++
		s.state = StatusStopped
		s.cfg = nil
		s.lastError = ""
		s.retryCount = 0
		s.persist(reason, nil, ptrTime(time.Now()))
		s.logs.add("engine", "Status gagal diakui, stream berhenti.")
		s.publishSnapshot(reason)
		return
	}

	// starting / live / retrying.
	s.generation++
	s.cancelTimers()
	proc := s.proc
	if proc != nil {
		s.state = StatusStopping
		s.persist(reason, nil, nil)
		s.publishSnapshot("Menghentikan stream…")
		s.killProc(proc)
		s.proc = nil
	}
	s.closeRun("dihentikan", reason)
	s.state = StatusStopped
	s.cfg = nil
	s.lastError = ""
	s.retryCount = 0
	s.nextRetryAt = time.Time{}
	s.persist(reason, nil, ptrTime(time.Now()))
	s.logs.add("engine", "Stream berhenti: "+reason+".")
	s.publishSnapshot(reason)
}

// clearStale menulis status basi DB menjadi stopped (stop/shutdown
// pada stream yang tidak berjalan tapi DB-nya mengaku aktif).
func (s *supervisor) clearStale(reason string) {
	s.generation++
	s.staleDB = false
	s.lastError = ""
	s.persist(reason, nil, ptrTime(time.Now()))
	s.publishSnapshot(reason)
}

// spawnAttempt meluncurkan satu percobaan ffmpeg untuk cfg snapshot.
// Kegagalan meluncurkan diperlakukan sama seperti ffmpeg mati
// sendiri: retry backoff / failed.
func (s *supervisor) spawnAttempt() {
	cfg := s.cfg
	s.attempt++
	attempt := s.attempt
	s.state = StatusStarting
	s.nextRetryAt = time.Time{}
	s.progress.reset()
	s.persist("", ptrTime(s.startedAt), nil)

	proc, err := s.launch(cfg, attempt)
	if err != nil {
		s.handleFailure(fmt.Sprintf("ffmpeg gagal diluncurkan: %v",
			redactString(err.Error(), cfg.fullURL, cfg.streamKey)), 0)
		return
	}
	s.proc = proc
	s.publishSnapshot("Memulai stream…")
	// Timeout starting: RTMP yang menerima koneksi tapi tidak pernah
	// mengalirkan frame tidak boleh nyangkut starting selamanya.
	s.after(s.mgr.opts.StartTimeout, timerEvent{
		kind: "start-timeout", generation: s.generation, attempt: attempt,
	})
	// Timer stabil: hidup selama StableAfter mereset hitungan retry.
	s.after(s.mgr.opts.StableAfter, timerEvent{
		kind: "stable", generation: s.generation, attempt: attempt,
	})
}

// launchPipes ujung pipe proses ffmpeg yang dipegang induk:
// stdin untuk "q", stderr untuk dikuras ke ring, progress untuk
// dibaca angka -progress-nya.
type launchPipes struct {
	stdin     io.WriteCloser
	stderrR   *os.File
	progressR *os.File
}

func (p *launchPipes) closeAll() {
	p.stdin.Close()
	p.stderrR.Close()
	p.progressR.Close()
}

// buildCmd membangun perintah ffmpeg lengkap dengan pipe-nya,
// belum dijalankan. Terpisah dari launch supaya bentuk perintah
// (argumen + wiring pipe) bisa dites unit tanpa meluncurkan proses.
func (s *supervisor) buildCmd(cfg *runConfig) (*exec.Cmd, *launchPipes, []string, error) {
	args := []string{"-hide_banner"}
	args = append(args, s.mgr.opts.extraArgs...)
	args = append(args, "-nostats", "-progress", "pipe:1")
	var concatPaths []string
	cleanup := func() {
		for _, path := range concatPaths {
			removeFile(path)
		}
	}
	if cfg.isMuxing {
		// Muxing: video berputar terus (concat demuxer +
		// stream_loop -1), audio berurutan lewat concat FILTER,
		// digabung satu koneksi RTMP. Audio asli video dibuang.
		// Tiap file audio didecode SENDIRI lewat amovie lalu
		// dinormalisasi (48kHz, stereo, timestamp mulai 0) sebelum
		// concat filter: campuran codec mp3/wav/flac/m4a dan
		// sample rate/channel beda bunyi bersih. Concat DEMUXER
		// untuk audio tidak boleh dipakai: satu decoder untuk
		// semua entri merusak sambungan beda codec (noise/hilang).
		// amovie juga ditarik filtergraph seperlunya (tidak
		// men-decode semua lagu di depan seperti banyak -i).
		// Video tetap stream-copy tanpa encode ulang; audio
		// di-encode ulang AAC 48kHz.
		// Panjang satu attempt dibatasi -t: tanpa loop = total
		// durasi audio (audio habis = live selesai); loop = total
		// durasi x pengulangan daftar (target siklus ~24 jam,
		// instance amovie dibatasi), sesudah itu ffmpeg keluar
		// bersih dan supervisor memulai siklus berikutnya dalam
		// run yang sama (handleExit). Jadi audio tidak pernah
		// habis meninggalkan video bisu status live, berapa pun
		// lama live berjalan. BUKAN -shortest, yang dengan video
		// loop tak berujung bisa memotong di titik yang salah.
		videoList, err := writeConcatList(cfg.files)
		if err != nil {
			return nil, nil, nil, err
		}
		concatPaths = append(concatPaths, videoList)
		repeats := 1
		if cfg.loop {
			repeats = muxingRepeats(len(cfg.audioFiles), cfg.audioDuration,
				s.mgr.opts.muxingCycleTargetSeconds,
				s.mgr.opts.muxingMaxAudioInstances)
		}
		args = append(args, "-re", "-stream_loop", "-1",
			"-f", "concat", "-safe", "0", "-i", videoList)
		args = append(args,
			"-filter_complex", muxingAudioFilter(cfg.audioFiles, repeats),
			"-map", "0:v:0", "-map", "[aout]",
			"-c:v", "copy",
			"-c:a", "aac", "-b:a", "160k", "-ar", "48000", "-ac", "2")
		if cfg.audioDuration > 0 {
			args = append(args, "-t",
				fmt.Sprintf("%.3f", cfg.audioDuration*float64(repeats)))
		}
		args = append(args, "-f", "flv", cfg.fullURL)
	} else if cfg.isPlaylist {
		path, err := writeConcatList(cfg.files)
		if err != nil {
			return nil, nil, nil, err
		}
		concatPaths = append(concatPaths, path)
		args = append(args, "-re")
		if cfg.loop {
			args = append(args, "-stream_loop", "-1")
		}
		args = append(args, "-f", "concat", "-safe", "0", "-i", path)
		args = append(args,
			"-map", "0:v:0", "-map", "0:a:0?",
			"-c", "copy",
			"-f", "flv", cfg.fullURL)
	} else {
		args = append(args, "-re")
		if cfg.loop {
			args = append(args, "-stream_loop", "-1")
		}
		args = append(args, "-i", cfg.files[0])
		args = append(args,
			"-map", "0:v:0", "-map", "0:a:0?",
			"-c", "copy",
			"-f", "flv", cfg.fullURL)
	}

	cmd := exec.Command(s.mgr.opts.FFmpegPath, args...)
	setProcessGroup(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cleanup()
		return nil, nil, nil, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		stdin.Close()
		cleanup()
		return nil, nil, nil, err
	}
	progressR, progressW, err := os.Pipe()
	if err != nil {
		stdin.Close()
		stderrR.Close()
		stderrW.Close()
		cleanup()
		return nil, nil, nil, err
	}
	cmd.Stderr = stderrW
	// Progress ke stdout (pipe:1): stdout ffmpeg memang kosong
	// untuk output RTMP, dan ExtraFiles/fd 3 tidak didukung
	// Windows (os/exec menolak >3 file dengan EWINDOWS) sehingga
	// tiap start di Windows akan gagal meluncurkan.
	cmd.Stdout = progressW
	return cmd, &launchPipes{stdin: stdin, stderrR: stderrR, progressR: progressR},
		concatPaths, nil
}

// launch menjalankan perintah dari buildCmd di process group
// sendiri dan menyalakan goroutine penguras stderr/progress +
// koordinator Wait.
func (s *supervisor) launch(cfg *runConfig, attempt int64) (*procHandle, error) {
	cmd, pipes, concatPaths, err := s.buildCmd(cfg)
	if err != nil {
		return nil, err
	}
	stdin, stderrR, progressR := pipes.stdin, pipes.stderrR, pipes.progressR
	stderrW := cmd.Stderr.(*os.File)
	progressW := cmd.Stdout.(*os.File)

	if err := cmd.Start(); err != nil {
		pipes.closeAll()
		stderrW.Close()
		progressW.Close()
		removeFiles(concatPaths)
		return nil, err
	}
	// Ujung tulis pipe milik anak; tutup salinan induk supaya
	// pembaca melihat EOF saat anak mati.
	stderrW.Close()
	progressW.Close()

	proc := &procHandle{
		cmd:         cmd,
		stdin:       stdin,
		pid:         cmd.Process.Pid,
		generation:  s.generation,
		attempt:     attempt,
		concatPaths: concatPaths,
		startedAt:   time.Now(),
	}
	stderrDone := make(chan struct{})
	progressDone := make(chan struct{})
	go s.drainStderr(stderrR, cfg, stderrDone)
	go s.drainProgress(progressR, proc, progressDone)
	// Koordinator Wait: hanya menunggu dan melaporkan; tidak pernah
	// mengirim sinyal atau mengubah state. Event dikirim sesudah
	// kedua pipe terkuras habis, jadi log ekor (alasan gagal) utuh.
	go func() {
		waitErr := cmd.Wait()
		<-stderrDone
		<-progressDone
		s.exitCh <- exitEvent{
			generation:  proc.generation,
			attempt:     proc.attempt,
			err:         waitErr,
			concatPaths: concatPaths,
			endedAt:     time.Now(),
		}
	}()
	return proc, nil
}

// drainStderr menguras stderr terus-menerus ke ring buffer
// teredaksi. Tidak pernah memblokir ffmpeg: ring membuang baris
// tertua, baris tanpa newline dibatasi panjangnya.
func (s *supervisor) drainStderr(r *os.File, cfg *runConfig, done chan<- struct{}) {
	defer close(done)
	defer r.Close()
	red := newRedactor(cfg.fullURL, cfg.streamKey)
	buf := make([]byte, 32<<10)
	var line []byte
	emit := func(chunk []byte) {
		for _, b := range chunk {
			if b == '\n' {
				s.logs.add("ffmpeg", strings.TrimRight(string(line), "\r"))
				line = line[:0]
				continue
			}
			line = append(line, b)
			if len(line) >= 4096 {
				s.logs.add("ffmpeg", string(line))
				line = line[:0]
			}
		}
	}
	for {
		n, err := r.Read(buf)
		if n > 0 {
			emit(red.Write(buf[:n]))
		}
		if err != nil {
			break
		}
	}
	emit(red.Flush())
	if len(line) > 0 {
		s.logs.add("ffmpeg", strings.TrimRight(string(line), "\r"))
	}
}

// drainProgress membaca blok -progress (key=value, diakhiri baris
// progress=...) dan memperbarui angka snapshot. Frame pertama
// memberi tahu supervisor: starting → live.
func (s *supervisor) drainProgress(r *os.File, proc *procHandle, done chan<- struct{}) {
	defer close(done)
	defer r.Close()
	notified := false
	var frame int64
	var bitrate float64
	var out time.Duration
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4096), 64<<10)
	for sc.Scan() {
		key, value, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch key {
		case "frame":
			frame, _ = strconv.ParseInt(value, 10, 64)
		case "bitrate":
			bitrate = parseBitrateKbps(value)
		case "out_time_us", "out_time_ms":
			if us, err := strconv.ParseInt(value, 10, 64); err == nil && us > 0 {
				// out_time_ms di ffmpeg sebenarnya mikrodetik juga
				// (salah nama historis); keduanya diperlakukan sama.
				out = time.Duration(us) * time.Microsecond
			}
		case "progress":
			s.progress.set(bitrate, frame, out)
			if !notified && frame > 0 {
				notified = true
				select {
				case s.liveCh <- liveEvent{generation: proc.generation, attempt: proc.attempt}:
				default:
				}
			}
		}
	}
}

func parseBitrateKbps(v string) float64 {
	// Bentuk ffmpeg: "289.9kbits/s" atau "N/A".
	v = strings.TrimSuffix(v, "kbits/s")
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil {
		return 0
	}
	return f
}

// handleLive starting → live pada frame progress pertama attempt ini.
func (s *supervisor) handleLive(ev liveEvent) {
	if ev.generation != s.generation || s.proc == nil ||
		ev.attempt != s.proc.attempt || s.state != StatusStarting {
		return // basi
	}
	s.state = StatusLive
	s.persist("", nil, nil)
	s.logs.add("engine", "Stream live, media mengalir ke tujuan.")
	s.publishSnapshot("Stream live")
	// Watchdog stall mulai hanya sesudah live (starting dijaga
	// StartTimeout): cek berkala frame/out_time masih maju.
	s.afterStall(s.mgr.opts.ProgressStallTimeout, timerEvent{
		kind: "stall-check", generation: s.generation, attempt: ev.attempt,
	})
}

// handleExit ffmpeg mati sendiri (bukan karena stop kita: stop
// mengonsumsi event-nya sendiri di killProc).
func (s *supervisor) handleExit(ev exitEvent) {
	if s.proc == nil || ev.generation != s.generation ||
		ev.attempt != s.proc.attempt {
		removeFiles(ev.concatPaths)
		return // basi: proses generasi/attempt lama
	}
	proc := s.proc
	s.proc = nil
	removeFiles(ev.concatPaths)
	lived := ev.endedAt.Sub(proc.startedAt)

	if ev.err == nil && s.cfg.loop && s.cfg.isMuxing {
		// Siklus audio muxing loop habis (attempt dibatasi -t
		// sepanjang siklus): mulai siklus berikutnya sekarang
		// juga, run yang sama, tanpa backoff/retry. Ini yang
		// mencegah live bisu tanpa batas sesudah daftar audio
		// habis. Siklus yang berakhir nyaris seketika berulang
		// (durasi audio rusak) diperlakukan gagal supaya tidak
		// berputar panas meluncurkan ffmpeg.
		if lived < time.Second {
			s.handleFailure(
				"siklus audio muxing berakhir terlalu cepat; periksa file audio muxing ini",
				lived)
			return
		}
		s.cancelTimers()
		s.retryCount = 0
		s.logs.add("engine",
			"Siklus audio muxing selesai, memulai siklus berikutnya.")
		s.spawnAttempt()
		return
	}
	if ev.err == nil && !s.cfg.loop {
		// Selesai alami loop-off (keputusan §12.2): run selesai,
		// tanpa retry.
		s.cancelTimers()
		s.closeRun("selesai", "")
		s.state = StatusStopped
		s.cfg = nil
		s.lastError = ""
		s.retryCount = 0
		s.persist("Selesai memutar isi stream", nil, ptrTime(time.Now()))
		s.logs.add("engine", "Isi stream selesai diputar, live berakhir normal.")
		s.publishSnapshot("Selesai memutar isi stream")
		return
	}
	reason := s.exitReason(ev.err)
	s.handleFailure(reason, lived)
}

// exitReason alasan ringkas ffmpeg mati, dari baris log teredaksi
// terakhir. Tidak pernah memuat stream key.
func (s *supervisor) exitReason(err error) string {
	last := s.logs.lastFFmpegLine()
	if err == nil {
		// Exit 0 padahal loop menyala: tidak wajar, perlakukan gagal.
		if last != "" {
			return "ffmpeg berhenti sendiri padahal loop menyala: " + last
		}
		return "ffmpeg berhenti sendiri padahal loop menyala"
	}
	if last != "" {
		return "ffmpeg berhenti (" + err.Error() + "): " + last
	}
	return "ffmpeg berhenti: " + err.Error()
}

// handleFailure menjadwalkan retry backoff atau menyatakan failed.
// lived = lama attempt yang baru mati (0 untuk gagal meluncurkan).
func (s *supervisor) handleFailure(reason string, lived time.Duration) {
	s.cancelTimers()
	if lived >= s.mgr.opts.StableAfter {
		s.retryCount = 0
	}
	s.lastError = reason
	if s.retryCount < s.mgr.opts.MaxRetries {
		s.retryCount++
		delay := s.mgr.opts.backoffFor(s.retryCount)
		s.state = StatusRetrying
		s.nextRetryAt = time.Now().Add(delay)
		s.persist(reason, nil, nil)
		s.logs.add("engine", fmt.Sprintf(
			"Live terputus. Retry ke-%d dari %d dalam %s. Penyebab: %s",
			s.retryCount, s.mgr.opts.MaxRetries, delay.Round(time.Millisecond), reason))
		s.publishSnapshot("Live terputus, menunggu retry")
		s.after(delay, timerEvent{
			kind: "retry", generation: s.generation, retrySeq: s.retryCount,
		})
		return
	}
	s.state = StatusFailed
	s.nextRetryAt = time.Time{}
	s.closeRun("gagal", reason)
	s.cfg = nil
	s.persist(reason, nil, ptrTime(time.Now()))
	s.logs.add("engine", "Live gagal sesudah retry habis: "+reason)
	s.publishSnapshot("Live gagal")
}

// handleTimer timer retry/stabil/timeout-start. Yang generasinya
// basi (stop/start baru sudah lewat) diabaikan: inilah yang membuat
// stream tidak bangkit sesudah stop.
func (s *supervisor) handleTimer(ev timerEvent) {
	if ev.generation != s.generation {
		return
	}
	switch ev.kind {
	case "retry":
		if s.state != StatusRetrying || ev.retrySeq != s.retryCount || s.cfg == nil {
			return
		}
		s.logs.add("engine", fmt.Sprintf("Retry ke-%d: mencoba live lagi.", s.retryCount))
		s.spawnAttempt()
	case "stable":
		if s.state != StatusLive || s.proc == nil || ev.attempt != s.proc.attempt {
			return
		}
		if s.retryCount > 0 {
			s.retryCount = 0
			s.logs.add("engine", "Live stabil, hitungan retry direset.")
			s.publishSnapshot("Live stabil")
		}
	case "start-timeout":
		if s.state != StatusStarting || s.proc == nil || ev.attempt != s.proc.attempt {
			return
		}
		proc := s.proc
		s.logs.add("engine", "Tidak ada frame mengalir sesudah "+
			s.mgr.opts.StartTimeout.String()+", percobaan dihentikan untuk retry.")
		s.killProc(proc)
		s.proc = nil
		s.handleFailure("tujuan tidak menerima media (tidak ada frame mengalir dalam "+
			s.mgr.opts.StartTimeout.String()+")", time.Since(proc.startedAt))
	case "stall-check":
		// Watchdog: ffmpeg hidup tapi media berhenti mengalir
		// (frame/out_time tidak maju) — mis. koneksi RTMP macet
		// tanpa putus. Perlakukan seperti mati sendiri: bunuh,
		// retry backoff. Generasi/attempt basi (stop manual,
		// restart, percobaan baru) tidak memicu apa pun; stop
		// manual yang antre selama kill tetap menang sesudahnya.
		if s.state != StatusLive || s.proc == nil || ev.attempt != s.proc.attempt {
			return
		}
		timeout := s.mgr.opts.ProgressStallTimeout
		last := s.progress.advanceAt()
		if last.IsZero() {
			// Live tanpa catatan maju tidak seharusnya terjadi
			// (frame pertama mencatatnya); cek lagi nanti.
			s.afterStall(timeout, ev)
			return
		}
		if elapsed := time.Since(last); elapsed < timeout {
			s.afterStall(timeout-elapsed, ev)
			return
		}
		proc := s.proc
		reason := "media berhenti mengalir (frame tidak maju selama " +
			timeout.Round(time.Millisecond).String() + ")"
		s.logs.add("engine", "Watchdog: "+reason+", percobaan dihentikan untuk retry.")
		s.killProc(proc)
		s.proc = nil
		s.handleFailure(reason, time.Since(proc.startedAt))
	}
}

// killProc menghentikan proses sungguhan: "q" ke stdin, tunggu
// StopGrace, SIGTERM process group, tunggu TermGrace, SIGKILL
// process group, tunggu sampai Wait selesai. Kembali hanya sesudah
// proses benar-benar mati. Event exit attempt ini dikonsumsi di
// sini (bukan handleExit), event basi lain dibuang.
func (s *supervisor) killProc(proc *procHandle) {
	_, _ = io.WriteString(proc.stdin, "q\n")
	proc.stdin.Close()
	if s.waitExit(proc, s.mgr.opts.StopGrace) {
		return
	}
	signalProcessGroup(proc.pid, false)
	if s.waitExit(proc, s.mgr.opts.TermGrace) {
		return
	}
	signalProcessGroup(proc.pid, true)
	// SIGKILL tidak bisa ditolak; tunggu tanpa batas supaya status
	// stopped tidak pernah bohong. Praktisnya kembali sekejap.
	s.waitExit(proc, 0)
}

// waitExit menunggu event exit attempt ini; timeout <= 0 = tanpa
// batas. Event attempt lain (basi) dibuang sambil menunggu.
func (s *supervisor) waitExit(proc *procHandle, timeout time.Duration) bool {
	var timeoutCh <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		timeoutCh = t.C
	}
	for {
		select {
		case ev := <-s.exitCh:
			removeFiles(ev.concatPaths)
			if ev.attempt == proc.attempt && ev.generation == proc.generation {
				return true
			}
			// Event basi proses lama: abaikan, terus menunggu.
		case <-timeoutCh:
			return false
		}
	}
}

// after menjadwalkan timerEvent. Timer lama tidak wajib dibatalkan
// untuk kebenaran (generasi/attempt/seq menyaring yang basi), tapi
// cancelTimers membersihkan yang masih pending saat stop/gagal.
func (s *supervisor) after(d time.Duration, ev timerEvent) {
	s.timers = append(s.timers, time.AfterFunc(d, func() { s.sendTimer(ev) }))
}

// afterStall menjadwalkan cek watchdog berikutnya, menggantikan
// timer stall sebelumnya (rantai cek tidak menumpuk).
func (s *supervisor) afterStall(d time.Duration, ev timerEvent) {
	if s.stallTimer != nil {
		s.stallTimer.Stop()
	}
	s.stallTimer = time.AfterFunc(d, func() { s.sendTimer(ev) })
}

func (s *supervisor) sendTimer(ev timerEvent) {
	select {
	case s.timerCh <- ev:
	default:
		// Channel penuh hanya bila supervisor macet lama;
		// timer yang hilang lebih aman daripada goroutine
		// timer menumpuk. Retry yang hilang terlihat sebagai
		// retrying yang tidak jalan — catat.
		log.Printf("engine: timer %s stream %d terbuang (channel penuh)", ev.kind, s.streamID)
	}
}

func (s *supervisor) cancelTimers() {
	for _, t := range s.timers {
		t.Stop()
	}
	s.timers = nil
	if s.stallTimer != nil {
		s.stallTimer.Stop()
		s.stallTimer = nil
	}
}

// ---------- persistensi DB ----------

func ptrTime(t time.Time) *time.Time { return &t }

func formatTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

// persist menulis status/generasi/owner stream ke DB. started /
// stopped nil = kolom waktu itu tidak diubah. Kegagalan DB dicatat
// ke log server (tanpa key) dan tidak menghentikan supervisor:
// proses ffmpeg yang sedang live lebih penting daripada satu baris
// status, dan transisi berikutnya menulis ulang keadaan penuh.
func (s *supervisor) persist(reason string, started, stopped *time.Time) {
	_, err := s.mgr.db.Exec(`UPDATE streams SET
		status = ?, generation = ?, owner = ?, stop_reason = ?,
		last_started_at = COALESCE(?, last_started_at),
		last_stopped_at = COALESCE(?, last_stopped_at),
		updated_at = ?
		WHERE id = ?`,
		string(s.state), s.generation, s.owner, reason,
		formatTime(started), formatTime(stopped),
		time.Now().UTC().Format(time.RFC3339), s.streamID)
	if err != nil {
		log.Printf("engine: simpan status stream %d: %v", s.streamID, err)
	}
}

func (s *supervisor) insertRun(cfg *runConfig) (int64, error) {
	var scheduleID any
	if cfg.scheduleID != nil {
		scheduleID = *cfg.scheduleID
	}
	// stream_name snapshot nama saat run dibuat: riwayat tetap
	// terbaca sesudah stream diganti nama / dihapus (migrasi 0003).
	// folder/platform/mode/sumber ikut disnapshot (migrasi 0008)
	// untuk badge kartu riwayat.
	var folderID any
	if cfg.folderID > 0 {
		folderID = cfg.folderID
	}
	res, err := s.mgr.db.Exec(`INSERT INTO runs
		(stream_id, stream_name, schedule_id, owner, started_at, warning,
		 folder_id, platform, play_mode, source_label)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.streamID, cfg.streamName, scheduleID, cfg.owner,
		s.startedAt.UTC().Format(time.RFC3339),
		redactString(cfg.warning, cfg.fullURL, cfg.streamKey),
		folderID, cfg.platform, cfg.playMode, cfg.sourceLabel)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// closeRun menutup run sekarang dengan hasil + alasan teredaksi.
func (s *supervisor) closeRun(result, reason string) {
	if s.runID == 0 {
		return
	}
	if s.cfg != nil {
		reason = redactString(reason, s.cfg.fullURL, s.cfg.streamKey)
	}
	_, err := s.mgr.db.Exec(`UPDATE runs SET
		finished_at = ?, result = ?, error_message = ?
		WHERE id = ? AND result IS NULL`,
		time.Now().UTC().Format(time.RFC3339), result, reason, s.runID)
	if err != nil {
		log.Printf("engine: tutup run %d stream %d: %v", s.runID, s.streamID, err)
	}
	s.runID = 0
}

// muxingRepeats pengulangan daftar audio dalam satu siklus muxing
// mode loop: cukup sampai target durasi siklus (bawaan 24 jam),
// tapi instance amovie dalam filtergraph dibatasi (bawaan 256)
// supaya graph tidak membengkak untuk daftar pendek. Siklus
// berikutnya dimulai supervisor, jadi batas ini tidak membuat
// audio habis permanen.
func muxingRepeats(fileCount int, totalDuration, targetSeconds float64,
	maxInstances int) int {
	if fileCount <= 0 {
		return 1
	}
	if targetSeconds <= 0 {
		targetSeconds = 24 * 3600
	}
	if maxInstances <= 0 {
		maxInstances = 256
	}
	repeats := 1
	if totalDuration > 0 {
		repeats = int(targetSeconds/totalDuration) + 1
	}
	if maxRepeats := maxInstances / fileCount; repeats > maxRepeats {
		repeats = maxRepeats
	}
	if repeats < 1 {
		repeats = 1
	}
	return repeats
}

// muxingAudioFilter filtergraph audio muxing: tiap file (diulang
// repeats kali mode loop) didecode sendiri lewat amovie,
// dinormalisasi 48kHz/stereo/timestamp-0, lalu concat filter.
// Inilah normalisasi per file yang membuat campuran codec bunyi
// bersih; concat demuxer satu decoder tidak bisa.
func muxingAudioFilter(files []string, repeats int) string {
	if repeats < 1 {
		repeats = 1
	}
	var b strings.Builder
	n := 0
	for r := 0; r < repeats; r++ {
		for _, file := range files {
			fmt.Fprintf(&b,
				"amovie=%s,aresample=48000,"+
					"aformat=sample_fmts=fltp:channel_layouts=stereo,"+
					"asetpts=N/SR/TB[a%d];",
				escapeFilterPath(file), n)
			n++
		}
	}
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "[a%d]", i)
	}
	fmt.Fprintf(&b, "concat=n=%d:v=0:a=1[aout]", n)
	return b.String()
}

// escapeFilterPath meng-escape path untuk nilai opsi filter ffmpeg
// (amovie=<path>): dua lapis, lapis opsi filter lalu lapis
// filtergraph. Terbukti untuk path mengandung kutip tunggal, spasi,
// kurung siku, titik koma, titik dua (termasuk drive Windows),
// backslash, koma, dan sama-dengan.
func escapeFilterPath(path string) string {
	escape := func(s, chars string) string {
		var b strings.Builder
		for _, r := range s {
			if strings.ContainsRune(chars, r) {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	return escape(escape(path, "\\':"), "\\':;,[]= ")
}

// writeConcatList menulis file daftar concat demuxer sementara.
// Path absolut di dalam tanda kutip tunggal; kutip tunggal di nama
// file di-escape cara concat demuxer ('\”). File dihapus supervisor
// sesudah proses mati.

func writeConcatList(files []string) (string, error) {
	f, err := os.CreateTemp("", "gowanstream-concat-*.txt")
	if err != nil {
		return "", err
	}
	defer f.Close()
	for _, file := range files {
		escaped := strings.ReplaceAll(file, "'", `'\''`)
		if _, err := fmt.Fprintf(f, "file '%s'\n", escaped); err != nil {
			os.Remove(f.Name())
			return "", err
		}
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func removeFile(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}

func removeFiles(paths []string) {
	for _, path := range paths {
		removeFile(path)
	}
}
