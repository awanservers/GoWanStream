// Package engine adalah supervisor stream GoWanStream (desain §6,
// keputusan §12): satu goroutine supervisor per stream, semua
// perintah start/stop/restart masuk lewat channel ke supervisor itu,
// dan tidak ada goroutine lain yang menyentuh proses ffmpeg stream
// tersebut. Ini menghilangkan kelas bug race stop-start dan stream
// bangkit sendiri sesudah di-stop.
//
// Aturan inti:
//   - State machine stopped→starting→live→stopping→stopped, plus
//     retrying dan failed. Transisi hanya oleh supervisor dan
//     tersimpan ke DB (streams.status/generation/owner/...) tiap
//     berubah. Skema Task 2 sudah cukup; Task 6 tanpa migrasi baru.
//   - Nomor generasi persisten di streams.generation: tiap start
//     dan tiap stop menaikkannya. Timer retry/stabil/timeout,
//     callback progress, dan event proses mati membawa generasi
//     (plus nomor attempt); yang basi diabaikan. Stop saat starting,
//     saat retrying (backoff), tepat saat ffmpeg mati sendiri, dan
//     restart balapan stop semuanya terserialisasi di channel
//     supervisor: perintah diproses satu per satu, yang terakhir
//     yang berlaku, tidak pernah ada dua ffmpeg untuk satu stream.
//   - Satu ffmpeg per stream: playlist video lewat concat demuxer
//     (-stream_loop -1 bila loop), aset tunggal loop on/off, mode
//     acak diacak sekali saat start (loop mengulang urutan acak yang
//     sama, retry memakai urutan yang sama), -re untuk input file,
//     stream copy (-c copy) ke satu koneksi RTMP. Muxing: video
//     concat demuxer berputar + audio concat FILTER (tiap file audio
//     didecode sendiri lewat amovie lalu dinormalisasi 48kHz stereo,
//     jadi campuran mp3/wav/flac/m4a bunyi bersih — concat demuxer
//     satu decoder merusak audio beda codec) di-encode AAC.
//   - Konfigurasi snapshot saat start: sumber, urutan putar, tujuan,
//     URL, dan stream key dibekukan di memori supervisor. Edit
//     stream/playlist/tujuan saat live berlaku start berikutnya
//     (keputusan §12.6); retry tetap memakai snapshot lama, bukan
//     membaca ulang DB. Restart membaca konfigurasi segar.
//   - Stop sungguhan: "q" ke stdin ffmpeg, tunggu singkat, SIGTERM
//     ke process group, lalu SIGKILL. Status stopped hanya sesudah
//     proses benar-benar mati dan Wait selesai. Anak berjalan di
//     process group sendiri; Shutdown menghentikan semua stream.
//   - stderr dikuras terus ke ring buffer terbatas per stream
//     (tidak pernah memblokir ffmpeg), stream key diredaksi termasuk
//     yang terbelah antar-chunk baca dan URL RTMP utuh ber-key.
//     -progress dibaca dari stdout ffmpeg (pipe:1; fd tambahan
//     ExtraFiles tidak didukung Windows) untuk bitrate/frame/
//     out_time di snapshot.
//   - Retry: ffmpeg mati sendiri (exit != 0, atau exit 0 saat loop
//     menyala) → backoff 5/15/30/60/60 detik, maks 5 retry
//     berturut-turut; hidup stabil 5 menit mereset hitungan. Habis
//     → failed, run tercatat gagal. Selesai alami loop-off exit 0 =
//     run selesai tanpa retry (keputusan §12.2). Watchdog stall:
//     sesudah live, frame/out_time tidak maju selama
//     ProgressStallTimeout (bawaan 30 detik) diperlakukan sama
//     seperti mati sendiri (dibunuh lalu retry), supaya koneksi
//     RTMP macet tanpa putus tidak nyangkut live selamanya.
//   - Satu tujuan satu live bersamaan (keputusan §12.8), termasuk
//     stream lain yang masih starting/retrying. Klaim per identitas
//     tujuan efektif (hash URL ternormalisasi + stream key), jadi
//     baris tujuan dobel URL+key sama tetap bentrok; reservasi
//     klaim atomik di manager tanpa memegang kunci manager selama
//     perintah supervisor berjalan (restart stream bandel tidak
//     membekukan stream lain).
//   - Runs tercatat: tiap start membuat satu run (retry di dalamnya
//     bukan run baru), ditutup selesai/dihentikan/gagal + alasan
//     ringkas tanpa key. Restart menutup run lama lalu run baru.
//   - Validasi start menolak stream/sumber/tujuan tidak ada,
//     playlist kosong, aset bukan video, file sumber hilang, dan
//     stream key tidak bisa didekripsi — error jelas, tidak ada
//     proses, status tidak nyangkut starting. BELUM READY / item
//     tidak kompatibel BUKAN alasan engine menolak (peringatan +
//     konfirmasi urusan halaman Live Task 7, keputusan §12.7).
//   - Reconcile boot eksplisit (Task 9, reconcile.go): pemanggil
//     wajib menjalankan ReconcileBoot sekali sesudah New, sebelum
//     stream pertama disentuh dan sebelum tick scheduler pertama.
//     Status aktif basi ditulis stopped (generasi naik) dan run
//     terbuka basi ditutup 'dihentikan': alasan stopping yang
//     sudah tersimpan dipertahankan (crash di tengah stop manual/
//     hapus jadwal/restart manual tidak di-resume), sisanya
//     "Server berhenti" dan jadwal yang masih dalam jendelanya
//     dilanjutkan scheduler sisa durasi.
//     Supervisor baru tetap mulai dari keadaan in-memory stopped
//     sebagai pengaman kedua bila reconcile terlewat: status basi
//     tidak dianggap live dan tidak menolak start.
//
// API untuk Task 7 (halaman Live + SSE) dan Task 8 (scheduler):
//
//	mgr.Start(streamID, engine.OwnerManual)   // atau OwnerJadwal
//	mgr.StartWithOptions(streamID, engine.StartOptions{Owner: ..., ScheduleID: &id})
//	mgr.Stop(streamID)                        // no-op sopan bila sudah stopped
//	mgr.StopIfCurrent(streamID, reason, snap.Expectation())
//	                                          // stop kondisional scheduler:
//	                                          // ErrRunChanged bila run berganti
//	mgr.Restart(streamID, engine.OwnerManual) // konfigurasi segar
//	snap, err := mgr.Snapshot(streamID)       // status, generasi, owner,
//	                                          // uptime, bitrate, frame,
//	                                          // out_time, retry, log teredaksi
//	snaps, err := mgr.Snapshots()             // semua stream di DB
//	events, unsubscribe := mgr.Subscribe()     // event tiap transisi status
//	mgr.Shutdown(ctx)                         // stop semua + tutup supervisor
//
// Start/Restart kembali sesudah perintah diterima supervisor dan
// percobaan pertama diluncurkan (status starting, atau retrying bila
// peluncuran langsung gagal); hasil akhirnya terlihat lewat
// Snapshot/Subscribe. Error validasi/bentrok dikembalikan sinkron.
// Event hanya untuk transisi status (bukan tiap baris log/progress);
// halaman SSE menggabungkannya dengan Snapshot berkala untuk
// bitrate/log. Pengiriman event tidak memblokir supervisor:
// subscriber lambat melewatkan event dan wajib membaca Snapshot
// ulang (event membawa snapshot saat transisi sebagai petunjuk).
package engine

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/awanservers/GoWanStream/internal/destinations"
)

// Status stream (sama dengan CHECK streams.status di skema).
type Status string

const (
	StatusStopped  Status = "stopped"
	StatusStarting Status = "starting"
	StatusLive     Status = "live"
	StatusStopping Status = "stopping"
	StatusRetrying Status = "retrying"
	StatusFailed   Status = "failed"
)

// Active true bila stream sedang berusaha live (starting/live/
// retrying/stopping): start dobel dan tujuan sama ditolak selama ini.
func (s Status) Active() bool {
	switch s {
	case StatusStarting, StatusLive, StatusRetrying, StatusStopping:
		return true
	}
	return false
}

// Kepemilikan run (streams.owner / runs.owner, keputusan §12.1).
const (
	OwnerManual = "manual"
	OwnerJadwal = "jadwal"
)

var (
	ErrNotFound        = errors.New("stream tidak ditemukan")
	ErrAlreadyActive   = errors.New("stream sudah berjalan")
	ErrDestinationBusy = errors.New("tujuan sedang dipakai stream lain")
	ErrClosed          = errors.New("engine sudah dimatikan")
	// ErrRunChanged stop kondisional (StopIfCurrent) ditolak sopan:
	// run yang mau dihentikan sudah berganti (mis. restart manual
	// selesai selagi stop scheduler antre). Run baru tidak disentuh.
	ErrRunChanged = errors.New("run stream sudah berganti")
)

// ErrValidation pesan validasi start siap tampil ke user.
type ErrValidation struct{ Message string }

func (e *ErrValidation) Error() string { return e.Message }

// Options menyetel perilaku engine. Nilai nol = bawaan desain §6.
// Semua durasi bisa di-inject supaya tes retry/stabil/stop tidak
// menunggu menit.
type Options struct {
	// FFmpegPath binary ffmpeg (bawaan "ffmpeg" dari PATH).
	FFmpegPath string
	// Backoff jeda sebelum retry ke-1, ke-2, ...; entri terakhir
	// diulang bila retry melebihi panjang daftar.
	// Bawaan 5/15/30/60/60 detik.
	Backoff []time.Duration
	// MaxRetries maks retry berturut-turut sebelum failed.
	// Bawaan 5. Negatif = tanpa retry.
	MaxRetries int
	// StableAfter lama hidup stabil yang mereset hitungan retry.
	// Bawaan 5 menit.
	StableAfter time.Duration
	// StopGrace tunggu ffmpeg keluar sesudah "q" ke stdin.
	// Bawaan 5 detik.
	StopGrace time.Duration
	// TermGrace tunggu sesudah SIGTERM process group sebelum
	// SIGKILL. Bawaan 3 detik.
	TermGrace time.Duration
	// StartTimeout batas status starting tanpa frame progress
	// pertama; lewat = percobaan gagal dan di-retry. Bawaan 30 detik.
	StartTimeout time.Duration
	// ProgressStallTimeout batas sesudah live frame/out_time
	// -progress tidak maju; lewat = media dianggap berhenti
	// mengalir, percobaan dibunuh dan di-retry seperti ffmpeg mati
	// sendiri. Bawaan 30 detik (longgar: progress ffmpeg normal
	// datang sub-detik, stream sehat tidak tersentuh).
	ProgressStallTimeout time.Duration
	// LogLines kapasitas ring buffer log per stream. Bawaan 300.
	LogLines int
	// Shuffle pengacak urutan playlist mode acak (bawaan
	// math/rand/v2). Di-inject tes supaya deterministik.
	Shuffle func(n int, swap func(i, j int))

	// extraArgs argumen ffmpeg tambahan sesudah -hide_banner.
	// Hanya untuk tes (mis. -loglevel debug untuk stderr banjir);
	// tidak diekspos ke panel.
	extraArgs []string
	// muxingCycleTargetSeconds target durasi satu siklus audio
	// muxing mode loop sebelum supervisor memulai siklus berikutnya
	// (ffmpeg baru, run yang sama). Bawaan 24 jam. Hanya untuk tes
	// dipersingkat; tidak diekspos ke panel.
	muxingCycleTargetSeconds float64
	// muxingMaxAudioInstances batas instance amovie dalam satu
	// filtergraph muxing (pengulangan daftar audio mode loop).
	// Bawaan 256. Hanya untuk tes; tidak diekspos ke panel.
	muxingMaxAudioInstances int
}

func (o Options) withDefaults() Options {
	if o.FFmpegPath == "" {
		o.FFmpegPath = "ffmpeg"
	}
	if len(o.Backoff) == 0 {
		o.Backoff = []time.Duration{
			5 * time.Second, 15 * time.Second, 30 * time.Second,
			60 * time.Second, 60 * time.Second,
		}
	}
	if o.MaxRetries == 0 {
		o.MaxRetries = 5
	}
	if o.MaxRetries < 0 {
		o.MaxRetries = 0
	}
	if o.StableAfter <= 0 {
		o.StableAfter = 5 * time.Minute
	}
	if o.StopGrace <= 0 {
		o.StopGrace = 5 * time.Second
	}
	if o.TermGrace <= 0 {
		o.TermGrace = 3 * time.Second
	}
	if o.StartTimeout <= 0 {
		o.StartTimeout = 30 * time.Second
	}
	if o.ProgressStallTimeout <= 0 {
		o.ProgressStallTimeout = 30 * time.Second
	}
	if o.LogLines <= 0 {
		o.LogLines = 300
	}
	if o.Shuffle == nil {
		o.Shuffle = rand.Shuffle
	}
	if o.muxingCycleTargetSeconds <= 0 {
		o.muxingCycleTargetSeconds = 24 * 3600
	}
	if o.muxingMaxAudioInstances <= 0 {
		o.muxingMaxAudioInstances = 256
	}
	return o
}

func (o Options) backoffFor(retry int) time.Duration {
	// retry mulai 1.
	i := retry - 1
	if i >= len(o.Backoff) {
		i = len(o.Backoff) - 1
	}
	if i < 0 {
		i = 0
	}
	return o.Backoff[i]
}

// Snapshot keadaan satu stream untuk panel/SSE. Semua teks di sini
// sudah teredaksi dari stream key.
type Snapshot struct {
	StreamID      int64
	Name          string
	Status        Status
	Generation    int64
	Owner         string
	DestinationID int64
	// RunID run yang sedang jalan (runs.id), 0 bila tidak ada run
	// aktif. Bersama Generation+Owner jadi ekspektasi stop
	// kondisional StopIfCurrent.
	RunID int64
	// ScheduleID jadwal pemilik run yang sedang jalan, nil untuk
	// run manual / tidak ada run.
	ScheduleID *int64
	// StartedAt awal run ini (termasuk retry di dalamnya);
	// AttemptStartedAt awal percobaan ffmpeg yang sekarang.
	StartedAt        *time.Time
	AttemptStartedAt *time.Time
	// Uptime lama run berjalan sampai snapshot diambil (0 bila
	// tidak aktif).
	Uptime time.Duration
	// BitrateKbps/Frame/OutTime dari -progress percobaan sekarang.
	BitrateKbps float64
	Frame       int64
	OutTime     time.Duration
	// RetryCount retry berturut-turut yang sudah dijadwalkan run
	// ini; NextRetryAt jadwal percobaan berikutnya saat retrying.
	RetryCount  int
	NextRetryAt *time.Time
	// LastError alasan gagal/retry terakhir (teredaksi), kosong
	// bila belum ada.
	LastError string
	// PID proses ffmpeg sekarang, 0 bila tidak ada proses.
	PID int
	// Loop dan PlayOrder (nama file urutan putar snapshot start;
	// mode acak = urutan acak yang sedang dipakai).
	Loop      bool
	PlayOrder []string
	// Log baris terakhir ring buffer (teredaksi).
	Log []LogLine

	// YouTubeVideoID/YouTubeChannelName badge + tautan video run
	// YouTube API yang sedang/terakhir jalan; kosong run manual.
	YouTubeVideoID     string
	YouTubeChannelName string

	// destIdentity identitas tujuan efektif run terakhir (hash,
	// lihat destinationIdentity) untuk klaim satu-tujuan-satu-live.
	// Internal: tidak ditampilkan ke panel.
	destIdentity string
}

// Event transisi status satu stream untuk SSE.
type Event struct {
	StreamID   int64
	Status     Status
	Generation int64
	At         time.Time
	Message    string
	Snapshot   Snapshot
}

// StartOptions pilihan start/restart. Owner wajib OwnerManual atau
// OwnerJadwal; ScheduleID dicatat ke runs.schedule_id bila ada
// (scheduler Task 8). Warning peringatan kesiapan (BELUM READY /
// playlist tidak kompatibel) yang berlaku saat start: dicatat ke
// runs.warning supaya riwayat jujur, terutama start jadwal yang
// berjalan tanpa konfirmasi manual (keputusan §12.7). Pemanggil
// bertanggung jawab isinya tanpa stream key (peringatan streams.
// Warnings memang tidak pernah memuat key).
type StartOptions struct {
	Owner      string
	ScheduleID *int64
	Warning    string
	// PlayMode menimpa mode putar stream untuk run ini (jadwal);
	// kosong = ikut streams.play_mode.
	PlayMode string
}

// Mode putar (sama dengan streams.play_mode).
const (
	PlayLoopUrut  = "loop-urut"
	PlayLoopAcak  = "loop-acak"
	PlayTanpaLoop = "tanpa-loop"
)

// runConfig snapshot konfigurasi satu run: dibekukan saat start,
// retry memakai ini apa adanya (edit DB berlaku start berikutnya).
// streamKey hanya hidup di memori supervisor; tidak pernah masuk
// snapshot/log/error.
type runConfig struct {
	streamID   int64
	streamName string
	isPlaylist bool
	isMuxing   bool
	files      []string // path absolut urutan putar (sisi video)
	audioFiles []string // muxing: path absolut urutan audio
	playOrder  []string // nama file saja, untuk snapshot
	playMode   string
	loop       bool // playMode != tanpa-loop
	// audioDuration total durasi audio muxing (detik) satu putaran
	// daftar audio: output dibatasi -t sebesar ini (tanpa loop) atau
	// kelipatannya (loop, satu siklus), bukan -shortest. Selalu
	// terisi saat loadConfig (DB atau ffprobe) untuk muxing.
	audioDuration float64
	destID        int64
	destName      string
	platform      string
	folderID      int64 // folder live snapshot riwayat (jadwal/sesi)
	// destIdentity hash identitas tujuan efektif (URL
	// ternormalisasi + stream key) untuk klaim manager; key
	// plaintext tidak pernah jadi kunci map/log.
	destIdentity string
	rtmpURL      string
	streamKey    string
	fullURL      string // rtmpURL + "/" + streamKey
	owner        string
	scheduleID   *int64
	warning      string
	sourceLabel  string
	// yt konfigurasi YouTube API run ini; nil = tujuan manual
	// tahap 1. ytSession terisi sesudah preparer membuat broadcast
	// (sebelum ffmpeg); rtmpURL/streamKey/fullURL lalu menunjuk
	// ingestion API, bukan tujuan placeholder.
	yt              *YouTubeRunRequest
	ytSession       YouTubeSession
	ytGoLiveStarted bool
	ytGoLiveCancel  context.CancelFunc
}

// destinationIdentity identitas tujuan efektif untuk aturan satu
// tujuan satu live (§12.8): hash SHA-256 dari URL ternormalisasi +
// stream key. Dua baris tujuan berbeda dengan URL+key sama adalah
// tujuan yang sama di platform (dua publisher key sama saling
// menendang), jadi klaim per destination_id saja tidak cukup; URL
// sama key beda (channel beda) dan key sama URL beda (server beda)
// menghasilkan identitas beda dan boleh bersamaan. Normalisasi:
// skema/host huruf kecil, slash ekor path dibuang, port
// dinormalisasi numerik (nol depan seperti :01935/:0443 diterima
// ValidateRTMP dan menunjuk port efektif yang sama) lalu port
// bawaan skema (rtmp 1935, rtmps 443) dibuang. Hasilnya hash:
// key plaintext tidak disimpan sebagai kunci klaim.
func destinationIdentity(normalizedURL, streamKey string) string {
	if u, err := url.Parse(normalizedURL); err == nil {
		u.Scheme = strings.ToLower(u.Scheme)
		host := strings.ToLower(u.Hostname())
		// Host tanpa port: IPv6 perlu kurung siku lagi.
		bareHost := host
		if strings.Contains(host, ":") {
			bareHost = "[" + host + "]"
		}
		switch portStr := u.Port(); {
		case portStr == "" && strings.HasSuffix(u.Host, ":"):
			// Port kosong sesudah titik dua: ditolak ValidateRTMP,
			// pertahankan apa adanya, jangan gabung dengan tanpa port.
			u.Host = strings.ToLower(u.Host)
		case portStr == "":
			u.Host = bareHost
		default:
			if port, err := strconv.Atoi(portStr); err == nil {
				if (u.Scheme == "rtmp" && port == 1935) ||
					(u.Scheme == "rtmps" && port == 443) {
					u.Host = bareHost
				} else {
					// JoinHostPort menulis port kanonik tanpa nol
					// depan dan mengurung IPv6 dengan benar.
					u.Host = net.JoinHostPort(host, strconv.Itoa(port))
				}
			} else {
				u.Host = strings.ToLower(u.Host)
			}
		}
		u.Path = strings.TrimRight(u.Path, "/")
		normalizedURL = u.String()
	}
	sum := sha256.Sum256([]byte(normalizedURL + "\x00" + streamKey))
	return hex.EncodeToString(sum[:])
}

// claim klaim satu identitas tujuan oleh satu stream. pending =
// reservasi start/restart yang perintahnya sedang berjalan di
// supervisor (klaim sudah berlaku, generasi final belum diketahui);
// token membedakan reservasi ini dari klaim lain supaya rollback
// hanya melepas klaim sendiri.
type claim struct {
	streamID   int64
	generation int64
	token      uint64
	pending    bool
}

// Manager pemilik semua supervisor stream. Aman dipakai bersamaan
// dari handler HTTP dan scheduler.
type Manager struct {
	db       *sql.DB
	dataDir  string
	dests    *destinations.Store
	opts     Options
	ffmpegOK bool
	youtube  YouTubePreparer

	mu     sync.Mutex
	sups   map[int64]*supervisor
	claims map[string]claim // identitas tujuan -> stream pemakai
	// claimSeq token reservasi klaim (lihat claim).
	claimSeq uint64
	// opMu kunci operasi per stream: start/stop/restart stream yang
	// sama terserialisasi penuh, stream lain tidak ikut menunggu.
	// Urutan kunci selalu opMu -> mu; supervisor tidak mengambil
	// keduanya, jadi tidak ada deadlock dan mu tidak pernah dipegang
	// selama roundtrip perintah supervisor (restart ffmpeg bandel
	// bisa memakan grace penuh tanpa membekukan manager).
	opMu   map[int64]*sync.Mutex
	closed bool
	// reconciled ReconcileBoot sudah jalan (sekali saat boot).
	reconciled bool

	subMu sync.Mutex
	subs  map[chan Event]struct{}
}

// New membuat Manager di atas database yang sudah dimigrasi.
// Supervisor per stream dibuat malas saat stream pertama disentuh
// (Start/Stop/Snapshot). Status basi boot sebelumnya TIDAK
// dibersihkan di sini: panggil ReconcileBoot sekali sesudah New,
// sebelum stream pertama disentuh (lihat reconcile.go).
func New(database *sql.DB, dataDir string, dests *destinations.Store, opts Options) (*Manager, error) {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("folder data %q: %w", dataDir, err)
	}
	opts = opts.withDefaults()
	_, lookErr := exec.LookPath(opts.FFmpegPath)
	return &Manager{
		db:       database,
		dataDir:  abs,
		dests:    dests,
		opts:     opts,
		ffmpegOK: lookErr == nil,
		sups:     map[int64]*supervisor{},
		claims:   map[string]claim{},
		opMu:     map[int64]*sync.Mutex{},
		subs:     map[chan Event]struct{}{},
	}, nil
}

// Start memulai stream dengan kepemilikan owner (OwnerManual /
// OwnerJadwal). Lihat catatan paket untuk semantik kembali/error.
func (m *Manager) Start(streamID int64, owner string) error {
	return m.StartWithOptions(streamID, StartOptions{Owner: owner})
}

// StartWithOptions seperti Start, dengan schedule_id untuk runs.
func (m *Manager) StartWithOptions(streamID int64, so StartOptions) error {
	return m.startOrRestart(streamID, so, false)
}

// Restart menghentikan run sekarang (bila ada, run lama ditutup
// dihentikan) lalu memulai run baru dengan konfigurasi segar dari
// DB. Pada stream stopped/failed sama dengan Start. Bila
// konfigurasi segar tidak valid atau tujuannya bentrok, error
// dikembalikan dan run lama TIDAK dihentikan.
func (m *Manager) Restart(streamID int64, owner string) error {
	return m.startOrRestart(streamID, StartOptions{Owner: owner}, true)
}

// RestartWithOptions seperti Restart, dengan schedule_id untuk runs.
func (m *Manager) RestartWithOptions(streamID int64, so StartOptions) error {
	return m.startOrRestart(streamID, so, true)
}

// opMutex kunci operasi satu stream (dibuat malas, hidup selama
// manager; jumlahnya sebatas jumlah stream yang pernah disentuh).
func (m *Manager) opMutex(streamID int64) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	op, ok := m.opMu[streamID]
	if !ok {
		op = &sync.Mutex{}
		m.opMu[streamID] = op
	}
	return op
}

func (m *Manager) startOrRestart(streamID int64, so StartOptions, restart bool) error {
	if so.Owner != OwnerManual && so.Owner != OwnerJadwal {
		return &ErrValidation{"Kepemilikan run harus manual atau jadwal."}
	}
	// Serialisasi per stream saja: start/stop/restart stream ini
	// antre di sini, stream lain bebas. Kunci manager (m.mu) hanya
	// dipegang sebentar untuk reservasi klaim tujuan yang atomik —
	// TIDAK selama roundtrip perintah supervisor, karena restart
	// membunuh ffmpeg lama dulu (grace penuh bila bandel) dan itu
	// tidak boleh membekukan Snapshot/Start/Stop stream lain.
	op := m.opMutex(streamID)
	op.Lock()
	defer op.Unlock()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrClosed
	}
	sup, err := m.supervisorLocked(streamID)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	cfg, err := m.loadConfig(streamID, so)
	if err != nil {
		return err
	}
	before := sup.snapshot()

	// Reservasi klaim atomik: sejak baris ini tujuan efektif cfg
	// terlarang untuk stream lain, termasuk selama perintah restart
	// masih membunuh proses lama. Dua start balapan ke identitas
	// sama: tepat satu reservasi yang menang.
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrClosed
	}
	if other, busy := m.claimConflictLocked(cfg.destIdentity, streamID); busy {
		m.mu.Unlock()
		return fmt.Errorf("%w: tujuan “%s” sedang dipakai stream “%s”. Stop stream itu dulu atau pilih tujuan lain",
			ErrDestinationBusy, cfg.destName, other)
	}
	prev, hadPrev := m.claims[cfg.destIdentity]
	m.claimSeq++
	token := m.claimSeq
	m.claims[cfg.destIdentity] = claim{streamID: streamID, token: token, pending: true}
	m.mu.Unlock()

	kind := cmdStart
	if restart {
		kind = cmdRestart
	}
	res := sup.command(command{kind: kind, cfg: cfg})

	m.mu.Lock()
	defer m.mu.Unlock()
	if res.err != nil {
		// Rollback reservasi sendiri (token cocok). Klaim lama
		// dipulihkan hanya bila run lama memang masih aktif di
		// identitas yang sama (mis. start dobel ditolak
		// ErrAlreadyActive); selain itu klaim dilepas supaya tidak
		// bocor (restart yang gagal sesudah run lama berhenti,
		// shutdown balapan, dst).
		if cur, ok := m.claims[cfg.destIdentity]; ok && cur.token == token {
			snap := sup.snapshot()
			if hadPrev && !prev.pending && prev.streamID == streamID &&
				snap.Status.Active() && snap.destIdentity == cfg.destIdentity {
				m.claims[cfg.destIdentity] = prev
			} else {
				delete(m.claims, cfg.destIdentity)
			}
		}
		return res.err
	}
	if cur, ok := m.claims[cfg.destIdentity]; ok && cur.token == token {
		m.claims[cfg.destIdentity] = claim{
			streamID: streamID, generation: res.snap.Generation, token: token,
		}
	}
	// Restart pindah tujuan: lepas klaim identitas lama milik
	// stream ini supaya stream lain bisa memakai tujuan lama.
	if before.destIdentity != "" && before.destIdentity != cfg.destIdentity {
		if cur, ok := m.claims[before.destIdentity]; ok &&
			cur.streamID == streamID && !cur.pending {
			delete(m.claims, before.destIdentity)
		}
	}
	return nil
}

// claimConflictLocked melaporkan nama stream lain yang sedang aktif
// (atau sedang mereservasi lewat start/restart yang berjalan)
// memakai identitas tujuan ini. Klaim basi (stream-nya sudah tidak
// aktif atau sudah pindah identitas) dibersihkan di tempat: klaim
// tidak perlu dilepas supervisor saat run selesai alami/gagal.
// Reservasi pending tidak pernah dianggap basi. Pemanggil memegang
// m.mu; snapshot supervisor memakai kunci supervisor sendiri dan
// supervisor tidak pernah mengambil m.mu, jadi tidak deadlock.
func (m *Manager) claimConflictLocked(identity string, selfID int64) (string, bool) {
	c, ok := m.claims[identity]
	if !ok || c.streamID == selfID {
		return "", false
	}
	sup, supOK := m.sups[c.streamID]
	if c.pending {
		if supOK {
			return sup.snapshot().Name, true
		}
		return "stream lain", true
	}
	if !supOK {
		delete(m.claims, identity)
		return "", false
	}
	snap := sup.snapshot()
	if !snap.Status.Active() || snap.destIdentity != identity {
		delete(m.claims, identity)
		return "", false
	}
	return snap.Name, true
}

// Stop menghentikan stream dan kembali hanya sesudah proses ffmpeg
// benar-benar mati (atau sesudah dipastikan tidak ada proses).
// Stop pada stream yang sudah stopped adalah no-op sopan (nil);
// stop pada failed mengakui kegagalan menjadi stopped.
func (m *Manager) Stop(streamID int64) error {
	return m.stop(streamID, "Dihentikan manual", nil)
}

// StopWithReason seperti Stop, tapi alasan tercatat apa adanya di
// runs.error_message + streams.stop_reason. Scheduler (Task 8)
// memakainya supaya stop karena durasi jadwal habis / jadwal
// dinonaktifkan / dihapus bisa dibedakan dari stop manual: stop
// manual menang atas jadwal (keputusan §12.1), stop scheduler
// tidak. Alasan kosong memakai alasan manual.
func (m *Manager) StopWithReason(streamID int64, reason string) error {
	if strings.TrimSpace(reason) == "" {
		reason = "Dihentikan manual"
	}
	return m.stop(streamID, reason, nil)
}

// StopExpectation identitas run yang diharapkan masih jalan saat
// stop kondisional dieksekusi: generasi + run + owner (dan jadwal
// pemiliknya bila ScheduleID terisi). Diambil dari Snapshot run itu.
type StopExpectation struct {
	Generation int64
	RunID      int64
	Owner      string
	ScheduleID *int64
}

// Expectation ekspektasi stop kondisional untuk run pada snapshot ini.
func (snap Snapshot) Expectation() StopExpectation {
	return StopExpectation{
		Generation: snap.Generation, RunID: snap.RunID,
		Owner: snap.Owner, ScheduleID: snap.ScheduleID,
	}
}

// StopIfCurrent menghentikan stream hanya bila run yang sedang
// jalan masih persis run pada ekspektasi (generasi/run/owner/jadwal
// sama). Pemeriksaan dan stop atomik terhadap start/stop/restart
// lain: perintah membawa ekspektasi ke supervisor dan supervisor
// menolak sopan dengan ErrRunChanged bila run sudah berganti —
// mis. restart manual yang selesai selagi stop scheduler antre di
// belakangnya tidak ikut dibunuh (stop manual menang, §12.1).
// Scheduler wajib memakai ini, bukan StopWithReason, untuk stop
// durasi habis / nonaktif / hapus.
func (m *Manager) StopIfCurrent(streamID int64, reason string,
	expect StopExpectation) error {
	if strings.TrimSpace(reason) == "" {
		reason = "Dihentikan manual"
	}
	return m.stop(streamID, reason, &expect)
}

func (m *Manager) stop(streamID int64, reason string,
	expect *StopExpectation) error {
	// Antre di belakang start/restart stream yang sama (urutan
	// perintah stream sama tetap benar), stream lain bebas.
	op := m.opMutex(streamID)
	op.Lock()
	defer op.Unlock()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrClosed
	}
	sup, err := m.supervisorLocked(streamID)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	before := sup.snapshot()
	res := sup.command(command{kind: cmdStop, reason: reason, expect: expect})
	if res.err != nil {
		return res.err
	}
	// Lepas klaim identitas tujuan run yang baru dihentikan, hanya
	// bila klaim itu masih milik generasi tersebut.
	m.mu.Lock()
	if c, ok := m.claims[before.destIdentity]; ok &&
		c.streamID == streamID && !c.pending &&
		c.generation == before.Generation {
		delete(m.claims, before.destIdentity)
	}
	m.mu.Unlock()
	return nil
}

// Snapshot keadaan stream saat ini. Stream yang belum pernah
// disentuh sejak boot dilaporkan stopped (tidak ada proses),
// apa pun status basi di DB. Stream tidak aktif: nama/tujuan
// dibaca segar dari DB (edit saat stopped langsung terlihat) dan
// stream yang sudah dihapus mengembalikan ErrNotFound, bukan
// snapshot lama. Stream aktif melaporkan snapshot run-nya
// (konfigurasi beku §12.6).
func (m *Manager) Snapshot(streamID int64) (Snapshot, error) {
	m.mu.Lock()
	sup, ok := m.sups[streamID]
	if !ok && m.closed {
		// Sesudah shutdown jangan lahirkan goroutine supervisor
		// baru hanya untuk membaca status.
		m.mu.Unlock()
		return m.snapshotFromDB(streamID)
	}
	if !ok {
		var err error
		sup, err = m.supervisorLocked(streamID)
		if err != nil {
			m.mu.Unlock()
			return Snapshot{}, err
		}
	}
	m.mu.Unlock()

	snap := sup.snapshot()
	if snap.Status.Active() {
		return snap, nil
	}
	var name string
	var destID int64
	err := m.db.QueryRow(`SELECT name, destination_id FROM streams WHERE id = ?`,
		streamID).Scan(&name, &destID)
	if errors.Is(err, sql.ErrNoRows) {
		return Snapshot{}, ErrNotFound
	}
	if err != nil {
		return Snapshot{}, err
	}
	sup.refreshIdentity(name, destID)
	snap.Name = name
	snap.DestinationID = destID
	return snap, nil
}

// snapshotFromDB snapshot tanpa supervisor (engine sudah shutdown
// dan stream belum pernah disentuh): status aktif DB dilaporkan
// stopped jujur, failed tetap failed.
func (m *Manager) snapshotFromDB(streamID int64) (Snapshot, error) {
	var name, status, owner, reason string
	var generation, destID int64
	err := m.db.QueryRow(`SELECT name, status, generation, owner,
		destination_id, stop_reason FROM streams WHERE id = ?`, streamID).
		Scan(&name, &status, &generation, &owner, &destID, &reason)
	if errors.Is(err, sql.ErrNoRows) {
		return Snapshot{}, ErrNotFound
	}
	if err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{
		StreamID: streamID, Name: name, Status: StatusStopped,
		Generation: generation, Owner: owner, DestinationID: destID,
	}
	switch Status(status) {
	case StatusFailed:
		snap.Status = StatusFailed
		snap.LastError = reason
	case StatusStopped:
		snap.LastError = reason
	default:
		snap.LastError = "Status “" + status +
			"” di database adalah sisa sebelum server restart; stream tidak berjalan."
	}
	return snap, nil
}

// Snapshots keadaan semua stream di DB, urut nama.
func (m *Manager) Snapshots() ([]Snapshot, error) {
	rows, err := m.db.Query(`SELECT id FROM streams ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	out := make([]Snapshot, 0, len(ids))
	for _, id := range ids {
		snap, err := m.Snapshot(id)
		if errors.Is(err, ErrNotFound) {
			continue // terhapus di antara daftar dan baca
		}
		if err != nil {
			return nil, err
		}
		out = append(out, snap)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].StreamID < out[j].StreamID
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// Subscribe mendaftarkan penerima event transisi status semua
// stream. Channel berbuffer; subscriber lambat melewatkan event
// (supervisor tidak pernah menunggu) dan harus membaca Snapshot
// ulang. Panggil unsubscribe saat selesai (mis. koneksi SSE putus).
func (m *Manager) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 64)
	m.subMu.Lock()
	m.subs[ch] = struct{}{}
	m.subMu.Unlock()
	return ch, func() {
		m.subMu.Lock()
		delete(m.subs, ch)
		m.subMu.Unlock()
	}
}

func (m *Manager) publish(ev Event) {
	m.subMu.Lock()
	defer m.subMu.Unlock()
	for ch := range m.subs {
		select {
		case ch <- ev:
		default: // subscriber lambat: lewatkan, snapshot yang benar
		}
	}
}

// Shutdown menghentikan semua stream bersih (proses mati, run
// ditutup dihentikan, status DB stopped) lalu menutup supervisor.
// Sesudah Shutdown, Start/Stop/Restart mengembalikan ErrClosed;
// Snapshot tetap bisa dibaca. Idempoten. Bila ctx habis sebelum
// semua berhenti, error ctx dikembalikan dan stream yang belum
// berhenti tetap diusahakan supervisor-nya (SIGKILL adalah langkah
// terakhir stop, jadi ini praktis hanya soal batas waktu pemanggil).
func (m *Manager) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	sups := make([]*supervisor, 0, len(m.sups))
	for _, sup := range m.sups {
		sups = append(sups, sup)
	}
	m.mu.Unlock()

	done := make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		for _, sup := range sups {
			wg.Add(1)
			go func(sup *supervisor) {
				defer wg.Done()
				sup.command(command{kind: cmdShutdown, reason: "Server berhenti"})
			}(sup)
		}
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// supervisorLocked mengembalikan supervisor stream, membuatnya
// (goroutine baru) bila belum ada. Pemanggil memegang m.mu.
func (m *Manager) supervisorLocked(streamID int64) (*supervisor, error) {
	if sup, ok := m.sups[streamID]; ok {
		return sup, nil
	}
	var name, status, owner, reason string
	var generation, destID int64
	err := m.db.QueryRow(`SELECT name, status, generation, owner, destination_id,
		stop_reason FROM streams WHERE id = ?`, streamID).
		Scan(&name, &status, &generation, &owner, &destID, &reason)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sup := newSupervisor(m, streamID, name, Status(status), generation, owner, destID, reason)
	m.sups[streamID] = sup
	go sup.run()
	return sup, nil
}

// loadConfig membaca + memvalidasi konfigurasi stream dari DB dan
// membekukannya jadi snapshot run. Semua kegagalan validasi adalah
// ErrValidation berpesan jelas; tidak ada proses yang diluncurkan
// dan status tidak berubah karenanya.
func (m *Manager) loadConfig(streamID int64, so StartOptions) (*runConfig, error) {
	if !m.ffmpegOK {
		// Periksa ulang: ffmpeg mungkin baru dipasang sesudah boot.
		if _, err := exec.LookPath(m.opts.FFmpegPath); err != nil {
			return nil, &ErrValidation{"ffmpeg tidak ditemukan di server. Pasang ffmpeg lalu coba lagi."}
		}
		m.ffmpegOK = true
	}
	var name, streamMode string
	var assetID, playlistID, streamFolder sql.NullInt64
	var destID int64
	var ytEnabled, ytAds int
	var ytChannel, ytThumbAsset, ytTitlePL, ytThumbPL, ytKids sql.NullInt64
	var ytReq YouTubeRunRequest
	err := m.db.QueryRow(`SELECT name, asset_id, playlist_id, destination_id, play_mode, folder_id,
		yt_enabled, yt_channel_id, yt_title, yt_description, yt_category_id,
		yt_privacy, yt_tags, yt_thumbnail_asset_id, yt_title_playlist_id,
		yt_thumbnail_playlist_id, yt_ai_disclosure, yt_made_for_kids,
		yt_ads_enabled, yt_ads_interval_minutes
		FROM streams WHERE id = ?`, streamID).
		Scan(&name, &assetID, &playlistID, &destID, &streamMode, &streamFolder,
			&ytEnabled, &ytChannel, &ytReq.Title, &ytReq.Description,
			&ytReq.CategoryID, &ytReq.Privacy, &ytReq.Tags, &ytThumbAsset,
			&ytTitlePL, &ytThumbPL, &ytReq.AIDisclosure, &ytKids,
			&ytAds, &ytReq.AdsIntervalMinutes)
	ytReq.StreamID = streamID
	ytReq.StreamName = name
	ytReq.ChannelDBID = ytChannel.Int64
	ytReq.ThumbnailAssetID = ytThumbAsset.Int64
	ytReq.TitlePlaylistID = ytTitlePL.Int64
	ytReq.ThumbnailPlaylistID = ytThumbPL.Int64
	ytReq.AdsEnabled = ytAds == 1
	if ytKids.Valid {
		kids := ytKids.Int64 == 1
		ytReq.MadeForKids = &kids
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	playMode := streamMode
	if so.PlayMode != "" {
		playMode = so.PlayMode
	}
	switch playMode {
	case PlayLoopUrut, PlayLoopAcak, PlayTanpaLoop:
	default:
		return nil, &ErrValidation{"Mode putar stream tidak valid. Pilih Loop/Urut, Loop/Acak, atau Tanpa Loop."}
	}
	cfg := &runConfig{
		streamID:   streamID,
		streamName: name,
		destID:     destID,
		owner:      so.Owner,
		scheduleID: so.ScheduleID,
		warning:    so.Warning,
		playMode:   playMode,
		loop:       playMode != PlayTanpaLoop,
	}
	if streamFolder.Valid {
		cfg.folderID = streamFolder.Int64
	}
	if so.ScheduleID != nil {
		// Riwayat run jadwal masuk folder jadwalnya bila diatur;
		// kalau tidak, folder sesinya. Grup Judul/Thumbnail jadwal
		// menimpa grup sesi untuk run ini (rotasi per slot).
		var schedFolder, schedTitlePL, schedThumbPL sql.NullInt64
		var titleDisabled, thumbDisabled int
		if err := m.db.QueryRow(`SELECT folder_id, title_playlist_id,
			thumbnail_playlist_id, title_group_disabled,
			thumbnail_group_disabled FROM schedules WHERE id = ?`,
			*so.ScheduleID).Scan(&schedFolder, &schedTitlePL, &schedThumbPL,
			&titleDisabled, &thumbDisabled); err == nil {
			if schedFolder.Valid {
				cfg.folderID = schedFolder.Int64
			}
			// Pilihan eksplisit tidak pakai grup di jadwal
			// mematikan grup sesi untuk run ini; tanpa penanda
			// dan tanpa grup jadwal = ikut grup sesi.
			if titleDisabled == 1 {
				ytReq.TitlePlaylistID = 0
			} else if schedTitlePL.Valid && schedTitlePL.Int64 > 0 {
				ytReq.TitlePlaylistID = schedTitlePL.Int64
			}
			if thumbDisabled == 1 {
				ytReq.ThumbnailPlaylistID = 0
			} else if schedThumbPL.Valid && schedThumbPL.Int64 > 0 {
				ytReq.ThumbnailPlaylistID = schedThumbPL.Int64
			}
		}
	}

	// Sumber Manual Video (stream_videos) dibaca segar tiap start,
	// urutan persis pilihan user; asset_id hanya video pertamanya.
	manualIDs, err := m.manualVideoIDs(streamID)
	if err != nil {
		return nil, err
	}

	switch {
	case len(manualIDs) > 0:
		cfg.isPlaylist = true // concat multi-video seperti Video Playlist
		for _, id := range manualIDs {
			file, _, err := m.assetFileKind(id, "video")
			if err != nil {
				return nil, err
			}
			cfg.files = append(cfg.files, file)
			cfg.playOrder = append(cfg.playOrder, filepath.Base(file))
		}
		cfg.sourceLabel = fmt.Sprintf("Manual Video %d video", len(manualIDs))
		if cfg.playMode == PlayLoopAcak && len(cfg.files) > 1 {
			m.opts.Shuffle(len(cfg.files), func(i, j int) {
				cfg.files[i], cfg.files[j] = cfg.files[j], cfg.files[i]
				cfg.playOrder[i], cfg.playOrder[j] = cfg.playOrder[j], cfg.playOrder[i]
			})
		}
	case assetID.Valid:
		file, label, err := m.assetFile(assetID.Int64)
		if err != nil {
			return nil, err
		}
		cfg.files = []string{file}
		cfg.playOrder = []string{filepath.Base(file)}
		cfg.sourceLabel = label
	case playlistID.Valid:
		// Isi playlist dibaca segar tiap start (snapshot saat
		// start): edit koleksi berlaku run berikutnya, retry
		// memakai snapshot ini apa adanya.
		cfg.isPlaylist = true
		var plName, plKind string
		err := m.db.QueryRow(`SELECT name, kind FROM playlists WHERE id = ?`,
			playlistID.Int64).Scan(&plName, &plKind)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, &ErrValidation{"Playlist sumber stream tidak ditemukan. Pilih playlist lain."}
		}
		if err != nil {
			return nil, err
		}
		if plKind != "video" && plKind != "muxing" {
			return nil, &ErrValidation{fmt.Sprintf(
				"“%s” adalah koleksi %s, bukan playlist video/muxing. Pilih playlist lain.", plName, plKind)}
		}
		cfg.isMuxing = plKind == "muxing"
		rows, err := m.db.Query(`SELECT pi.side, pi.asset_id, a.duration_seconds
			FROM playlist_items pi JOIN assets a ON a.id = pi.asset_id
			WHERE pi.playlist_id = ? ORDER BY pi.side, pi.position`, playlistID.Int64)
		if err != nil {
			return nil, err
		}
		type itemRef struct {
			side string
			id   int64
			dur  sql.NullFloat64
		}
		var refs []itemRef
		for rows.Next() {
			var ref itemRef
			if err := rows.Scan(&ref.side, &ref.id, &ref.dur); err != nil {
				rows.Close()
				return nil, err
			}
			refs = append(refs, ref)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
		for _, ref := range refs {
			switch ref.side {
			case "video":
				file, _, err := m.assetFileKind(ref.id, "video")
				if err != nil {
					return nil, err
				}
				cfg.files = append(cfg.files, file)
				cfg.playOrder = append(cfg.playOrder, filepath.Base(file))
			case "audio":
				if !cfg.isMuxing {
					return nil, &ErrValidation{fmt.Sprintf(
						"Playlist “%s” berisi audio tapi bukan Muxing Playlist.", plName)}
				}
				file, _, err := m.assetFileKind(ref.id, "audio")
				if err != nil {
					return nil, err
				}
				cfg.audioFiles = append(cfg.audioFiles, file)
				if ref.dur.Valid && ref.dur.Float64 > 0 {
					cfg.audioDuration += ref.dur.Float64
				} else {
					// Durasi wajib di SEMUA mode muxing: tanpa
					// loop untuk batas akhir, loop untuk panjang
					// satu siklus sebelum supervisor memulai
					// siklus berikutnya. Tanpa durasi, audio
					// habis = video berputar bisu status live.
					dur, err := m.probeDuration(file)
					if err != nil || dur <= 0 {
						return nil, &ErrValidation{
							"Durasi audio muxing belum terbaca. Tunggu pemeriksaan aset selesai, lalu coba lagi."}
					}
					cfg.audioDuration += dur
				}
			default:
				return nil, &ErrValidation{fmt.Sprintf(
					"Playlist “%s” berisi item yang tidak bisa diputar live.", plName)}
			}
		}
		if len(cfg.files) == 0 {
			return nil, &ErrValidation{fmt.Sprintf(
				"Playlist “%s” masih kosong. Isi video dulu sebelum live.", plName)}
		}
		if cfg.isMuxing && len(cfg.audioFiles) == 0 {
			return nil, &ErrValidation{fmt.Sprintf(
				"Muxing Playlist “%s” belum punya audio. Isi sisi audionya dulu sebelum live.", plName)}
		}
		kindLabel := "Video"
		if cfg.isMuxing {
			kindLabel = "Muxing"
		}
		cfg.sourceLabel = "playlist “" + plName + "” (" + kindLabel + ")"
		if cfg.playMode == PlayLoopAcak {
			// Diacak sekali saat start; loop dan retry mengulang
			// urutan acak yang sama sampai restart. Muxing: yang
			// diacak urutan audionya, video tetap berputar urut.
			if cfg.isMuxing && len(cfg.audioFiles) > 1 {
				m.opts.Shuffle(len(cfg.audioFiles), func(i, j int) {
					cfg.audioFiles[i], cfg.audioFiles[j] = cfg.audioFiles[j], cfg.audioFiles[i]
				})
			} else if !cfg.isMuxing && len(cfg.files) > 1 {
				m.opts.Shuffle(len(cfg.files), func(i, j int) {
					cfg.files[i], cfg.files[j] = cfg.files[j], cfg.files[i]
					cfg.playOrder[i], cfg.playOrder[j] = cfg.playOrder[j], cfg.playOrder[i]
				})
			}
		}
		if cfg.isMuxing {
			// Urutan putar snapshot muxing = urutan audionya
			// (video berputar terus, audio yang menentukan isi).
			cfg.playOrder = cfg.playOrder[:0]
			for _, f := range cfg.audioFiles {
				cfg.playOrder = append(cfg.playOrder, filepath.Base(f))
			}
		}
	default:
		return nil, &ErrValidation{"Stream belum punya sumber video atau playlist."}
	}

	if ytEnabled == 1 {
		// Sesi YouTube API: URL+key efektif dibuat preparer per run.
		// Tujuan placeholder hanya penopang FK/klaim; identitas klaim
		// adalah channel-nya (satu channel satu live), bukan key
		// placeholder yang tidak pernah dipakai.
		if ytReq.ChannelDBID <= 0 {
			return nil, &ErrValidation{"Sesi ini memakai YouTube API tapi channel-nya belum dipilih. Edit jadwal/sesi lalu pilih channel."}
		}
		err := m.db.QueryRow(`SELECT channel_id, title FROM youtube_channels
			WHERE id = ?`, ytReq.ChannelDBID).
			Scan(&ytReq.ChannelID, &ytReq.ChannelName)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, &ErrValidation{"Channel YouTube sesi ini tidak ditemukan. Tautkan channel di menu YouTube API lalu edit sesi ini."}
		}
		if err != nil {
			return nil, err
		}
		cfg.yt = &ytReq
		cfg.destName = "YouTube API · " + ytReq.ChannelName
		cfg.platform = destinations.PlatformYouTube
		sum := sha256.Sum256([]byte("youtube-api\x00" + ytReq.ChannelID))
		cfg.destIdentity = hex.EncodeToString(sum[:])
		return cfg, nil
	}

	dest, err := m.dests.Get(destID)
	if errors.Is(err, destinations.ErrNotFound) {
		return nil, &ErrValidation{"Tujuan stream tidak ditemukan. Pilih tujuan lain."}
	}
	if err != nil {
		return nil, err
	}
	normalizedURL, err := destinations.ValidateRTMP(dest.RTMPURL)
	if err != nil {
		return nil, &ErrValidation{"URL tujuan tidak valid: " + err.Error()}
	}
	key, err := m.dests.DecryptKey(destID)
	if err != nil || strings.TrimSpace(key) == "" {
		return nil, &ErrValidation{fmt.Sprintf(
			"Stream key tujuan “%s” tidak bisa dibaca. Isi ulang stream key tujuan itu.", dest.Name)}
	}
	cfg.destName = dest.Name
	cfg.platform = dest.Platform
	cfg.rtmpURL = normalizedURL
	cfg.streamKey = key
	cfg.fullURL = strings.TrimRight(normalizedURL, "/") + "/" + key
	cfg.destIdentity = destinationIdentity(normalizedURL, key)
	return cfg, nil
}

// manualVideoIDs urutan Manual Video stream ini (kosong = bukan
// sumber manual).
func (m *Manager) manualVideoIDs(streamID int64) ([]int64, error) {
	rows, err := m.db.Query(`SELECT asset_id FROM stream_videos
		WHERE stream_id = ? ORDER BY position`, streamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// assetFile memvalidasi satu aset video sumber.
func (m *Manager) assetFile(assetID int64) (string, string, error) {
	return m.assetFileKind(assetID, "video")
}

// probeDuration membaca durasi file dengan ffprobe (fallback bila
// durasi audio muxing belum tersimpan di DB).
func (m *Manager) probeDuration(path string) (float64, error) {
	ffprobe := "ffprobe"
	if dir := filepath.Dir(m.opts.FFmpegPath); dir != "." && dir != "" {
		ffprobe = filepath.Join(dir, "ffprobe")
	}
	out, err := exec.Command(ffprobe, "-v", "error",
		"-show_entries", "format=duration", "-of", "csv=p=0", path).Output()
	if err != nil {
		return 0, err
	}
	return strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
}

// assetFileKind memvalidasi satu aset sumber: ada, jenisnya persis
// yang diminta, file di disk ada. BELUM READY tidak ditolak di sini
// (keputusan §12.7).
func (m *Manager) assetFileKind(assetID int64, wantKind string) (string, string, error) {
	var kind, name, rel string
	err := m.db.QueryRow(`SELECT kind, name, path FROM assets WHERE id = ?`, assetID).
		Scan(&kind, &name, &rel)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", &ErrValidation{"Video sumber tidak ditemukan. Pilih video lain."}
	}
	if err != nil {
		return "", "", err
	}
	if kind != wantKind {
		return "", "", &ErrValidation{fmt.Sprintf(
			"“%s” adalah aset %s, bukan %s. Sumber live harus %s.", name, kind, wantKind, wantKind)}
	}
	abs := filepath.Join(m.dataDir, filepath.FromSlash(rel))
	// Path DB relatif terhadap folder data; tolak yang keluar dari
	// folder assets (baris rusak tidak boleh membaca file sembarang).
	assetsDir := filepath.Join(m.dataDir, "assets")
	if abs != assetsDir && !strings.HasPrefix(abs, assetsDir+string(filepath.Separator)) {
		return "", "", &ErrValidation{fmt.Sprintf("File “%s” tidak valid. Upload ulang video itu.", name)}
	}
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return "", "", &ErrValidation{fmt.Sprintf(
			"File “%s” tidak ada di server. Upload ulang video itu.", name)}
	}
	return abs, wantKind + " “" + name + "”", nil
}
