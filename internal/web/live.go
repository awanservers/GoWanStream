package web

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/awanservers/GoWanStream/internal/destinations"
	"github.com/awanservers/GoWanStream/internal/engine"
	"github.com/awanservers/GoWanStream/internal/streams"
)

// Halaman Live (stream + tujuan) + SSE status + halaman Riwayat
// (Task 7). Semua POST wajib auth + CSRF form; SSE wajib auth.
// Stream key tidak pernah dirender/dikirim: tujuan hanya tampil
// masked, snapshot engine dan log-nya sudah teredaksi.
//
// Keputusan perilaku:
//   - Start/restart sumber BELUM READY/memproses atau playlist tidak
//     kompatibel butuh konfirmasi eksplisit (checkbox "konfirmasi"
//     di form) yang terikat hash daftar peringatan yang ditampilkan
//     (hidden "peringatan_hash"). Tanpa konfirmasi, atau peringatan
//     berubah sejak halaman dibuka, server menolak dan menyebut
//     alasan spesifik terbaru — bukan cuma JS (keputusan §12.7).
//     Sumber siap + kompatibel start langsung tanpa konfirmasi.
//   - Edit stream/playlist/tujuan saat live berlaku start/restart
//     berikutnya; yang sedang live memakai snapshot engine dan tidak
//     terganggu (keputusan §12.6), dinyatakan di UI + pesan simpan.
//   - Hapus stream yang aktif ditolak; hapus yang berhenti boleh dan
//     riwayatnya tetap terbaca (migrasi 0003).
//   - Operasi edit/start/stop/restart/hapus satu stream
//     diserialisasi kunci per stream di panel, jadi edit/hapus tidak
//     balapan dengan gerbang start (yang menang salah satu, tidak
//     dua-duanya; edit yang kalah menunggu lalu berlaku berikutnya).

func (s *Server) registerLiveRoutes(mux *http.ServeMux) {
	auth := func(h http.HandlerFunc) http.Handler { return s.requireAuth(h) }
	mux.Handle("GET /live", auth(s.livePage))
	mux.Handle("POST /live/stream", auth(s.streamCreate))
	mux.Handle("POST /live/stream/{id}/ubah", auth(s.streamUpdate))
	mux.Handle("POST /live/stream/{id}/hapus", auth(s.streamDelete))
	mux.Handle("POST /live/stream/{id}/start", auth(s.streamStart(false)))
	mux.Handle("POST /live/stream/{id}/restart", auth(s.streamStart(true)))
	mux.Handle("POST /live/stream/{id}/stop", auth(s.streamStop))
	mux.Handle("GET /live/events", s.requireAuthAPI(http.HandlerFunc(s.liveEvents)))
	mux.Handle("POST /live/tujuan", auth(s.destinationCreate))
	mux.Handle("POST /live/tujuan/{id}/ubah", auth(s.destinationUpdate))
	mux.Handle("POST /live/tujuan/{id}/hapus", auth(s.destinationDelete))
	mux.Handle("GET /riwayat", auth(s.riwayatPage))
	// Fase Streaming tahap 1: modal manual/jadwalkan, folder live,
	// ubah stop, edit/duplikat jadwal sesi, aksi riwayat.
	mux.Handle("POST /live/manual", auth(s.manualCreate))
	mux.Handle("POST /live/jadwalkan", auth(s.jadwalkanCreate))
	mux.Handle("POST /live/folder", auth(s.liveFolderCreate))
	mux.Handle("POST /live/folder/{id}/rename", auth(s.liveFolderRename))
	mux.Handle("POST /live/folder/{id}/hapus", auth(s.liveFolderDelete))
	mux.Handle("POST /live/folder/pindah", auth(s.liveFolderMove))
	mux.Handle("POST /live/stream/{id}/ubah-stop", auth(s.streamUbahStop))
	mux.Handle("POST /live/jadwal/{id}/ubah", auth(s.jadwalSesiUpdate))
	mux.Handle("POST /live/jadwal/{id}/duplikat", auth(s.jadwalDuplikat))
	mux.Handle("POST /live/riwayat/{id}/reaktivasi", auth(s.riwayatReaktivasi))
	mux.Handle("POST /live/riwayat/{id}/jadwal-ulang", auth(s.riwayatJadwalUlang))
	mux.Handle("POST /live/riwayat/{id}/hapus", auth(s.riwayatHapus))
}

// streamLock kunci operasi panel per stream (edit/start/stop/
// restart/hapus). Mengembalikan fungsi lepas.
func (s *Server) streamLock(id int64) func() {
	s.streamMu.Lock()
	mu, ok := s.streamLocks[id]
	if !ok {
		mu = &sync.Mutex{}
		s.streamLocks[id] = mu
	}
	s.streamMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// ---------- view model Live ----------

type streamOption struct {
	ID    int64
	Label string
}

type streamView struct {
	streams.Stream
	Status       string // stopped|starting|live|retrying|stopping|failed
	StatusLabel  string
	StatusClass  string
	Active       bool
	Meta         string // uptime/bitrate/frame/retry saat aktif
	LastError    string
	Warnings     []string
	WarningsHash string // hash Warnings untuk form konfirmasi
	Log          []string
	AssetIDVal   int64 // 0 bila sumber playlist (untuk select edit)
	PlaylistVal  int64
	ThumbURL     string // thumbnail sumber (video tunggal / item pertama playlist)
	// Fase Streaming: badge platform + key masked, timer, stop.
	PlatformLabel string
	KeyMasked     string
	HasSchedule   bool
	OwnerLabel    string
	StartedLabel  string
	StopLabel     string
	TimerSeconds  int64
	// Badge YouTube API + tautan video run sekarang.
	YouTube        bool
	YouTubeChannel string
	YouTubeVideoID string
}

// warningsHash sidik stabil daftar peringatan persis seperti yang
// ditampilkan ke user (urutan + isi tiap alasan, dipisah panjangnya
// supaya gabungan alasan beda tidak bertabrakan). Form Start/Restart
// membawa hash ini; server membandingkannya dengan daftar peringatan
// saat submit, jadi konfirmasi hanya berlaku untuk alasan yang benar
// sudah dilihat user. Isinya hanya hash teks peringatan, tanpa data
// sensitif (peringatan tidak pernah memuat stream key).
func warningsHash(warnings []string) string {
	h := sha256.New()
	var lenBuf [8]byte
	for _, w := range warnings {
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(w)))
		h.Write(lenBuf[:])
		h.Write([]byte(w))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func statusLabel(status engine.Status) (label, class string) {
	switch status {
	case engine.StatusLive:
		return "LIVE", "badge-ready"
	case engine.StatusStarting:
		return "Memulai…", "badge-proses"
	case engine.StatusRetrying:
		return "Mencoba lagi", "badge-proses"
	case engine.StatusStopping:
		return "Menghentikan…", "badge-proses"
	case engine.StatusFailed:
		return "Gagal", "badge-belum"
	default:
		return "Berhenti", ""
	}
}

// humanClock durasi "1:02:03" / "2:03" untuk uptime.
func humanClock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int64(d / time.Second)
	h, m, sec := total/3600, (total%3600)/60, total%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%d:%02d", m, sec)
}

// snapshotMeta baris ringkas keadaan stream aktif.
func snapshotMeta(snap engine.Snapshot) string {
	if !snap.Status.Active() {
		return ""
	}
	parts := []string{"berjalan " + humanClock(snap.Uptime)}
	if snap.BitrateKbps > 0 {
		parts = append(parts, fmt.Sprintf("%.0f kbps", snap.BitrateKbps))
	}
	if snap.Frame > 0 {
		parts = append(parts, fmt.Sprintf("frame %d", snap.Frame))
	}
	if snap.Status == engine.StatusRetrying && snap.NextRetryAt != nil {
		sisa := time.Until(*snap.NextRetryAt)
		if sisa < 0 {
			sisa = 0
		}
		parts = append(parts, fmt.Sprintf("percobaan berikutnya dalam %d detik (retry ke-%d)",
			int(sisa/time.Second)+1, snap.RetryCount))
	}
	return strings.Join(parts, " · ")
}

const liveLogLines = 30

func logTail(snap engine.Snapshot) []string {
	lines := snap.Log
	if len(lines) > liveLogLines {
		lines = lines[len(lines)-liveLogLines:]
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, l.Text)
	}
	return out
}

// livePage halaman Live tab Sesi Aktif (tab dari query ?tab=).
func (s *Server) livePage(w http.ResponseWriter, r *http.Request) {
	s.streamingPage(w, r, tabAktif, "live", "Live")
}

func redirectLive(w http.ResponseWriter, r *http.Request, pesan, galat string) {
	q := url.Values{}
	if pesan != "" {
		q.Set("pesan", pesan)
	}
	if galat != "" {
		q.Set("galat", galat)
	}
	http.Redirect(w, r, "/live?"+q.Encode(), http.StatusSeeOther)
}

// streamErrorMessage pesan error stream/engine yang aman tampil:
// validasi, bentrok, sudah aktif, tidak ditemukan apa adanya (semua
// tanpa stream key); error lain generik, detail ke log.
func streamErrorMessage(err error) string {
	var sv *streams.ErrValidation
	var su *streams.ErrInUse
	var ev *engine.ErrValidation
	switch {
	case errors.As(err, &sv), errors.As(err, &su), errors.As(err, &ev):
		return err.Error()
	case errors.Is(err, engine.ErrRunFailedRecorded):
		// Persiapan YouTube API gagal, run gagal sudah tercatat:
		// pesan sesudah sentinel jujur apa adanya (kuota/token).
		return strings.TrimPrefix(err.Error(),
			engine.ErrRunFailedRecorded.Error()+": ")
	case errors.Is(err, engine.ErrDestinationBusy):
		// Pesan engine sudah menyebut tujuan + stream pemakai;
		// buang awalan sentinel yang berulang.
		return strings.TrimPrefix(err.Error(), engine.ErrDestinationBusy.Error()+": ")
	case errors.Is(err, engine.ErrAlreadyActive):
		return "Stream ini sudah berjalan. Stop dulu bila mau memulai ulang dengan pengaturan baru, atau pakai Restart."
	case errors.Is(err, streams.ErrNotFound), errors.Is(err, engine.ErrNotFound):
		return "Stream tidak ditemukan. Muat ulang halaman lalu coba lagi."
	case errors.Is(err, engine.ErrClosed):
		return "Server sedang berhenti, stream tidak bisa dijalankan sekarang."
	default:
		log.Printf("error stream: %v", err)
		return "Terjadi kesalahan di server. Coba lagi."
	}
}

// ---------- CRUD stream ----------

func streamFormValues(r *http.Request) (name string, assetID, playlistID, destID int64, playMode string) {
	parse := func(field string) int64 {
		n, err := strconv.ParseInt(r.PostFormValue(field), 10, 64)
		if err != nil || n < 0 {
			return 0
		}
		return n
	}
	playMode = r.PostFormValue("mode_putar")
	if playMode == "" {
		// Form lama: checkbox loop.
		if r.PostFormValue("loop") == "1" {
			playMode = streams.PlayLoopUrut
		} else if _, ada := r.PostForm["loop"]; ada {
			playMode = streams.PlayTanpaLoop
		} else {
			playMode = streams.PlayLoopUrut
		}
	}
	return r.PostFormValue("nama"), parse("aset_id"), parse("playlist_id"),
		parse("tujuan_id"), playMode
}

func (s *Server) streamCreate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	name, assetID, playlistID, destID, playMode := streamFormValues(r)
	st, err := s.streams.CreateMode(name, assetID, playlistID, destID, playMode)
	if err != nil {
		redirectLive(w, r, "", streamErrorMessage(err))
		return
	}
	redirectLive(w, r, fmt.Sprintf(
		"Stream “%s” dibuat. Klik Start untuk mulai live.", st.Name), "")
}

func (s *Server) streamUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectLive(w, r, "", "Stream tidak ditemukan.")
		return
	}
	// Ikut kunci per stream yang sama dengan start/stop/restart/
	// hapus: edit tidak boleh menyelinap di antara gerbang
	// peringatan start dan engine.Start, supaya yang jalan selalu
	// konfigurasi yang peringatannya sudah dikonfirmasi.
	unlock := s.streamLock(id)
	defer unlock()
	name, assetID, playlistID, destID, playMode := streamFormValues(r)
	// Sesi YouTube API: tujuan placeholder channel dipertahankan;
	// ganti channel/API lewat Edit Jadwal atau buat sesi baru, bukan
	// diam-diam pindah ke tujuan manual dari Kelola.
	if st, err := s.streams.Get(id); err == nil && st.YouTube.Enabled {
		destID = st.DestinationID
	}
	if err := s.streams.UpdateMode(id, name, assetID, playlistID, destID, playMode); err != nil {
		redirectLive(w, r, "", streamErrorMessage(err))
		return
	}
	// Nyatakan semantik §12.6 apa adanya.
	if snap, err := s.engine.Snapshot(id); err == nil && snap.Status.Active() {
		redirectLive(w, r,
			"Perubahan disimpan. Yang sedang live tidak berubah; pengaturan baru berlaku saat stream di-start atau di-restart berikutnya.", "")
		return
	}
	redirectLive(w, r, "Stream disimpan. Pengaturan berlaku saat start berikutnya.", "")
}

func (s *Server) streamDelete(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectLive(w, r, "", "Stream tidak ditemukan.")
		return
	}
	unlock := s.streamLock(id)
	defer unlock()
	st, err := s.streams.Get(id)
	if err != nil {
		redirectLive(w, r, "", streamErrorMessage(err))
		return
	}
	if snap, err := s.engine.Snapshot(id); err == nil && snap.Status.Active() {
		label, _ := statusLabel(snap.Status)
		redirectLive(w, r, "", fmt.Sprintf(
			"Stream “%s” sedang %s, jadi belum bisa dihapus. Stop dulu, baru hapus.",
			st.Name, strings.ToLower(label)))
		return
	}
	if err := s.streams.Delete(id); err != nil {
		redirectLive(w, r, "", streamErrorMessage(err))
		return
	}
	redirectLive(w, r, fmt.Sprintf(
		"Stream “%s” dihapus. Riwayat live-nya tetap bisa dilihat di halaman Riwayat.", st.Name), "")
}

// ---------- start / stop / restart ----------

// streamStart menangani Start dan Restart. Keduanya melewati gerbang
// peringatan yang sama: sumber berisiko butuh konfirmasi eksplisit.
func (s *Server) streamStart(restart bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.formPanel(w, r) {
			return
		}
		id, ok := pathID(r)
		if !ok {
			redirectLive(w, r, "", "Stream tidak ditemukan.")
			return
		}
		unlock := s.streamLock(id)
		defer unlock()
		st, err := s.streams.Get(id)
		if err != nil {
			redirectLive(w, r, "", streamErrorMessage(err))
			return
		}
		warnings, err := s.streams.Warnings(id)
		if err != nil {
			redirectLive(w, r, "", streamErrorMessage(err))
			return
		}
		if len(warnings) > 0 && r.PostFormValue("konfirmasi") != "1" {
			redirectLive(w, r, "", fmt.Sprintf(
				"Stream “%s” belum dijalankan karena ada peringatan: %s "+
					"Centang “Saya paham risikonya, tetap live” pada stream itu lalu klik %s lagi bila memang mau jalan.",
				st.Name, strings.Join(warnings, " "),
				map[bool]string{true: "Restart", false: "Start"}[restart]))
			return
		}
		if len(warnings) > 0 &&
			r.PostFormValue("peringatan_hash") != warningsHash(warnings) {
			// Konfirmasi terikat alasan yang ditampilkan: peringatan
			// berubah sejak halaman dibuka (atau form lama tanpa
			// hash), jadi user belum melihat risiko yang sekarang.
			// Tolak, sebut alasan terbaru, minta konfirmasi ulang.
			redirectLive(w, r, "", fmt.Sprintf(
				"Stream “%s” belum dijalankan karena peringatannya berubah sejak halaman dibuka. "+
					"Peringatan terbaru: %s "+
					"Muat ulang halaman Live, baca peringatan terbaru itu, centang “Saya paham risikonya, tetap live” lagi, lalu klik %s lagi bila memang mau jalan.",
				st.Name, strings.Join(warnings, " "),
				map[bool]string{true: "Restart", false: "Start"}[restart]))
			return
		}
		if restart {
			err = s.engine.Restart(id, engine.OwnerManual)
		} else {
			err = s.engine.Start(id, engine.OwnerManual)
		}
		if err != nil {
			redirectLive(w, r, "", streamErrorMessage(err))
			return
		}
		if restart {
			redirectLive(w, r, fmt.Sprintf(
				"Stream “%s” di-restart dengan pengaturan terbaru. Statusnya terlihat di daftar stream.", st.Name), "")
		} else {
			redirectLive(w, r, fmt.Sprintf(
				"Stream “%s” mulai live. Statusnya terlihat di daftar stream.", st.Name), "")
		}
	}
}

func (s *Server) streamStop(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectLive(w, r, "", "Stream tidak ditemukan.")
		return
	}
	unlock := s.streamLock(id)
	defer unlock()
	st, err := s.streams.Get(id)
	if err != nil {
		redirectLive(w, r, "", streamErrorMessage(err))
		return
	}
	if snap, err := s.engine.Snapshot(id); err == nil && !snap.Status.Active() &&
		snap.Status != engine.StatusFailed {
		redirectLive(w, r, fmt.Sprintf("Stream “%s” sudah berhenti.", st.Name), "")
		return
	}
	if err := s.engine.Stop(id); err != nil {
		redirectLive(w, r, "", streamErrorMessage(err))
		return
	}
	redirectLive(w, r, fmt.Sprintf("Stream “%s” dihentikan.", st.Name), "")
}

// ---------- SSE status live ----------

// sseStream satu stream dalam payload SSE. Tanpa stream key; log dan
// alasan gagal dari snapshot engine yang sudah teredaksi.
type sseStream struct {
	ID             int64    `json:"id"`
	Status         string   `json:"status"`
	StatusLabel    string   `json:"statusLabel"`
	Active         bool     `json:"active"`
	UptimeSeconds  int64    `json:"uptimeSeconds"`
	BitrateKbps    float64  `json:"bitrateKbps"`
	Frame          int64    `json:"frame"`
	RetryCount     int      `json:"retryCount"`
	NextRetryAt    string   `json:"nextRetryAt,omitempty"` // RFC3339
	LastError      string   `json:"lastError,omitempty"`
	YouTubeVideoID string   `json:"youtubeVideoId,omitempty"`
	Log            []string `json:"log"`
}

type ssePayload struct {
	Streams []sseStream `json:"streams"`
}

func (s *Server) sseSnapshot() (ssePayload, error) {
	snaps, err := s.engine.Snapshots()
	if err != nil {
		return ssePayload{}, err
	}
	out := ssePayload{Streams: []sseStream{}}
	for _, snap := range snaps {
		label, _ := statusLabel(snap.Status)
		row := sseStream{
			ID:             snap.StreamID,
			Status:         string(snap.Status),
			StatusLabel:    label,
			Active:         snap.Status.Active(),
			UptimeSeconds:  int64(snap.Uptime / time.Second),
			BitrateKbps:    snap.BitrateKbps,
			Frame:          snap.Frame,
			RetryCount:     snap.RetryCount,
			LastError:      snap.LastError,
			YouTubeVideoID: snap.YouTubeVideoID,
			Log:            logTail(snap),
		}
		if snap.NextRetryAt != nil {
			row.NextRetryAt = snap.NextRetryAt.UTC().Format(time.RFC3339)
		}
		out.Streams = append(out.Streams, row)
	}
	return out, nil
}

// liveEvents satu koneksi SSE per halaman Live: event "status"
// berisi keadaan semua stream. Dikirim saat koneksi dibuka, tiap
// transisi status engine, dan berkala (bitrate/uptime/log bergerak
// tanpa transisi). Heartbeat komentar menjaga koneksi lewat proxy.
//
// SSE berumur panjang, tapi tiap kirim dipasangi deadline tulis
// pendek (sseWriteTimeout, diperbarui sebelum tiap status/heartbeat)
// menggantikan deadline middleware: klien sehat hidup terus melewati
// deadline middleware karena deadline-nya selalu digeser, sedangkan
// klien macet (tab tertidur, berhenti membaca) kena error tulis
// dalam batas itu lalu handler selesai + subscriber dibersihkan —
// tidak memblokir http.Server.Shutdown dan tidak bocor goroutine.
// Sesi dicek ulang berkala (tick/heartbeat): logout/sesi dicabut/
// kedaluwarsa menutup koneksi, status/log tidak terus terkirim ke
// koneksi lama. Klien putus / server shutdown juga membersihkan
// subscriber.
func (s *Server) liveEvents(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{}) // SSE tidak membaca body
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // proxy nginx: jangan buffer SSE
	w.WriteHeader(http.StatusOK)

	// Token sesi koneksi ini untuk cek berkala; requireAuthAPI sudah
	// memvalidasinya saat koneksi dibuka.
	sessID := sessionFrom(r).ID
	var token string
	if c, err := r.Cookie(sessionCookie); err == nil {
		token = c.Value
	}
	sessionAlive := func() bool {
		sess, err := s.auth.SessionByToken(token)
		return err == nil && sess.ID == sessID
	}

	events, unsubscribe := s.engine.Subscribe()
	defer unsubscribe()

	// write satu kirim SSE dengan deadline tulis pendek yang segar.
	// Error tulis (termasuk deadline klien macet) = koneksi selesai.
	write := func(text string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(s.sseWriteTimeout))
		if _, err := fmt.Fprint(w, text); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	send := func() bool {
		payload, err := s.sseSnapshot()
		if err != nil {
			log.Printf("SSE snapshot: %v", err)
			return true // coba lagi tick berikutnya
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return true
		}
		return write(fmt.Sprintf("event: status\ndata: %s\n\n", body))
	}
	if !send() {
		return
	}
	tick := time.NewTicker(s.sseTick)
	defer tick.Stop()
	heartbeat := time.NewTicker(s.sseHeartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.sseDone:
			// Server shutdown: tutup SSE supaya http.Server.Shutdown
			// tidak menunggu koneksi berumur panjang ini. Handler
			// yang sedang nyangkut di Write klien macet tetap
			// dibatasi deadline tulis per kirim di atas.
			return
		case <-events:
			if !send() {
				return
			}
		case <-tick.C:
			if !sessionAlive() {
				return
			}
			if !send() {
				return
			}
		case <-heartbeat.C:
			if !sessionAlive() {
				return
			}
			if !write(": ping\n\n") {
				return
			}
		}
	}
}

// ---------- tujuan (bagian halaman Live) ----------

func (s *Server) destinationCreate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	var d destinations.Destination
	var err error
	if platform := r.PostFormValue("platform"); platform != "" {
		d, err = s.destinations.CreateWithPlatform(
			r.PostFormValue("nama"), platform, r.PostFormValue("url"),
			r.PostFormValue("stream_key"))
	} else {
		d, err = s.destinations.Create(
			r.PostFormValue("nama"), r.PostFormValue("url"),
			r.PostFormValue("stream_key"))
	}
	if err != nil {
		// Key yang barusan diketik tidak pernah dipantulkan balik.
		redirectLiveTujuan(w, r, "", userErrorMessage(err))
		return
	}
	redirectLiveTujuan(w, r, fmt.Sprintf(
		"Tujuan “%s” disimpan. Stream key tersimpan terenkripsi dan hanya tampil 4 karakter terakhirnya (%s).",
		d.Name, d.KeyMasked), "")
}

func (s *Server) destinationUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectLiveTujuan(w, r, "", "Tujuan tidak ditemukan.")
		return
	}
	var err error
	if platform := r.PostFormValue("platform"); platform != "" {
		err = s.destinations.UpdateWithPlatform(id,
			r.PostFormValue("nama"), platform, r.PostFormValue("url"),
			r.PostFormValue("stream_key_baru"))
	} else {
		err = s.destinations.Update(id,
			r.PostFormValue("nama"), r.PostFormValue("url"),
			r.PostFormValue("stream_key_baru"))
	}
	if err != nil {
		redirectLiveTujuan(w, r, "", userErrorMessage(err))
		return
	}
	redirectLiveTujuan(w, r,
		"Tujuan disimpan. Stream yang sedang live tetap memakai alamat/key lama; perubahan berlaku saat start atau restart berikutnya.", "")
}

func (s *Server) destinationDelete(w http.ResponseWriter, r *http.Request) {
	if !s.formPanel(w, r) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		redirectLiveTujuan(w, r, "", "Tujuan tidak ditemukan.")
		return
	}
	d, err := s.destinations.Get(id)
	if err != nil {
		redirectLiveTujuan(w, r, "", userErrorMessage(err))
		return
	}
	if err := s.destinations.Delete(id); err != nil {
		redirectLiveTujuan(w, r, "", userErrorMessage(err))
		return
	}
	redirectLiveTujuan(w, r, fmt.Sprintf("Tujuan “%s” dihapus.", d.Name), "")
}

// ---------- halaman Riwayat (tab Live) ----------

type runView struct {
	ID            int64
	StreamIDVal   int64
	StreamName    string
	Deleted       bool
	Started       string
	Finished      string
	Duration      string
	Result        string
	ResultLabel   string
	ResultClass   string
	OwnerLabel    string
	Reason        string
	Warning       string
	FolderID      int64
	PlatformLabel string
	ModeLabel     string
	ModeVal       string // mode putar stream sekarang (Jadwal Ulang)
	SourceLabel   string
	CanReactivate bool
	DestLabel     string
	Warnings      []string
	WarningsHash  string
	// Badge YouTube API + tautan video riwayat.
	YouTubeVideoID string
	YouTubeChannel string
}

// livePerPage batas kartu per halaman tab Live (aktif/terjadwal/
// riwayat), supaya daftar panjang tidak memanjang di HP.
const livePerPage = 12

const riwayatPerPage = livePerPage

// formatAppTime "22 Des 2026, 18.45 WIB" di zona aplikasi.
func formatAppTime(rfc3339 string, loc *time.Location) string {
	t, err := time.Parse(time.RFC3339, rfc3339)
	if err != nil {
		return rfc3339
	}
	t = t.In(loc)
	return fmt.Sprintf("%d %s %d, %02d.%02d %s",
		t.Day(), bulanID[t.Month()-1], t.Year(), t.Hour(), t.Minute(),
		t.Format("MST"))
}

// riwayatPage route lama /riwayat membuka tab Riwayat halaman Live.
func (s *Server) riwayatPage(w http.ResponseWriter, r *http.Request) {
	s.streamingPage(w, r, tabRiwayat, "riwayat", "Riwayat")
}
