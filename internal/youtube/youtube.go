// Package youtube integrasi YouTube Data API v3 GoWanStream (fase
// streaming tahap 2): kredensial OAuth client milik user, channel
// tertaut, persiapan broadcast per run, dan rotasi grup
// Judul/Thumbnail. Keputusan + sumber resmi: docs/youtube-api-design.md.
//
// Secret (client secret, refresh token, stream key API) tidak pernah
// tampil utuh, masuk log, atau masuk pesan error. Client secret dan
// refresh token terenkripsi AES-256-GCM mekanisme kunci existing
// (destinations.Cipher) dengan AAD khusus per jenis secret.
package youtube

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/awanservers/GoWanStream/internal/destinations"
)

// Scope OAuth tersempit yang menutup metode yang dipakai:
// force-ssl untuk liveBroadcasts/liveStreams/videos.update/
// thumbnails.set, readonly untuk channels.list mine (nama/avatar).
const Scope = "https://www.googleapis.com/auth/youtube.force-ssl " +
	"https://www.googleapis.com/auth/youtube.readonly"

// Status channel tertaut.
const (
	StatusTerhubung   = "terhubung"
	StatusKedaluwarsa = "kedaluwarsa" // refresh invalid_grant: kedaluwarsa/dicabut
	StatusTerputus    = "terputus"
)

// Category satu kategori video yang bisa diasosiasikan
// (videoCategories.list, assignable=true). Daftar statis: ID stabil
// dan menghemat kuota; tidak memanggil API tiap halaman dibuka.
type Category struct {
	ID    string
	Label string
}

// Categories kategori assignable YouTube.
var Categories = []Category{
	{"1", "Film & Animation"},
	{"2", "Autos & Vehicles"},
	{"10", "Music"},
	{"15", "Pets & Animals"},
	{"17", "Sports"},
	{"19", "Travel & Events"},
	{"20", "Gaming"},
	{"22", "People & Blogs"},
	{"23", "Comedy"},
	{"24", "Entertainment"},
	{"25", "News & Politics"},
	{"26", "Howto & Style"},
	{"27", "Education"},
	{"28", "Science & Technology"},
	{"29", "Nonprofits & Activism"},
}

// ValidCategory true bila id kategori assignable dikenal.
func ValidCategory(id string) bool {
	for _, c := range Categories {
		if c.ID == id {
			return true
		}
	}
	return false
}

// AdsIntervals pilihan interval iklan berkala yang sah menurut API:
// repeatIntervalSecs 360-3600 kelipatan 360 detik.
var AdsIntervals = []int{6, 12, 18, 24, 30, 36, 42, 48, 54, 60}

// ErrValidation pesan validasi siap tampil ke user.
type ErrValidation struct{ Message string }

func (e *ErrValidation) Error() string { return e.Message }

var ErrNotFound = errors.New("tidak ditemukan")

// Config kredensial OAuth client tersimpan (secret tidak ikut keluar).
type Config struct {
	ClientID   string
	HasSecret  bool
	SecretMask string // selalu •••• bila terisi
	UpdatedAt  string
}

// Channel channel YouTube tertaut (tanpa token apa pun).
type Channel struct {
	ID            int64
	ChannelID     string
	Title         string
	AvatarURL     string
	Status        string
	StatusDetail  string
	ConnectedAt   string
	LastCheckedAt string
}

// StatusLabel label tampil status channel, jujur soal
// kedaluwarsa/dicabut yang tidak bisa dibedakan API.
func (c Channel) StatusLabel() string {
	switch c.Status {
	case StatusTerhubung:
		return "Terhubung"
	case StatusKedaluwarsa:
		return "Kedaluwarsa/dicabut — tautkan ulang"
	case StatusTerputus:
		return "Terputus"
	}
	return c.Status
}

// Service layanan YouTube API di atas database + cipher existing.
// Endpoint Google bisa diganti tes (server palsu lokal); produksi
// memakai bawaan resmi.
type Service struct {
	db      *sql.DB
	cipher  *destinations.Cipher
	dests   *destinations.Store
	dataDir string
	ffmpeg  string
	http    *http.Client
	nowFn   func() time.Time

	// Endpoint (tanpa slash ekor). Diekspor untuk tes server palsu.
	AuthURL    string // halaman otorisasi Google
	TokenURL   string
	RevokeURL  string
	APIBase    string // https://youtube.googleapis.com/youtube/v3
	UploadBase string // https://youtube.googleapis.com/upload/youtube/v3

	// PollInterval/PollTimeout menunggu streamStatus active sebelum
	// transition live. Tes mengecilkannya.
	PollInterval time.Duration
	PollTimeout  time.Duration

	mu     sync.Mutex
	tokens map[int64]cachedToken // channel DB id -> access token

	// guardMu kunci bersama jalur persiapan siaran vs
	// disconnect/ganti kredensial: PrepareYouTube memegang sisi
	// baca selama panggilan Google-nya lalu meneruskannya ke sesi
	// (guardHeld) sampai GoLive/Complete, Complete broadcast dan
	// cleanup boot memegangnya selama penutupan, Disconnect/
	// SaveConfig mengambil sisi tulis. Yang kalah ditolak/gagal
	// jujur, tidak saling mendahului: tanpa ini disconnect bisa
	// lolos cek run aktif (start belum mencatat run, atau run
	// sesi basi sudah tertutup sebelum Complete-nya), revoke
	// jaringan lambat, lalu menghapus token selagi persiapan/
	// penutupan membuat/menutup broadcast yang sesudahnya tidak
	// bisa ditutup panel. Sesudah GoLive run engine terbuka dan
	// cek activeAPIRun yang menolak disconnect/ganti kredensial
	// selama live.
	guardMu sync.RWMutex
	// writerMu menserialisasi Disconnect vs SaveConfig (dan
	// sesamanya) sebelum guardMu: klik ganda disconnect menunggu
	// lalu sukses idempoten, bukan ditolak seolah persiapan
	// berjalan. Urutan kunci selalu writerMu -> guardMu.
	writerMu sync.Mutex
}

type cachedToken struct {
	token   string
	expires time.Time
}

// New membuat Service. ffmpeg dipakai konversi thumbnail WEBP/GIF
// ke JPEG; kosong = "ffmpeg" dari PATH.
func New(database *sql.DB, cipher *destinations.Cipher,
	dests *destinations.Store, dataDir, ffmpeg string) *Service {
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	return &Service{
		db:           database,
		cipher:       cipher,
		dests:        dests,
		dataDir:      dataDir,
		ffmpeg:       ffmpeg,
		http:         &http.Client{Timeout: 30 * time.Second},
		nowFn:        time.Now,
		AuthURL:      "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:     "https://oauth2.googleapis.com/token",
		RevokeURL:    "https://oauth2.googleapis.com/revoke",
		APIBase:      "https://youtube.googleapis.com/youtube/v3",
		UploadBase:   "https://youtube.googleapis.com/upload/youtube/v3",
		PollInterval: 2 * time.Second,
		PollTimeout:  90 * time.Second,
		tokens:       map[int64]cachedToken{},
	}
}

func (s *Service) now() time.Time { return s.nowFn().UTC() }
func nowStr(t time.Time) string   { return t.UTC().Format(time.RFC3339) }

// ---------- kredensial client ----------

// GetConfig kredensial client tersimpan (secret hanya ••••).
func (s *Service) GetConfig() (Config, error) {
	var cfg Config
	var blob []byte
	err := s.db.QueryRow(`SELECT client_id, client_secret_encrypted, updated_at
		FROM youtube_config WHERE id = 1`).
		Scan(&cfg.ClientID, &blob, &cfg.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	cfg.HasSecret = len(blob) > 0
	if cfg.HasSecret {
		cfg.SecretMask = "••••"
	}
	return cfg, nil
}

// SaveConfig menyimpan client ID + secret manual. Secret kosong =
// pertahankan secret lama, hanya bila client ID tidak berubah;
// ganti client ID wajib isi secret barunya.
func (s *Service) SaveConfig(clientID, clientSecret string) error {
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	if clientID == "" {
		return &ErrValidation{"Client ID tidak boleh kosong. Salin dari Google Cloud Console (APIs & Services → Credentials)."}
	}
	if !strings.HasSuffix(clientID, ".apps.googleusercontent.com") {
		return &ErrValidation{"Client ID tidak berbentuk client Google (harus berakhiran .apps.googleusercontent.com). Periksa lagi salinannya."}
	}
	existing, err := s.GetConfig()
	if err != nil {
		return err
	}
	if clientSecret == "" {
		if existing.ClientID == clientID && existing.HasSecret {
			return nil // tidak ada yang berubah
		}
		return &ErrValidation{"Client secret wajib diisi untuk client ID ini. Salin dari Google Cloud Console, atau upload file JSON client_secret."}
	}
	// Kunci bersama persiapan siaran (lihat guardMu): ganti
	// kredensial dan persiapan yang sedang jalan tidak boleh
	// saling mendahului. Yang kalah ditolak jelas.
	s.writerMu.Lock()
	defer s.writerMu.Unlock()
	if !s.guardMu.TryLock() {
		return &ErrValidation{"Kredensial Google tidak bisa diganti selagi siaran YouTube sedang disiapkan/ditutup. Tunggu proses itu selesai lalu stop sesi itu, baru ganti kredensial; mengganti client di tengah persiapan membuat broadcast-nya tidak bisa ditutup panel."}
	}
	defer s.guardMu.Unlock()
	// Baca ulang di dalam kunci: keputusan client berubah harus
	// dari keadaan terakhir, bukan bacaan sebelum kunci.
	existing, err = s.GetConfig()
	if err != nil {
		return err
	}
	// Mengganti kredensial selagi sesi API berjalan akan memutus
	// kemampuan panel menutup broadcast-nya (Complete butuh token
	// client yang sama): tolak jelas, bukan diam-diam merusak live.
	if name, active, err := s.activeAPIRun(0); err != nil {
		return err
	} else if active {
		return &ErrValidation{fmt.Sprintf(
			"Kredensial Google tidak bisa diganti selagi sesi YouTube API “%s” sedang berjalan/disiapkan. Stop sesi itu dulu, baru ganti kredensial; mengganti client di tengah live membuat broadcast-nya tidak bisa ditutup panel.",
			name)}
	}
	blob, err := s.cipher.EncryptAAD(clientSecret,
		destinations.AADYouTubeClientSecret)
	if err != nil {
		return err
	}
	clientChanged := existing.ClientID != "" && existing.ClientID != clientID
	_, err = s.db.Exec(`INSERT INTO youtube_config
		(id, client_id, client_secret_encrypted, updated_at)
		VALUES (1, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET client_id = excluded.client_id,
			client_secret_encrypted = excluded.client_secret_encrypted,
			updated_at = excluded.updated_at`,
		clientID, blob, nowStr(s.now()))
	if err != nil {
		return err
	}
	if clientChanged {
		// Refresh token channel diterbitkan untuk client lama;
		// client baru akan ditolak Google (invalid_client).
		// Tandai jujur perlu taut ulang sekarang, bukan menunggu
		// start berikutnya gagal membingungkan.
		s.mu.Lock()
		s.tokens = map[int64]cachedToken{}
		s.mu.Unlock()
		if _, err := s.db.Exec(`UPDATE youtube_channels SET
			status = ?, status_detail = ?, updated_at = ?
			WHERE refresh_token_encrypted IS NOT NULL
			  AND length(refresh_token_encrypted) > 0`,
			StatusKedaluwarsa,
			"Kredensial client Google diganti; refresh token lama milik client sebelumnya (invalid_client). Tautkan ulang channel ini.",
			nowStr(s.now())); err != nil {
			return err
		}
	}
	return nil
}

// activeAPIRun sesi YouTube API yang run-nya masih terbuka
// (disiapkan/live) untuk channel ini; channelDBID 0 = channel mana
// pun. Nama sesi untuk pesan penolakan.
func (s *Service) activeAPIRun(channelDBID int64) (string, bool, error) {
	var name string
	q := `SELECT stream_name FROM runs
		WHERE result IS NULL AND yt_channel_id IS NOT NULL`
	args := []any{}
	if channelDBID > 0 {
		q += ` AND yt_channel_id = ?`
		args = append(args, channelDBID)
	}
	q += ` ORDER BY id DESC LIMIT 1`
	err := s.db.QueryRow(q, args...).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return name, true, nil
}

// clientSecretJSON bentuk file JSON unduhan Google Cloud.
type clientSecretJSON struct {
	Web *struct {
		ClientID     string   `json:"client_id"`
		ClientSecret string   `json:"client_secret"`
		RedirectURIs []string `json:"redirect_uris"`
	} `json:"web"`
	Installed *struct {
		ClientID string `json:"client_id"`
	} `json:"installed"`
}

// SaveConfigJSON menyimpan kredensial dari file JSON client_secret
// tipe Web application. Mengembalikan daftar redirect URI yang
// terdaftar di file itu supaya UI bisa memperingatkan bila URI panel
// belum termasuk. Tipe installed (desktop) ditolak jelas: alur web
// server butuh client Web application.
func (s *Service) SaveConfigJSON(raw []byte) ([]string, error) {
	if len(raw) > 64*1024 {
		return nil, &ErrValidation{"File JSON terlalu besar untuk file client_secret. Pastikan file yang diupload benar."}
	}
	var parsed clientSecretJSON
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, &ErrValidation{"File itu bukan JSON client_secret yang valid. Unduh ulang dari Google Cloud Console (Credentials → client OAuth → Download JSON)."}
	}
	if parsed.Web == nil {
		if parsed.Installed != nil {
			return nil, &ErrValidation{"JSON itu client tipe Desktop/installed. Panel butuh client tipe Web application: buat OAuth client baru tipe Web application di Google Cloud Console, daftarkan redirect URI panel, lalu upload JSON-nya."}
		}
		return nil, &ErrValidation{"JSON tidak memuat client web. Pastikan file unduhan OAuth client tipe Web application dari Google Cloud Console."}
	}
	if err := s.SaveConfig(parsed.Web.ClientID, parsed.Web.ClientSecret); err != nil {
		return nil, err
	}
	return parsed.Web.RedirectURIs, nil
}

// credentials client ID + secret plaintext (internal saja).
func (s *Service) credentials() (string, string, error) {
	var clientID string
	var blob []byte
	err := s.db.QueryRow(`SELECT client_id, client_secret_encrypted
		FROM youtube_config WHERE id = 1`).Scan(&clientID, &blob)
	if errors.Is(err, sql.ErrNoRows) || clientID == "" || len(blob) == 0 {
		return "", "", &ErrValidation{"Kredensial Google belum disimpan. Isi client ID/secret atau upload JSON di menu YouTube API dulu."}
	}
	if err != nil {
		return "", "", err
	}
	secret, err := s.cipher.DecryptAAD(blob,
		destinations.AADYouTubeClientSecret)
	if err != nil {
		return "", "", fmt.Errorf("client secret YouTube tersimpan tidak bisa dibaca; kunci enkripsi (GOWAN_SECRET/file kunci) mungkin berubah. Simpan ulang kredensial di menu YouTube API")
	}
	return clientID, secret, nil
}

// ---------- channel ----------

// ListChannels semua channel tertaut/terputus urut nama.
func (s *Service) ListChannels() ([]Channel, error) {
	rows, err := s.db.Query(`SELECT id, channel_id, title, avatar_url,
		status, status_detail, connected_at, COALESCE(last_checked_at, '')
		FROM youtube_channels ORDER BY title COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Channel
	for rows.Next() {
		var c Channel
		if err := rows.Scan(&c.ID, &c.ChannelID, &c.Title, &c.AvatarURL,
			&c.Status, &c.StatusDetail, &c.ConnectedAt,
			&c.LastCheckedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetChannel satu channel by id baris.
func (s *Service) GetChannel(id int64) (Channel, error) {
	var c Channel
	err := s.db.QueryRow(`SELECT id, channel_id, title, avatar_url,
		status, status_detail, connected_at, COALESCE(last_checked_at, '')
		FROM youtube_channels WHERE id = ?`, id).
		Scan(&c.ID, &c.ChannelID, &c.Title, &c.AvatarURL, &c.Status,
			&c.StatusDetail, &c.ConnectedAt, &c.LastCheckedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Channel{}, ErrNotFound
	}
	return c, err
}

// Disconnect memutus tautan channel: revoke refresh token ke Google
// best-effort, lalu hapus token tersimpan dan tandai terputus.
// Baris channel dipertahankan supaya konfigurasi sesi yang menunjuk
// channel ini tidak rusak; start sesi itu gagal jujur sampai channel
// ditautkan ulang.
func (s *Service) Disconnect(ctx context.Context, id int64) error {
	// Kunci bersama persiapan siaran (lihat guardMu) dipegang
	// selama cek run aktif + revoke jaringan + hapus token:
	// persiapan yang mulai di tengah revoke tidak bisa membuat
	// broadcast live yang tokennya lalu terhapus, dan disconnect
	// yang mulai di tengah persiapan ditolak jelas.
	s.writerMu.Lock()
	defer s.writerMu.Unlock()
	if !s.guardMu.TryLock() {
		return &ErrValidation{"Tautan channel ini tidak bisa diputus selagi siaran YouTube sedang disiapkan/ditutup. Tunggu proses itu selesai lalu stop sesi itu, baru putuskan tautannya."}
	}
	defer s.guardMu.Unlock()
	// Memutus tautan selagi sesi API channel ini berjalan membuat
	// broadcast-nya tidak bisa ditutup panel: tolak jelas.
	if name, active, err := s.activeAPIRun(id); err != nil {
		return err
	} else if active {
		return &ErrValidation{fmt.Sprintf(
			"Tautan channel ini tidak bisa diputus selagi sesi YouTube API “%s” sedang berjalan/disiapkan. Stop sesi itu dulu, baru putuskan tautannya.",
			name)}
	}
	var blob []byte
	err := s.db.QueryRow(`SELECT refresh_token_encrypted
		FROM youtube_channels WHERE id = ?`, id).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if len(blob) > 0 {
		if token, derr := s.cipher.DecryptAAD(blob,
			destinations.AADYouTubeRefreshToken); derr == nil {
			_ = s.revokeToken(ctx, token) // best-effort
		}
	}
	s.mu.Lock()
	delete(s.tokens, id)
	s.mu.Unlock()
	_, err = s.db.Exec(`UPDATE youtube_channels SET
		refresh_token_encrypted = NULL, status = ?, status_detail = ?,
		updated_at = ? WHERE id = ?`,
		StatusTerputus, "Tautan diputus dari panel.", nowStr(s.now()), id)
	return err
}

// markChannelStatus mencatat status + detail channel (tanpa secret).
// Status terputus tidak ditimpa hasil refresh yang balapan dengan
// disconnect (mis. Cek tautan yang selesai sesudah token dihapus):
// channel terputus hanya hidup lagi lewat tautkan ulang.
func (s *Service) markChannelStatus(id int64, status, detail string) {
	if _, err := s.db.Exec(`UPDATE youtube_channels SET status = ?,
		status_detail = ?, last_checked_at = ?, updated_at = ?
		WHERE id = ? AND status <> ?`, status, detail, nowStr(s.now()),
		nowStr(s.now()), id, StatusTerputus); err != nil {
		// Status jujur di UI penting, tapi kegagalan mencatatnya
		// tidak boleh menelan error asli pemanggil.
		_ = err
	}
}

// ---------- OAuth state ----------

// NewOAuthState membuat state anti-CSRF sekali pakai terikat user,
// kedaluwarsa 10 menit. Yang tersimpan hash-nya saja.
func (s *Service) NewOAuthState(userID int64) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	state := hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(state))
	now := s.now()
	// Bersihkan state kedaluwarsa sekalian.
	_, _ = s.db.Exec(`DELETE FROM youtube_oauth_states WHERE expires_at < ?`,
		nowStr(now))
	if _, err := s.db.Exec(`INSERT INTO youtube_oauth_states
		(state_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		hex.EncodeToString(sum[:]), userID,
		nowStr(now.Add(10*time.Minute))); err != nil {
		return "", err
	}
	return state, nil
}

// ConsumeOAuthState memvalidasi + menghabiskan state callback
// atomik satu pernyataan (DELETE ... RETURNING): dua callback
// bersamaan dengan state sama hanya satu yang menang. State
// salah/kedaluwarsa/user beda = ditolak, tidak ada channel yang
// ditautkan; state terhabiskan apa pun hasilnya.
func (s *Service) ConsumeOAuthState(state string, userID int64) error {
	sum := sha256.Sum256([]byte(state))
	var owner int64
	var expires string
	err := s.db.QueryRow(`DELETE FROM youtube_oauth_states
		WHERE state_hash = ? RETURNING user_id, expires_at`,
		hex.EncodeToString(sum[:])).Scan(&owner, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return &ErrValidation{"Tautan OAuth tidak dikenal atau sudah dipakai. Mulai lagi dari tombol Tautkan Channel di menu YouTube API."}
	}
	if err != nil {
		return err
	}
	exp, perr := time.Parse(time.RFC3339, expires)
	if perr != nil || s.now().After(exp) {
		return &ErrValidation{"Tautan OAuth sudah kedaluwarsa (lebih dari 10 menit). Mulai lagi dari tombol Tautkan Channel."}
	}
	if owner != userID {
		return &ErrValidation{"Tautan OAuth ini milik sesi user lain. Mulai lagi dari tombol Tautkan Channel."}
	}
	return nil
}

// AuthURLFor URL otorisasi Google untuk menautkan channel.
func (s *Service) AuthURLFor(redirectURI, state string) (string, error) {
	clientID, _, err := s.credentials()
	if err != nil {
		return "", err
	}
	q := "client_id=" + queryEscape(clientID) +
		"&redirect_uri=" + queryEscape(redirectURI) +
		"&response_type=code" +
		"&scope=" + queryEscape(Scope) +
		"&state=" + queryEscape(state) +
		"&access_type=offline" +
		"&prompt=" + queryEscape("consent select_account")
	return s.AuthURL + "?" + q, nil
}
