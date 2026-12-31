// Package web adalah panel HTTP GoWanStream: setup admin pertama,
// login/logout, sesi cookie, CSRF, dan layout panel slate.
//
// Desain keamanan:
//   - Sesi server-side (tabel sessions), cookie HttpOnly SameSite=Lax,
//     Secure bila request HTTPS (TLS langsung atau X-Forwarded-Proto
//     dari reverse proxy). Catatan: header X-Forwarded-Proto dipercaya
//     apa adanya; di belakang proxy, proxy wajib menimpanya, dan panel
//     sebaiknya hanya bisa diakses lewat proxy itu.
//   - CSRF form panel: token per sesi (sessions.csrf_token) di field
//     csrf_token, dibandingkan constant-time. POST tanpa/salah token
//     ditolak 403.
//   - CSRF form setup/login (belum ada sesi): double-submit cookie.
//     GET form menanam cookie acak HttpOnly gowan_csrf dan token yang
//     sama di form; POST wajib field == cookie. Situs lain tidak bisa
//     membaca cookie itu, jadi tidak bisa mengisi field yang cocok.
//   - Login dibatasi per username (bukan IP: di belakang proxy/tunnel
//     semua berbagi satu RemoteAddr, kunci IP+username mengunci admin
//     sah). Percobaan direservasi ke limiter secara atomik SEBELUM
//     verifikasi argon2, jadi burst paralel tidak bisa semuanya lolos
//     verify; sukses me-refund hitungan. Sesudah 5 gagal terverifikasi
//     berlaku jeda progresif antar-percobaan (5/15/30/60 detik, maks
//     60): selama jeda semua percobaan username itu ditolak 429 tanpa
//     verify dan tanpa memperpanjang jeda, password benar sesudah
//     jeda lewat langsung lolos — admin tidak pernah terkunci permanen,
//     tebakan salah tetap paling cepat 1 per jeda. In-memory: reset
//     saat server restart.
//   - Argon2 (verify login/ganti password, hash setup/ganti password)
//     dibatasi semaphore global 4 bersamaan (4 x 32 MiB); bila penuh
//     permintaan ditolak 429 untuk dicoba lagi, bukan diantrekan,
//     supaya burst tidak menumpuk goroutine + memori.
//   - Pesan login gagal generik dan verifikasi dummy untuk username
//     tak terdaftar, supaya tidak membocorkan username mana yang ada.
package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/awanservers/GoWanStream/internal/assets"
	"github.com/awanservers/GoWanStream/internal/auth"
	"github.com/awanservers/GoWanStream/internal/db"
	"github.com/awanservers/GoWanStream/internal/destinations"
	"github.com/awanservers/GoWanStream/internal/engine"
	"github.com/awanservers/GoWanStream/internal/playlists"
	"github.com/awanservers/GoWanStream/internal/scheduler"
	"github.com/awanservers/GoWanStream/internal/streams"
	"github.com/awanservers/GoWanStream/internal/youtube"
)

//go:embed templates/*.html static/app.css static/aset.js static/playlist.js static/live.js static/jadwal.js static/youtube.js static/shell.js static/favicon.svg
var assetsFS embed.FS

const (
	sessionCookie = "gowan_session"
	csrfCookie    = "gowan_csrf"

	maxFormBytes   = 16 << 10
	minPasswordLen = 8
	maxPasswordLen = 256

	// loginDelayAfterFails gagal terverifikasi sebelum jeda progresif
	// berlaku; juga batas percobaan bersamaan yang direservasi untuk
	// satu username sebelum ada hasil verify.
	loginDelayAfterFails = 5
	// loginFailWindow: entri limiter tanpa gagal terverifikasi selama
	// ini dilupakan (hitungan jeda mulai dari nol lagi).
	loginFailWindow = 15 * time.Minute
	// loginLimiterMaxKeys batas entri limiter; kunci baru saat penuh
	// membuang entri idle tertua supaya map tidak tumbuh tanpa batas
	// oleh username acak.
	loginLimiterMaxKeys = 4096
	// argonMaxConcurrent batas operasi argon2 bersamaan (tiap operasi
	// ~32 MiB); selebihnya ditolak 429, tidak diantrekan.
	argonMaxConcurrent = 4
)

// Server panel web. Buat dengan New, pasang Handler() ke http.Server.
type Server struct {
	db           *sql.DB
	auth         *auth.Store
	settings     *db.Settings
	assets       *assets.Store
	playlists    *playlists.Store
	destinations *destinations.Store
	streams      *streams.Store
	engine       *engine.Manager
	scheduler    *scheduler.Service
	youtube      *youtube.Service
	// streamMu/streamLocks kunci operasi panel per stream
	// (edit/start/stop/restart/hapus tidak balapan, lihat live.go).
	streamMu    sync.Mutex
	streamLocks map[int64]*sync.Mutex
	// sseDone ditutup Close() supaya koneksi SSE halaman Live
	// berakhir dan http.Server.Shutdown tidak menunggu 10 detik.
	sseDone      chan struct{}
	sseCloseOnce sync.Once
	// sseTick/sseHeartbeat irama kirim status + heartbeat SSE;
	// sseWriteTimeout deadline tulis tiap kirim SSE (klien macet
	// diputus, klien sehat deadline-nya digeser terus). Field
	// supaya tes bisa mempercepat/memendekkannya.
	sseTick         time.Duration
	sseHeartbeat    time.Duration
	sseWriteTimeout time.Duration
	// requestDeadline deadline baca/tulis default per request di
	// middleware; field supaya tes membuktikan SSE melewatinya.
	requestDeadline time.Duration
	version         string
	commit          string
	// dataDir folder data (sisa disk Beranda); startedAt awal
	// proses panel ini (uptime Beranda); diskFreeFn sisa disk,
	// field supaya tes bisa memasang nilai tetap.
	dataDir    string
	startedAt  time.Time
	diskFreeFn func(path string) (uint64, error)
	// diskUsageFn total+sisa disk folder data (kartu Beranda).
	diskUsageFn func(path string) (total, free uint64, err error)
	pages       map[string]*template.Template
	limiter     *loginLimiter
	// argon semaphore global operasi argon2 (kapasitas
	// argonMaxConcurrent); ambil dengan acquireArgon.
	argon chan struct{}
	// verifyPassword/hashPassword operasi argon2 mentah; field supaya
	// tes bisa memasang stub penghitung konkurensi. Pemanggil wajib
	// memegang slot acquireArgon selama memanggilnya.
	verifyPassword func(password, hash string) (bool, error)
	hashPassword   func(password string) (string, error)
}

// New menyiapkan server panel di atas database yang sudah dimigrasi.
// dataDir folder data (file aset/thumbnail/upload parsial di dalamnya).
// secret = GOWAN_SECRET (boleh kosong: file kunci otomatis di dataDir;
// terisi tapi terlalu pendek = error, boot gagal jelas).
// version/commit ditampilkan di sidebar (commit boleh kosong).
// Worker probe aset langsung jalan; panggil Close saat shutdown.
func New(database *sql.DB, dataDir, version, commit, secret string) (*Server, error) {
	settings := db.NewSettings(database)
	assetStore, err := assets.NewStore(database, dataDir, settings)
	if err != nil {
		return nil, err
	}
	cipher, err := destinations.NewCipher(secret, dataDir)
	if err != nil {
		return nil, err
	}
	destStore := destinations.NewStore(database, cipher)
	// Engine stream hidup bersama panel (Task 6): supervisor per
	// stream, diperintah halaman Live (Task 7). Dibuat di sini
	// supaya shutdown panel menghentikan semua stream bersih.
	eng, err := engine.New(database, dataDir, destStore, engine.Options{})
	if err != nil {
		return nil, err
	}
	// Reconcile boot eksplisit (desain §6) SEBELUM scheduler tick
	// pertama dan sebelum panel melayani start manual: status
	// aktif basi ditulis stopped, run terbuka basi ditutup —
	// alasan stopping yang sudah tersimpan dipertahankan (crash
	// di tengah stop manual/hapus jadwal/restart manual), sisanya
	// "Server berhenti". Tick boot scheduler sesudahnya
	// melanjutkan jadwal yang masih dalam jendelanya sisa durasi
	// hanya untuk yang terakhir; stop manual/gagal tidak
	// dihidupkan. Urutan ini tidak boleh dibalik.
	reconciled, err := eng.ReconcileBoot()
	if err != nil {
		return nil, fmt.Errorf("reconcile boot: %w", err)
	}
	if reconciled.StreamsStopped > 0 || reconciled.RunsClosed > 0 {
		log.Printf("reconcile boot: %d stream basi dihentikan, %d run terbuka basi ditutup",
			reconciled.StreamsStopped, reconciled.RunsClosed)
	}
	playlistStore := playlists.NewStore(database)
	streamStore := streams.NewStore(database, playlistStore)
	// YouTube API (fase streaming tahap 2): preparer broadcast untuk
	// engine + menu kredensial/channel. Broadcast run basi yang
	// terputus server berhenti ditutup best-effort di latar; panel
	// tidak menunggu Google untuk mulai melayani.
	ytService := youtube.New(database, cipher, destStore, dataDir, "")
	eng.SetYouTubePreparer(ytService)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		ytService.CompleteStaleBroadcasts(ctx)
	}()
	s := &Server{
		db:           database,
		auth:         auth.NewStore(database),
		settings:     settings,
		assets:       assetStore,
		playlists:    playlistStore,
		destinations: destStore,
		streams:      streamStore,
		engine:       eng,
		// Scheduler jadwal hidup bersama panel (Task 8): satu
		// goroutine tick 15 detik di atas engine yang sama.
		// Peringatan kesiapan dari streams.Warnings dicatat
		// scheduler ke riwayat run, bukan menghalangi jadwal.
		scheduler: scheduler.New(database, settings, eng,
			streamStore.Warnings, scheduler.Options{}),
		youtube:         ytService,
		streamLocks:     map[int64]*sync.Mutex{},
		sseDone:         make(chan struct{}),
		sseTick:         time.Second,
		sseHeartbeat:    15 * time.Second,
		sseWriteTimeout: 5 * time.Second,
		requestDeadline: 30 * time.Second,
		version:         version,
		commit:          commit,
		dataDir:         dataDir,
		startedAt:       time.Now(),
		diskFreeFn:      assets.DiskFree,
		diskUsageFn:     assets.DiskUsage,
		pages:           map[string]*template.Template{},
		limiter:         newLoginLimiter(),
		argon:           make(chan struct{}, argonMaxConcurrent),
		verifyPassword:  auth.Verify,
		hashPassword:    auth.HashPassword,
	}
	// Tiap halaman panel = layout + file content-nya; halaman auth
	// berdiri sendiri (define "auth") + logo dari layout.
	defs := map[string][]string{
		"beranda":     {"templates/layout.html", "templates/beranda.html"},
		"aset":        {"templates/layout.html", "templates/aset.html"},
		"playlist":    {"templates/layout.html", "templates/playlist.html"},
		"live":        {"templates/layout.html", "templates/live.html"},
		"jadwal":      {"templates/layout.html", "templates/live.html"},
		"riwayat":     {"templates/layout.html", "templates/live.html"},
		"pengaturan":  {"templates/layout.html", "templates/pengaturan.html"},
		"youtube-api": {"templates/layout.html", "templates/youtube.html"},
		"setup":       {"templates/layout.html", "templates/setup.html"},
		"login":       {"templates/layout.html", "templates/login.html"},
		"about":       {"templates/layout.html", "templates/about.html"},
		"privacy":     {"templates/layout.html", "templates/privacy.html"},
		"terms":       {"templates/layout.html", "templates/terms.html"},
		"tidak-ada":   {"templates/layout.html", "templates/tidak-ada.html"},
	}
	for name, files := range defs {
		t, err := template.ParseFS(assetsFS, files...)
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", name, err)
		}
		s.pages[name] = t
	}
	assetStore.Start(context.Background())
	s.scheduler.Start()
	return s, nil
}

// Engine manajer stream untuk halaman Live/SSE (Task 7) dan
// scheduler (Task 8).
func (s *Server) Engine() *engine.Manager { return s.engine }

// Close menutup koneksi SSE, menghentikan scheduler, menghentikan
// semua stream bersih, lalu worker probe aset. Urutan ini penting:
// SSE berumur panjang harus berakhir dulu supaya
// http.Server.Shutdown sesudahnya tidak menunggu deadline-nya
// (10 detik) hanya karena halaman Live masih terbuka, dan scheduler
// berhenti sebelum engine supaya tick tidak memulai stream baru di
// tengah shutdown. Idempoten (scheduler.Stop, engine.Shutdown dan
// assets.Close aman dipanggil ulang lewat defer + jalur shutdown
// eksplisit main).
func (s *Server) Close() {
	s.sseCloseOnce.Do(func() { close(s.sseDone) })
	s.scheduler.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := s.engine.Shutdown(ctx); err != nil {
		log.Printf("shutdown engine stream: %v", err)
	}
	s.assets.Close()
}

// Handler mengembalikan handler HTTP lengkap dengan header keamanan.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	// Favicon SVG yang sama juga di /favicon.ico supaya permintaan
	// bawaan browser tidak 404 (minor QA v0.1).
	mux.HandleFunc("GET /favicon.svg", s.staticFile("static/favicon.svg", "image/svg+xml"))
	mux.HandleFunc("GET /favicon.ico", s.staticFile("static/favicon.svg", "image/svg+xml"))
	mux.HandleFunc("GET /static/app.css", s.staticFile("static/app.css", "text/css; charset=utf-8"))
	mux.HandleFunc("GET /static/aset.js", s.staticFile("static/aset.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /static/playlist.js", s.staticFile("static/playlist.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /static/live.js", s.staticFile("static/live.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /static/jadwal.js", s.staticFile("static/jadwal.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /static/youtube.js", s.staticFile("static/youtube.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /static/shell.js", s.staticFile("static/shell.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /setup", s.setupForm)
	mux.HandleFunc("POST /setup", s.setupSubmit)
	mux.HandleFunc("GET /login", s.loginForm)
	mux.HandleFunc("POST /login", s.loginSubmit)
	// Halaman publik tanpa login untuk Branding Google Auth
	// Platform (Application home page / Privacy policy / Terms of
	// service URL saat Publish Production).
	mux.HandleFunc("GET /about", s.publicPage("about"))
	mux.HandleFunc("GET /privacy", s.publicPage("privacy"))
	mux.HandleFunc("GET /terms", s.publicPage("terms"))
	mux.Handle("POST /logout", s.requireAuth(http.HandlerFunc(s.logout)))
	// Beranda hanya "/" persis (GET /{$} di registerBerandaRoutes);
	// tanpa {$} pola "GET /" adalah catch-all yang menelan semua
	// alamat tak dikenal.
	s.registerBerandaRoutes(mux)
	s.registerAssetRoutes(mux)
	s.registerPlaylistRoutes(mux)
	s.registerLiveRoutes(mux)
	s.registerJadwalRoutes(mux)
	s.registerYouTubeRoutes(mux)
	// Semua yang tidak cocok route di atas (alamat tak dikenal maupun
	// metode salah, mis. GET /logout): 404 bahasa Indonesia yang sama,
	// bukan 405 Inggris bawaan mux. Sesi tidak disentuh.
	mux.HandleFunc("/", s.notFound)
	return s.securityHeaders(mux)
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; style-src 'self'; "+
				"script-src 'self'; object-src 'none'; base-uri 'self'; "+
				"frame-ancestors 'none'; form-action 'self'")
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			// Halaman panel/auth tidak boleh disimpan cache bersama.
			h.Set("Cache-Control", "no-store")
		}
		// Deadline baca/tulis per request, bukan ReadTimeout/
		// WriteTimeout global http.Server: upload chunk besar dan
		// SSE tidak boleh mati di 30 detik, tapi slow-drip tetap
		// terbatas. Default 30 detik (requestDeadline); chunk upload
		// memperpanjang deadline bacanya per chunk dan baru memasang
		// deadline tulis sesudah chunk diproses; handler SSE
		// menghapus deadline baca dan memasang deadline tulis pendek
		// yang diperbarui sebelum tiap kirim (liveEvents).
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Now().Add(s.requestDeadline))
		_ = rc.SetWriteDeadline(time.Now().Add(s.requestDeadline))
		next.ServeHTTP(w, r)
	})
}

// publicPage halaman publik /about /privacy /terms tanpa login
// (Branding Google Auth Platform). Tautan di dalamnya relatif,
// tidak mengikat domain tertentu.
func (s *Server) publicPage(key string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.render(w, http.StatusOK, key, "publik", pageData{PublikKey: key})
	}
}

// notFound halaman 404 untuk alamat/metode yang tidak dikenal.
func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusNotFound, "tidak-ada", "auth", pageData{})
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) staticFile(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := assetsFS.ReadFile(name)
		if err != nil {
			http.Error(w, "file statis tidak tersedia", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", contentType)
		if r.URL.Query().Get("v") == s.assetVersion() {
			w.Header().Set("Cache-Control", "public, max-age=86400, immutable")
		} else {
			// Tanpa penanda versi jangan disimpan lama: HTML baru
			// dengan CSS/JS lama membuat tampilan rusak.
			w.Header().Set("Cache-Control", "no-cache")
		}
		_, _ = w.Write(body)
	}
}

// ---------- data halaman & menu ----------

type menuItem struct {
	Key   string
	Path  string
	Label string
	// ShortLabel label bottom nav HP bila Label kepanjangan untuk
	// 6 menu sebaris; kosong = pakai Label.
	ShortLabel string
	Icon       template.HTML
	Active     bool
}

// BottomLabel label bottom nav HP.
func (m menuItem) BottomLabel() string {
	if m.ShortLabel != "" {
		return m.ShortLabel
	}
	return m.Label
}

func icon(paths string) template.HTML {
	return template.HTML(`<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">` + paths + `</svg>`)
}

// menus urutan menu sidebar + bottom nav HP. Pengaturan tidak di
// sini: tempatnya hanya menu profil bawah sidebar (avatar topbar
// di HP) bareng Keluar, supaya tidak dobel. Route /pengaturan
// tetap jalan; ikonnya tetap dipakai judul halaman.
var menus = []menuItem{
	{Key: "beranda", Path: "/", Label: "Beranda",
		Icon: icon(`<path d="M3 10.5 12 3l9 7.5"/><path d="M5 9.5V21h14V9.5"/><path d="M9.5 21v-6h5v6"/>`)},
	{Key: "aset", Path: "/aset", Label: "Aset",
		Icon: icon(`<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3 9h18M7 5v14M17 5v14"/>`)},
	{Key: "playlist", Path: "/playlist", Label: "Playlist",
		Icon: icon(`<path d="M8 6h13M8 12h13M8 18h13"/><path d="M3.5 6h.01M3.5 12h.01M3.5 18h.01"/>`)},
	{Key: "live", Path: "/live", Label: "Live",
		Icon: icon(`<circle cx="12" cy="12" r="2"/><path d="M7.5 7.5a6.4 6.4 0 0 0 0 9M16.5 7.5a6.4 6.4 0 0 1 0 9M5 5a10 10 0 0 0 0 14M19 5a10 10 0 0 1 0 14"/>`)},
	{Key: "youtube-api", Path: "/youtube-api", Label: "YouTube API", ShortLabel: "YT API",
		Icon: icon(`<rect x="2.5" y="5" width="19" height="14" rx="4"/><path d="m10 9.5 5 2.5-5 2.5z"/>`)},
}

var pengaturanIcon = icon(`<path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2.2"/><circle cx="9" cy="17" r="2.2"/>`)

type pageData struct {
	Title       string
	Heading     string
	Description string
	// DescriptionHelp keterangan panjang halaman di balik ikon
	// bantuan (?) di samping judul; Description tampil sebaris.
	DescriptionHelp string
	// HeadingIcon ikon menu aktif ukuran judul.
	HeadingIcon template.HTML
	// TZName nama IANA zona aplikasi, TZLabel singkatan tampil
	// topbar (WIB/WITA/WIT atau singkatan zona lain).
	TZName  string
	TZLabel string
	Menus   []menuItem
	// ProfilActive sedang di halaman Pengaturan (menu profil
	// tampil aktif, Pengaturan tidak ada di sidebar/bottom nav).
	ProfilActive bool
	Username     string
	Initial      string
	CSRF         string
	Version      string
	Commit       string
	// AssetVersion penanda cache aset statis (versi-commit),
	// URL /static/...?v=... berubah tiap rilis.
	AssetVersion string
	// PublikKey halaman publik aktif (about/privacy/terms) untuk
	// penanda nav halaman publik.
	PublikKey  string
	Error      string
	Notice     string
	Timezone   string
	Notif      notifData
	Beranda    *berandaPageData
	Pengaturan *pengaturanPageData
	Aset       *asetPageData
	Playlist   *playlistPageData
	Live       *livePageData
	Jadwal     *jadwalPageData
	YouTube    *youtubePageData
}

func (s *Server) baseData(active string, sess auth.Session) pageData {
	ms := make([]menuItem, len(menus))
	for i, m := range menus {
		m.Active = m.Key == active
		ms[i] = m
	}
	initial := "?"
	if r := []rune(strings.TrimSpace(sess.Username)); len(r) > 0 {
		initial = strings.ToUpper(string(r[0]))
	}
	tzName, tzLabel := "Asia/Jakarta", "WIB"
	if tz, err := s.settings.Timezone(); err == nil {
		tzName, tzLabel = tz, timezoneLabel(tz)
	}
	var headingIcon template.HTML
	for _, m := range menus {
		if m.Key == active {
			headingIcon = m.Icon
		}
	}
	if active == "pengaturan" {
		headingIcon = pengaturanIcon
	}
	return pageData{
		HeadingIcon:  headingIcon,
		ProfilActive: active == "pengaturan",
		TZName:       tzName,
		TZLabel:      tzLabel,
		Menus:        ms,
		Username:     sess.Username,
		Initial:      initial,
		CSRF:         sess.CSRFToken,
		Version:      s.version,
		Commit:       s.commit,
		AssetVersion: s.assetVersion(),
		// Lonceng di semua halaman panel, dibaca segar saat
		// halaman dibuka.
		Notif: s.buildNotifications(),
	}
}

// timezoneLabel singkatan zona aplikasi untuk topbar: WIB/WITA/WIT
// untuk zona Indonesia, singkatan resmi zona lain bila ada.
func timezoneLabel(tz string) string {
	switch tz {
	case "Asia/Jakarta", "Asia/Pontianak":
		return "WIB"
	case "Asia/Makassar":
		return "WITA"
	case "Asia/Jayapura":
		return "WIT"
	}
	if loc, err := time.LoadLocation(tz); err == nil {
		if abbr := time.Now().In(loc).Format("MST"); abbr != "" {
			return abbr
		}
	}
	return tz
}

// assetVersion penanda cache aset statis: berubah tiap versi/commit
// sehingga browser tidak memakai CSS/JS rilis sebelumnya.
func (s *Server) assetVersion() string {
	if s.commit != "" {
		return s.version + "-" + s.commit
	}
	return s.version
}

func (s *Server) render(w http.ResponseWriter, status int, page, define string, data pageData) {
	if data.AssetVersion == "" {
		data.Version, data.Commit, data.AssetVersion = s.version, s.commit, s.assetVersion()
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.pages[page].ExecuteTemplate(w, define, data); err != nil {
		// Header sudah terkirim; catat saja.
		log.Printf("render %s: %v", page, err)
	}
}

// ---------- sesi & CSRF ----------

type ctxKey int

const sessionKey ctxKey = iota

func sessionFrom(r *http.Request) auth.Session {
	sess, _ := r.Context().Value(sessionKey).(auth.Session)
	return sess
}

// requireAuth: belum setup → /setup; belum login → /login.
func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		has, err := s.auth.HasUser()
		if err != nil {
			s.serverError(w, err)
			return
		}
		if !has {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		cookie, err := r.Cookie(sessionCookie)
		if err != nil || cookie.Value == "" {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		sess, err := s.auth.SessionByToken(cookie.Value)
		if errors.Is(err, auth.ErrNotFound) {
			clearCookie(w, r, sessionCookie)
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if err != nil {
			s.serverError(w, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey, sess)))
	})
}

// checkSessionCSRF memvalidasi field csrf_token terhadap token sesi.
func checkSessionCSRF(w http.ResponseWriter, r *http.Request, sess auth.Session) bool {
	got := r.PostFormValue("csrf_token")
	if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(sess.CSRFToken)) != 1 {
		http.Error(w, "Token CSRF tidak valid. Muat ulang halaman lalu coba lagi.", http.StatusForbidden)
		return false
	}
	return true
}

// checkSessionCSRFHeader sama seperti checkSessionCSRF tapi token dari
// header X-CSRF-Token (endpoint API/fetch yang body-nya bukan form).
func checkSessionCSRFHeader(w http.ResponseWriter, r *http.Request, sess auth.Session) bool {
	got := r.Header.Get("X-CSRF-Token")
	if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(sess.CSRFToken)) != 1 {
		writeJSONError(w, http.StatusForbidden, "Token CSRF tidak valid. Muat ulang halaman lalu coba lagi.")
		return false
	}
	return true
}

// requireAuthAPI seperti requireAuth, tapi penolakan berupa 401 JSON
// (bukan redirect HTML) supaya fetch upload tahu sesi habis.
func (s *Server) requireAuthAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		has, err := s.auth.HasUser()
		if err != nil {
			s.serverError(w, err)
			return
		}
		cookie, cerr := r.Cookie(sessionCookie)
		if !has || cerr != nil || cookie.Value == "" {
			writeJSONError(w, http.StatusUnauthorized, "Belum login. Masuk dulu lalu coba lagi.")
			return
		}
		sess, err := s.auth.SessionByToken(cookie.Value)
		if errors.Is(err, auth.ErrNotFound) {
			clearCookie(w, r, sessionCookie)
			writeJSONError(w, http.StatusUnauthorized, "Sesi berakhir. Masuk lagi lalu coba lagi.")
			return
		}
		if err != nil {
			s.serverError(w, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey, sess)))
	})
}

func isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto := r.Header.Get("X-Forwarded-Proto")
	if i := strings.IndexByte(proto, ','); i >= 0 {
		proto = proto[:i]
	}
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}

func setCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge int, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		Expires:  expires,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
}

func clearCookie(w http.ResponseWriter, r *http.Request, name string) {
	setCookie(w, r, name, "", -1, time.Unix(0, 0))
}

// preSessionCSRF mengembalikan token CSRF pra-sesi untuk form
// setup/login, menanam cookie-nya bila belum ada. Token yang sudah ada
// dipakai ulang supaya dua tab form tidak saling membatalkan.
func preSessionCSRF(w http.ResponseWriter, r *http.Request) (string, error) {
	if c, err := r.Cookie(csrfCookie); err == nil && validTokenShape(c.Value) {
		return c.Value, nil
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	setCookie(w, r, csrfCookie, token, 2*60*60, time.Now().Add(2*time.Hour))
	return token, nil
}

func validTokenShape(v string) bool {
	if len(v) < 32 || len(v) > 128 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(v)
	return err == nil
}

// checkPreSessionCSRF memvalidasi double-submit cookie form setup/login.
func checkPreSessionCSRF(w http.ResponseWriter, r *http.Request) bool {
	c, err := r.Cookie(csrfCookie)
	got := r.PostFormValue("csrf_token")
	if err != nil || c.Value == "" || got == "" ||
		subtle.ConstantTimeCompare([]byte(got), []byte(c.Value)) != 1 {
		http.Error(w, "Token CSRF tidak valid. Muat ulang halaman lalu coba lagi.", http.StatusForbidden)
		return false
	}
	return true
}

// renderTooMany respons 429 halaman auth dengan header Retry-After
// (detik, dibulatkan ke atas, minimal 1).
func (s *Server) renderTooMany(w http.ResponseWriter, page string, data pageData, retryAfter time.Duration, msg string) {
	secs := int((retryAfter + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	data.Error = msg
	s.render(w, http.StatusTooManyRequests, page, "auth", data)
}

func (s *Server) serverError(w http.ResponseWriter, err error) {
	log.Printf("error panel: %v", err)
	http.Error(w, "Terjadi kesalahan di server. Coba lagi.", http.StatusInternalServerError)
}

// maxKoleksiFormBytes batas form koleksi/bulk (modal picker
// video_id/audio_id, bulk item_id, reorder): 1000+1000 item id
// jauh melewati batas form biasa 16 KiB, jadi form ini diberi
// 256 KiB (belasan ribu id). Lewat batas = pesan jelas, bukan
// gagal diam-diam.
const maxKoleksiFormBytes = 256 << 10

// parseForm membatasi ukuran body lalu mem-parse form POST.
func parseForm(w http.ResponseWriter, r *http.Request) bool {
	return parseFormLimit(w, r, maxFormBytes)
}

func parseFormLimit(w http.ResponseWriter, r *http.Request, maxBytes int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, fmt.Sprintf(
			"Form tidak valid atau terlalu besar (maksimal %d KiB). Kurangi jumlah item yang dipilih lalu coba lagi.",
			maxBytes>>10), http.StatusBadRequest)
		return false
	}
	return true
}

// startSession membuat sesi DB + cookie sesi, menghapus cookie CSRF
// pra-sesi, lalu redirect ke panel.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID int64) {
	token, _, expires, err := s.auth.CreateSession(userID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	clearCookie(w, r, csrfCookie)
	setCookie(w, r, sessionCookie, token, int(auth.SessionLifetime/time.Second), expires)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// ---------- setup ----------

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{3,32}$`)

func validateUsername(username string) string {
	if !usernameRe.MatchString(username) {
		return "Username harus 3–32 karakter: huruf, angka, titik, garis bawah, atau strip."
	}
	return ""
}

func validatePassword(password, confirm string) string {
	if utf8.RuneCountInString(password) < minPasswordLen {
		return "Password minimal 8 karakter."
	}
	if len(password) > maxPasswordLen {
		return "Password terlalu panjang (maksimal 256 karakter)."
	}
	if password != confirm {
		return "Password yang diulangi tidak sama. Periksa lagi."
	}
	return ""
}

func (s *Server) setupForm(w http.ResponseWriter, r *http.Request) {
	has, err := s.auth.HasUser()
	if err != nil {
		s.serverError(w, err)
		return
	}
	if has {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	csrf, err := preSessionCSRF(w, r)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, http.StatusOK, "setup", "auth", pageData{CSRF: csrf})
}

func (s *Server) setupSubmit(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	if !checkPreSessionCSRF(w, r) {
		return
	}
	has, err := s.auth.HasUser()
	if err != nil {
		s.serverError(w, err)
		return
	}
	if has {
		// Setup hanya sekali; POST sesudah ada user ditolak.
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	confirm := r.PostFormValue("confirm_password")
	if msg := validateUsername(username); msg != "" {
		s.render(w, http.StatusBadRequest, "setup", "auth",
			pageData{CSRF: r.PostFormValue("csrf_token"), Username: username, Error: msg})
		return
	}
	if msg := validatePassword(password, confirm); msg != "" {
		s.render(w, http.StatusBadRequest, "setup", "auth",
			pageData{CSRF: r.PostFormValue("csrf_token"), Username: username, Error: msg})
		return
	}
	release, ok := s.acquireArgon()
	if !ok {
		s.renderTooMany(w, "setup", pageData{
			CSRF: r.PostFormValue("csrf_token"), Username: username,
		}, time.Second, "Server sedang sibuk. Tunggu sebentar lalu coba lagi.")
		return
	}
	hash, err := s.hashPassword(password)
	release()
	if err != nil {
		s.serverError(w, err)
		return
	}
	// CreateFirstUser mengecek ulang di dalam transaksi: setup dobel
	// bersamaan hanya satu yang menang.
	userID, err := s.auth.CreateFirstUser(username, hash)
	if errors.Is(err, auth.ErrSetupDone) {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.startSession(w, r, userID)
}

// ---------- login / logout ----------

func (s *Server) loginForm(w http.ResponseWriter, r *http.Request) {
	has, err := s.auth.HasUser()
	if err != nil {
		s.serverError(w, err)
		return
	}
	if !has {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		if _, err := s.auth.SessionByToken(c.Value); err == nil {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
	}
	csrf, err := preSessionCSRF(w, r)
	if err != nil {
		s.serverError(w, err)
		return
	}
	data := pageData{CSRF: csrf}
	if r.URL.Query().Get("ok") == "keluar" {
		data.Notice = "Sudah keluar. Sampai jumpa."
	}
	s.render(w, http.StatusOK, "login", "auth", data)
}

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	if !checkPreSessionCSRF(w, r) {
		return
	}
	has, err := s.auth.HasUser()
	if err != nil {
		s.serverError(w, err)
		return
	}
	if !has {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	renderGagal := func() {
		s.render(w, http.StatusUnauthorized, "login", "auth", pageData{
			CSRF:     r.PostFormValue("csrf_token"),
			Username: username,
			Error:    "Username atau password salah.",
		})
	}
	if len(password) > maxPasswordLen {
		// Password tersimpan tidak pernah sepanjang ini (setup/ganti
		// password menolaknya), jadi percobaan ini pasti gagal: tolak
		// generik tanpa argon2 dan tanpa menghitung ke limiter —
		// menghitungnya hanya memberi jalan murah memicu jeda admin.
		renderGagal()
		return
	}

	// Reservasi SEBELUM verify, atomik di limiter: burst paralel
	// terhitung sejak masuk, bukan sesudah verify selesai. Kunci per
	// username (tanpa IP) supaya admin di belakang proxy/tunnel tidak
	// terkunci oleh tebakan orang lain yang berbagi IP yang sama;
	// gantinya jeda progresif maks 60 detik, bukan kunci permanen.
	reservation, retryAfter, outcome := s.limiter.reserve(loginKey(username))
	if outcome != reserveOK {
		msg := "Server sedang sibuk memeriksa percobaan masuk. Tunggu sebentar lalu coba lagi."
		if outcome == reserveDelay {
			secs := int((retryAfter + time.Second - 1) / time.Second)
			msg = fmt.Sprintf("Terlalu banyak percobaan masuk yang gagal. Tunggu %d detik lalu coba lagi.", secs)
		}
		s.renderTooMany(w, "login", pageData{
			CSRF:     r.PostFormValue("csrf_token"),
			Username: username,
		}, retryAfter, msg)
		return
	}

	// Username tak terdaftar tetap diverifikasi terhadap dummy hash
	// supaya pesan dan waktunya sama dengan password salah, dan
	// kegagalannya terhitung ke limiter sama seperti user asli.
	hash := auth.DummyHash
	var userID int64
	user, err := s.auth.UserByUsername(username)
	if err == nil {
		hash = user.PasswordHash
		userID = user.ID
	} else if !errors.Is(err, auth.ErrNotFound) {
		reservation.refund()
		s.serverError(w, err)
		return
	}

	// Semaphore argon2 global: penuh = 429 + refund reservasi (belum
	// diverifikasi, jadi tidak dihitung gagal), bukan antre.
	release, ok := s.acquireArgon()
	if !ok {
		reservation.refund()
		s.renderTooMany(w, "login", pageData{
			CSRF:     r.PostFormValue("csrf_token"),
			Username: username,
		}, time.Second, "Server sedang sibuk memeriksa percobaan masuk. Tunggu sebentar lalu coba lagi.")
		return
	}
	verified, verr := s.verifyPassword(password, hash)
	release()
	if verr != nil {
		// Hash tersimpan rusak: perlakukan sebagai gagal, catat.
		log.Printf("verifikasi password user %q: %v", username, verr)
	}
	if !verified || userID == 0 {
		reservation.fail()
		renderGagal()
		return
	}
	reservation.success()
	s.startSession(w, r, userID)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	sess := sessionFrom(r)
	if !checkSessionCSRF(w, r, sess) {
		return
	}
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.auth.DeleteSession(c.Value); err != nil {
			s.serverError(w, err)
			return
		}
	}
	clearCookie(w, r, sessionCookie)
	http.Redirect(w, r, "/login?ok=keluar", http.StatusSeeOther)
}

// ---------- ganti password ----------

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	sess := sessionFrom(r)
	if !checkSessionCSRF(w, r, sess) {
		return
	}
	renderErr := func(status int, msg string) {
		data := s.baseData("pengaturan", sess)
		data.Title = "Pengaturan"
		data.Heading = "Pengaturan"
		data.Description = "Zona waktu aplikasi, batas upload, dan keamanan akun."
		s.renderPengaturanErrorTab(w, data, status, msg, "password")
	}

	current := r.PostFormValue("current_password")
	next := r.PostFormValue("new_password")
	confirm := r.PostFormValue("confirm_password")

	user, err := s.auth.UserByUsername(sess.Username)
	if err != nil {
		s.serverError(w, err)
		return
	}
	ok := false
	if len(current) <= maxPasswordLen {
		release, acquired := s.acquireArgon()
		if !acquired {
			renderErr(http.StatusTooManyRequests, "Server sedang sibuk. Tunggu sebentar lalu coba lagi.")
			return
		}
		verified, verr := s.verifyPassword(current, user.PasswordHash)
		release()
		if verr != nil {
			log.Printf("verifikasi password lama user %q: %v", sess.Username, verr)
		}
		ok = verified
	}
	if !ok {
		renderErr(http.StatusBadRequest, "Password lama salah.")
		return
	}
	if msg := validatePassword(next, confirm); msg != "" {
		renderErr(http.StatusBadRequest, msg)
		return
	}
	release, acquired := s.acquireArgon()
	if !acquired {
		renderErr(http.StatusTooManyRequests, "Server sedang sibuk. Tunggu sebentar lalu coba lagi.")
		return
	}
	hash, err := s.hashPassword(next)
	release()
	if err != nil {
		s.serverError(w, err)
		return
	}
	// Ganti password + rotasi sesi ini + cabut semua sesi lain dalam
	// satu transaksi: token sesi lama (termasuk sesi ini) dan CSRF
	// lama mati, cookie diganti token baru.
	token, expires, err := s.auth.ChangePasswordAndRotateSession(sess.UserID, hash)
	if err != nil {
		s.serverError(w, err)
		return
	}
	setCookie(w, r, sessionCookie, token, int(auth.SessionLifetime/time.Second), expires)
	http.Redirect(w, r, "/pengaturan?ok=password", http.StatusSeeOther)
}

// ---------- rate limit login + semaphore argon2 ----------

// acquireArgon mengambil satu slot operasi argon2 global tanpa
// mengantre: penuh mengembalikan ok=false dan pemanggil menolak 429.
// Slot yang didapat wajib dilepas dengan release sesudah operasi.
func (s *Server) acquireArgon() (release func(), ok bool) {
	select {
	case s.argon <- struct{}{}:
		return func() { <-s.argon }, true
	default:
		return nil, false
	}
}

// loginKey kunci limiter per username: huruf kecil, tanpa spasi tepi.
// Username sangat panjang di-hash supaya kunci map tetap pendek.
func loginKey(username string) string {
	key := strings.ToLower(strings.TrimSpace(username))
	if len(key) > 64 {
		sum := sha256.Sum256([]byte(key))
		return "h:" + hex.EncodeToString(sum[:])
	}
	return key
}

// loginDelay jeda wajib sesudah fails gagal terverifikasi berturut-turut
// sebelum percobaan berikutnya untuk username yang sama boleh
// diverifikasi. Di bawah ambang tidak ada jeda; sesudahnya bertingkat
// 5/15/30 lalu maks 60 detik — cukup lambat untuk tebakan, tidak
// pernah mengunci admin sah lebih dari semenit dari gagal terakhir.
func loginDelay(fails int) time.Duration {
	switch {
	case fails < loginDelayAfterFails:
		return 0
	case fails == loginDelayAfterFails:
		return 5 * time.Second
	case fails == loginDelayAfterFails+1:
		return 15 * time.Second
	case fails == loginDelayAfterFails+2:
		return 30 * time.Second
	default:
		return 60 * time.Second
	}
}

type reserveOutcome int

const (
	reserveOK reserveOutcome = iota
	// reserveDelay username sedang dalam jeda progresif.
	reserveDelay
	// reserveBusy terlalu banyak percobaan username ini yang sedang
	// diverifikasi bersamaan.
	reserveBusy
)

// loginEntry keadaan limiter satu username. fails = gagal terverifikasi
// berturut-turut (reset oleh sukses); inflight = reservasi yang belum
// ada hasil verify-nya; nextAllowed = akhir jeda progresif;
// lastSeen = gagal terverifikasi terakhir (untuk kedaluwarsa entri).
type loginEntry struct {
	fails       int
	inflight    int
	nextAllowed time.Time
	lastSeen    time.Time
}

// loginLimiter pembatas login per username, in-memory (reset saat
// server restart). Semua mutasi di bawah mu: reservasi sebelum verify
// dan pencatatan hasil sesudahnya atomik terhadap burst paralel.
type loginLimiter struct {
	mu      sync.Mutex
	entries map[string]*loginEntry
	now     func() time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{entries: map[string]*loginEntry{}, now: time.Now}
}

// reserve mendaftarkan satu percobaan login SEBELUM verifikasi.
// Ditolak (tanpa mengubah keadaan, jadi spam selama jeda tidak
// memperpanjang jeda) bila username masih dalam jeda progresif, atau
// percobaan bersamaannya sudah mencapai batas: loginDelayAfterFails
// saat belum ada gagal, menyusut seiring gagal, dan tepat 1 sesudah
// jeda lewat — jadi burst paralel paling banyak loginDelayAfterFails
// yang sampai verify, dan sesudah ambang tebakan berikutnya hanya
// satu per jeda. Reservasi yang diterima wajib ditutup tepat satu
// dari fail/success/refund.
func (l *loginLimiter) reserve(key string) (*loginReservation, time.Duration, reserveOutcome) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	entry, ok := l.entries[key]
	if ok && entry.inflight == 0 && now.Sub(entry.lastSeen) > loginFailWindow {
		// Entri lama dilupakan: hitungan jeda mulai dari nol.
		delete(l.entries, key)
		ok = false
	}
	if !ok {
		if len(l.entries) >= loginLimiterMaxKeys {
			l.pruneExpiredLocked(now)
		}
		if len(l.entries) >= loginLimiterMaxKeys {
			l.evictOldestIdleLocked()
		}
		entry = &loginEntry{lastSeen: now}
		l.entries[key] = entry
	}
	if now.Before(entry.nextAllowed) {
		return nil, entry.nextAllowed.Sub(now), reserveDelay
	}
	maxInflight := loginDelayAfterFails - entry.fails
	if maxInflight < 1 {
		maxInflight = 1
	}
	if entry.inflight >= maxInflight {
		return nil, time.Second, reserveBusy
	}
	entry.inflight++
	return &loginReservation{limiter: l, key: key, entry: entry}, 0, reserveOK
}

// pruneExpiredLocked membuang entri idle yang sudah kedaluwarsa.
func (l *loginLimiter) pruneExpiredLocked(now time.Time) {
	for key, entry := range l.entries {
		if entry.inflight == 0 && now.Sub(entry.lastSeen) > loginFailWindow {
			delete(l.entries, key)
		}
	}
}

// evictOldestIdleLocked membuang satu entri idle tertua (lastSeen
// paling lama) supaya kunci baru tetap bisa masuk saat map penuh oleh
// username acak; entri yang sedang diverifikasi tidak dibuang.
func (l *loginLimiter) evictOldestIdleLocked() {
	oldestKey := ""
	var oldest time.Time
	for key, entry := range l.entries {
		if entry.inflight > 0 {
			continue
		}
		if oldestKey == "" || entry.lastSeen.Before(oldest) {
			oldestKey, oldest = key, entry.lastSeen
		}
	}
	if oldestKey != "" {
		delete(l.entries, oldestKey)
	}
}

// loginReservation satu percobaan login yang sudah terdaftar di
// limiter dan belum ada hasilnya. Penutupan idempoten: panggilan
// kedua dan seterusnya tidak berpengaruh.
type loginReservation struct {
	limiter *loginLimiter
	key     string
	entry   *loginEntry
	done    bool // dijaga limiter.mu
}

// finish menutup reservasi di bawah mu; apply mengubah entri.
func (r *loginReservation) finish(apply func(now time.Time)) {
	l := r.limiter
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.done {
		return
	}
	r.done = true
	r.entry.inflight--
	apply(l.now())
	if r.entry.fails == 0 && r.entry.inflight == 0 {
		delete(l.entries, r.key)
	}
}

// fail mencatat gagal terverifikasi: hitungan naik dan jeda progresif
// berikutnya mulai dari sekarang.
func (r *loginReservation) fail() {
	r.finish(func(now time.Time) {
		r.entry.fails++
		r.entry.lastSeen = now
		r.entry.nextAllowed = now.Add(loginDelay(r.entry.fails))
	})
}

// success me-refund hitungan: sukses menghapus gagal berturut-turut
// dan jeda username ini.
func (r *loginReservation) success() {
	r.finish(func(now time.Time) {
		r.entry.fails = 0
		r.entry.nextAllowed = time.Time{}
		r.entry.lastSeen = now
	})
}

// refund membatalkan reservasi yang tidak jadi diverifikasi (semaphore
// argon2 penuh / error server): tidak dihitung gagal dan tidak
// memperpanjang umur entri.
func (r *loginReservation) refund() {
	r.finish(func(time.Time) {})
}
