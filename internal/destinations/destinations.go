// Package destinations mengelola tujuan RTMP GoWanStream (desain
// §4/§6): nama, URL RTMP tervalidasi, dan stream key terenkripsi
// AES-256-GCM di database.
//
// Kunci enkripsi:
//   - Env GOWAN_SECRET terisi: kunci 32 byte diturunkan dengan
//     HKDF-SHA256 (salt + info konteks tetap "gowanstream stream-key
//     v1"). Secret env minimal 16 karakter; yang lebih pendek ditolak
//     jelas saat boot (validasi fase 1 yang ditunda ke Task 5).
//   - Env kosong: file kunci acak 32 byte (hex) di folder data
//     (KeyFileName, izin 0600) dibuat otomatis sekali, lalu dipakai
//     ulang tiap restart.
//
// Stream key tidak pernah tampil utuh sesudah disimpan: UI hanya
// melihat MaskKey (•••• + 4 karakter terakhir; key < 8 karakter semua
// tertutup). Dekripsi hanya lewat DecryptKey untuk engine stream
// kelak — tidak ada endpoint yang mengeluarkan key. Key tidak masuk
// pesan error/log.
package destinations

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/awanservers/GoWanStream/internal/config"
)

// KeyFileName nama file kunci otomatis di folder data (env kosong).
const KeyFileName = "secret.key"

// MinSecretLen panjang minimal GOWAN_SECRET bila diisi (sumber
// tunggal di config; diulang di sini sebagai alias paket).
const MinSecretLen = config.MinSecretLen

const (
	hkdfSalt = "gowanstream"
	hkdfInfo = "gowanstream stream-key v1"
	gcmAAD   = "gowanstream/destination-stream-key/v1"
)

// Platform preset tujuan (paritas panel acuan): YouTube dan
// Facebook URL RTMP-nya terisi otomatis dari preset, Custom RTMP
// URL bebas. Tujuan lama platform-nya diturunkan dari host URL
// (migrasi 0008) dan tetap terpakai apa adanya.
const (
	PlatformYouTube  = "youtube"
	PlatformFacebook = "facebook"
	PlatformCustom   = "custom"
)

// PresetURL URL RTMP bawaan platform preset; kosong untuk custom.
func PresetURL(platform string) string {
	switch platform {
	case PlatformYouTube:
		return "rtmp://a.rtmp.youtube.com/live2"
	case PlatformFacebook:
		return "rtmps://live-api-s.facebook.com:443/rtmp/"
	}
	return ""
}

// PlatformLabel label tampil platform.
func PlatformLabel(platform string) string {
	switch platform {
	case PlatformYouTube:
		return "YouTube"
	case PlatformFacebook:
		return "Facebook"
	default:
		return "Custom RTMP"
	}
}

// ValidPlatform true bila platform dikenal.
func ValidPlatform(platform string) bool {
	switch platform {
	case PlatformYouTube, PlatformFacebook, PlatformCustom:
		return true
	}
	return false
}

// PlatformForURL menurunkan platform dari URL RTMP (tujuan lama /
// form tanpa pilihan platform). Ketat: hanya URL persis preset
// yang jadi preset. Host yang sekadar mengandung teks platform
// (notyoutube.com, youtube.com.evil), teks platform di path, dan
// URL platform non-preset (mis. server cadangan
// b.rtmp.youtube.com) semuanya Custom RTMP, supaya URL lama tidak
// pernah ditimpa URL preset diam-diam saat tujuan di-rename.
// Skema/host tidak peka huruf; path harus persis preset.
func PlatformForURL(rtmpURL string) string {
	u, err := url.Parse(strings.TrimSpace(rtmpURL))
	if err != nil || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" {
		return PlatformCustom
	}
	normal := strings.ToLower(u.Scheme) + "://" +
		strings.ToLower(u.Host) + u.Path
	switch normal {
	case PresetURL(PlatformYouTube):
		return PlatformYouTube
	case PresetURL(PlatformFacebook):
		return PlatformFacebook
	default:
		return PlatformCustom
	}
}

// ResolvePlatformURL memvalidasi pasangan platform + URL: preset
// memaksa URL presetnya (URL kiriman form diabaikan supaya tidak
// bisa menyamar), custom memvalidasi URL bebasnya.
func ResolvePlatformURL(platform, rtmpURL string) (string, error) {
	if !ValidPlatform(platform) {
		return "", &ErrValidation{"Platform harus YouTube, Facebook, atau Custom RTMP."}
	}
	if preset := PresetURL(platform); preset != "" {
		return preset, nil
	}
	return ValidateRTMP(rtmpURL)
}

// Destination satu tujuan RTMP. Tidak ada field key plaintext:
// hanya KeyMasked untuk tampilan.
type Destination struct {
	ID          int64
	Name        string
	Platform    string // youtube | facebook | custom
	RTMPURL     string
	KeyMasked   string
	KeyReadable bool // false = ciphertext tidak terbaca kunci saat ini
	// YouTubeChannelID > 0 = tujuan placeholder channel YouTube API
	// (migrasi 0010): URL/key efektif datang dari API tiap run, key
	// placeholder tidak pernah dipakai live, barisnya tidak tampil di
	// List tujuan manual.
	YouTubeChannelID int64
}

var ErrNotFound = errors.New("tidak ditemukan")

// ErrValidation pesan validasi siap tampil ke user.
type ErrValidation struct{ Message string }

func (e *ErrValidation) Error() string { return e.Message }

// ErrInUse tujuan masih dipakai stream; pesan menyebut pemakainya.
type ErrInUse struct{ Message string }

func (e *ErrInUse) Error() string { return e.Message }

// ---------- validasi URL RTMP ----------

// ValidateRTMP memvalidasi URL tujuan secara wajar (desain §6):
// skema rtmp/rtmps saja, host wajib, tanpa userinfo, tanpa query,
// tanpa fragment — stream key di field sendiri, bukan di URL.
// Port bila ada harus 1-65535. Mengembalikan URL ternormalisasi
// (skema + host huruf kecil). Bukan mengejar varian encoding eksotis.
func ValidateRTMP(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", &ErrValidation{"URL RTMP tidak boleh kosong (contoh: rtmp://a.rtmp.youtube.com/live2)."}
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return "", &ErrValidation{"URL RTMP tidak boleh mengandung spasi."}
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", &ErrValidation{"URL RTMP tidak valid. Periksa lagi alamatnya (contoh: rtmp://a.rtmp.youtube.com/live2)."}
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "rtmp" && scheme != "rtmps" {
		return "", &ErrValidation{"URL harus diawali rtmp:// atau rtmps:// (bukan http/https)."}
	}
	if u.Opaque != "" || u.Host == "" {
		return "", &ErrValidation{"URL RTMP harus memuat alamat server, contoh: rtmp://a.rtmp.youtube.com/live2."}
	}
	if u.User != nil {
		return "", &ErrValidation{"URL RTMP tidak boleh memuat username/password. Stream key diisi di field Stream key sendiri."}
	}
	if u.ForceQuery || u.RawQuery != "" {
		return "", &ErrValidation{"URL RTMP tidak boleh memuat query (?…). Stream key diisi di field Stream key sendiri, bukan di URL."}
	}
	if u.Fragment != "" || strings.Contains(s, "#") {
		return "", &ErrValidation{"URL RTMP tidak boleh memuat fragment (#…)."}
	}
	host := u.Hostname()
	if host == "" {
		return "", &ErrValidation{"URL RTMP harus memuat alamat server, contoh: rtmp://a.rtmp.youtube.com/live2."}
	}
	if ip := net.ParseIP(host); ip == nil && !validHostname(host) {
		return "", &ErrValidation{"Alamat server di URL RTMP tidak valid."}
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", &ErrValidation{"Port di URL RTMP harus angka 1–65535."}
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return "", &ErrValidation{"Port di URL RTMP kosong. Hapus titik duanya atau isi port yang benar."}
	}
	// Normalisasi: skema + host huruf kecil (path peka huruf, utuh).
	u.Scheme = scheme
	u.Host = strings.ToLower(u.Host)
	return u.String(), nil
}

func validHostname(host string) bool {
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 ||
			strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
				r >= '0' && r <= '9' || r == '-' || r == '_') {
				return false
			}
		}
	}
	return true
}

// ---------- kunci + enkripsi ----------

// Cipher enkripsi stream key AES-256-GCM. Blob tersimpan =
// nonce acak 12 byte || ciphertext+tag; nonce baru tiap simpan.
type Cipher struct {
	gcm cipher.AEAD
}

// NewCipher menyiapkan kunci dari secret env, atau file kunci di
// dataDir bila secret kosong. Secret terisi tapi < MinSecretLen
// karakter ditolak (pesan tidak memuat nilainya).
func NewCipher(secret, dataDir string) (*Cipher, error) {
	var key []byte
	if secret != "" {
		if utf8.RuneCountInString(strings.TrimSpace(secret)) < MinSecretLen {
			return nil, fmt.Errorf(
				"GOWAN_SECRET terlalu pendek: minimal %d karakter, atau kosongkan supaya file kunci dibuat otomatis di folder data",
				MinSecretLen)
		}
		derived, err := hkdf.Key(sha256.New, []byte(secret),
			[]byte(hkdfSalt), hkdfInfo, 32)
		if err != nil {
			return nil, fmt.Errorf("turunkan kunci dari GOWAN_SECRET: %w", err)
		}
		key = derived
	} else {
		fileKey, err := loadOrCreateKeyFile(dataDir)
		if err != nil {
			return nil, err
		}
		key = fileKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Cipher{gcm: gcm}, nil
}

// loadOrCreateKeyFile membaca file kunci hex 32 byte di dataDir,
// membuatnya (0600, acak) bila belum ada. File yang sudah ada tapi
// isinya rusak ditolak jelas — menimpa diam-diam akan membuat semua
// stream key tersimpan tidak terbaca.
func loadOrCreateKeyFile(dataDir string) ([]byte, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, fmt.Errorf("folder data kosong, file kunci tidak bisa dibuat")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("buat folder data untuk file kunci: %w", err)
	}
	path := filepath.Join(dataDir, KeyFileName)
	if raw, err := os.ReadFile(path); err == nil {
		return parseKeyFile(path, raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("baca file kunci %s: %w", KeyFileName, err)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	// O_EXCL: dua proses bersamaan tidak saling menimpa; yang kalah
	// membaca file pemenang.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil, fmt.Errorf("baca file kunci %s: %w", KeyFileName, rerr)
		}
		return parseKeyFile(path, raw)
	}
	if err != nil {
		return nil, fmt.Errorf("buat file kunci %s: %w", KeyFileName, err)
	}
	if _, err := f.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
		f.Close()
		return nil, fmt.Errorf("tulis file kunci %s: %w", KeyFileName, err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("tulis file kunci %s: %w", KeyFileName, err)
	}
	_ = os.Chmod(path, 0o600)
	return key, nil
}

func parseKeyFile(path string, raw []byte) ([]byte, error) {
	key, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf(
			"file kunci %s rusak (isinya bukan kunci 32 byte). Pulihkan dari backup, atau hapus file itu lalu isi ulang stream key semua tujuan",
			KeyFileName)
	}
	// Ketatkan izin file lama yang mungkin longgar (best-effort;
	// Windows no-op).
	_ = os.Chmod(path, 0o600)
	return key, nil
}

// AAD secret non-stream-key (fase YouTube API): kunci enkripsinya
// sama (GOWAN_SECRET/file kunci), tapi konteks AAD berbeda per jenis
// secret supaya ciphertext client secret tidak bisa ditukar dengan
// refresh token atau stream key.
const (
	AADYouTubeClientSecret = "gowanstream/youtube-client-secret/v1"
	AADYouTubeRefreshToken = "gowanstream/youtube-refresh-token/v1"
)

// Encrypt mengenkripsi stream key; nonce acak baru tiap panggilan.
func (c *Cipher) Encrypt(plaintext string) ([]byte, error) {
	return c.EncryptAAD(plaintext, gcmAAD)
}

// EncryptAAD mengenkripsi secret dengan konteks AAD eksplisit.
func (c *Cipher) EncryptAAD(plaintext, aad string) ([]byte, error) {
	nonce := make([]byte, c.gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return c.gcm.Seal(nonce, nonce, []byte(plaintext), []byte(aad)), nil
}

// Decrypt membuka blob Encrypt. Error tidak memuat key/ciphertext.
func (c *Cipher) Decrypt(blob []byte) (string, error) {
	plain, err := c.DecryptAAD(blob, gcmAAD)
	if err != nil {
		return "", fmt.Errorf("stream key tersimpan tidak bisa dibaca; kunci enkripsi (GOWAN_SECRET/file kunci) mungkin berubah")
	}
	return plain, nil
}

// DecryptAAD membuka blob EncryptAAD dengan AAD yang sama. Error
// generik tanpa nilai secret/ciphertext.
func (c *Cipher) DecryptAAD(blob []byte, aad string) (string, error) {
	if len(blob) <= c.gcm.NonceSize() {
		return "", fmt.Errorf("secret tersimpan rusak atau kunci enkripsi berubah")
	}
	nonce, ct := blob[:c.gcm.NonceSize()], blob[c.gcm.NonceSize():]
	plain, err := c.gcm.Open(nil, nonce, ct, []byte(aad))
	if err != nil {
		return "", fmt.Errorf("secret tersimpan tidak bisa dibaca; kunci enkripsi (GOWAN_SECRET/file kunci) mungkin berubah")
	}
	return string(plain), nil
}

// MaskKey tampilan aman stream key: •••• + 4 karakter terakhir.
// Key < 8 karakter semua tertutup (ekornya pun tidak tampil).
func MaskKey(key string) string {
	r := []rune(key)
	if len(r) < 8 {
		return "••••••••"
	}
	return "••••" + string(r[len(r)-4:])
}

func cleanStreamKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", &ErrValidation{"Stream key tidak boleh kosong. Salin dari halaman live platform tujuan."}
	}
	if len(key) > 512 {
		return "", &ErrValidation{"Stream key terlalu panjang (maksimal 512 karakter)."}
	}
	for _, r := range key {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", &ErrValidation{"Stream key tidak boleh mengandung spasi. Periksa lagi salinannya."}
		}
	}
	return key, nil
}

func cleanName(name string) (string, error) {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	name = strings.TrimSpace(name)
	if name == "" {
		return "", &ErrValidation{"Nama tujuan tidak boleh kosong (contoh: YouTube Utama)."}
	}
	if utf8.RuneCountInString(name) > 80 {
		return "", &ErrValidation{"Nama tujuan maksimal 80 karakter."}
	}
	return name, nil
}

// ---------- CRUD ----------

// Store pengelola tujuan di atas database + cipher stream key.
type Store struct {
	db     *sql.DB
	cipher *Cipher
}

func NewStore(database *sql.DB, cipher *Cipher) *Store {
	return &Store{db: database, cipher: cipher}
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// Create membuat tujuan baru; stream key wajib dan langsung
// terenkripsi, plaintext tidak disimpan di mana pun. Platform
// diturunkan dari host URL (form lama tanpa pilihan platform).
func (s *Store) Create(name, rtmpURL, streamKey string) (Destination, error) {
	rtmpURL, err := ValidateRTMP(rtmpURL)
	if err != nil {
		return Destination{}, err
	}
	return s.CreateWithPlatform(name, PlatformForURL(rtmpURL), rtmpURL, streamKey)
}

// CreateWithPlatform membuat tujuan baru dengan platform eksplisit:
// preset memaksa URL preset, custom memakai URL bebas tervalidasi.
func (s *Store) CreateWithPlatform(name, platform, rtmpURL, streamKey string) (Destination, error) {
	name, err := cleanName(name)
	if err != nil {
		return Destination{}, err
	}
	rtmpURL, err = ResolvePlatformURL(platform, rtmpURL)
	if err != nil {
		return Destination{}, err
	}
	streamKey, err = cleanStreamKey(streamKey)
	if err != nil {
		return Destination{}, err
	}
	blob, err := s.cipher.Encrypt(streamKey)
	if err != nil {
		return Destination{}, err
	}
	res, err := s.db.Exec(`INSERT INTO destinations
		(name, platform, rtmp_url, stream_key_encrypted) VALUES (?, ?, ?, ?)`,
		name, platform, rtmpURL, blob)
	if err != nil {
		return Destination{}, err
	}
	id, _ := res.LastInsertId()
	return s.Get(id)
}

// FindOrCreate mengembalikan tujuan yang sudah ada dengan platform,
// URL efektif, dan stream key yang sama persis (modal live/jadwal
// mengisi key yang sama berulang kali tidak menumpuk baris tujuan
// dobel), atau membuat baru bernama nameHint. Perbandingan key
// lewat dekripsi internal; key tidak pernah keluar dari sini.
func (s *Store) FindOrCreate(nameHint, platform, rtmpURL, streamKey string) (Destination, error) {
	rtmpURL, err := ResolvePlatformURL(platform, rtmpURL)
	if err != nil {
		return Destination{}, err
	}
	streamKey, err = cleanStreamKey(streamKey)
	if err != nil {
		return Destination{}, err
	}
	rows, err := s.db.Query(`SELECT id, stream_key_encrypted FROM destinations
		WHERE platform = ? AND rtmp_url = ? AND youtube_channel_id IS NULL ORDER BY id`, platform, rtmpURL)
	if err != nil {
		return Destination{}, err
	}
	var matchID int64
	for rows.Next() {
		var id int64
		var blob []byte
		if err := rows.Scan(&id, &blob); err != nil {
			rows.Close()
			return Destination{}, err
		}
		if key, derr := s.cipher.Decrypt(blob); derr == nil && key == streamKey {
			matchID = id
			break
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Destination{}, err
	}
	if matchID > 0 {
		return s.Get(matchID)
	}
	return s.CreateWithPlatform(nameHint, platform, rtmpURL, streamKey)
}

// Update mengganti nama/URL. newStreamKey kosong = key lama tetap;
// terisi = ganti key eksplisit (nonce baru). Platform diturunkan
// ulang dari host URL baru (form lama tanpa pilihan platform).
func (s *Store) Update(id int64, name, rtmpURL, newStreamKey string) error {
	rtmpURL, err := ValidateRTMP(rtmpURL)
	if err != nil {
		return err
	}
	return s.UpdateWithPlatform(id, name, PlatformForURL(rtmpURL), rtmpURL, newStreamKey)
}

// UpdateWithPlatform seperti Update, dengan platform eksplisit:
// preset memaksa URL preset, custom memakai URL bebas tervalidasi.
func (s *Store) UpdateWithPlatform(id int64, name, platform, rtmpURL, newStreamKey string) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	rtmpURL, err = ResolvePlatformURL(platform, rtmpURL)
	if err != nil {
		return err
	}
	if strings.TrimSpace(newStreamKey) == "" {
		res, err := s.db.Exec(`UPDATE destinations
			SET name = ?, platform = ?, rtmp_url = ?, updated_at = ?
			WHERE id = ?`,
			name, platform, rtmpURL, now(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	}
	streamKey, err := cleanStreamKey(newStreamKey)
	if err != nil {
		return err
	}
	blob, err := s.cipher.Encrypt(streamKey)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE destinations
		SET name = ?, platform = ?, rtmp_url = ?,
			stream_key_encrypted = ?, updated_at = ?
		WHERE id = ?`, name, platform, rtmpURL, blob, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete menghapus tujuan. Ditolak menyebut nama stream bila dipakai.
func (s *Store) Delete(id int64) error {
	if _, err := s.Get(id); err != nil {
		return err
	}
	if msg, err := s.inUse(id); err != nil {
		return err
	} else if msg != "" {
		return &ErrInUse{msg}
	}
	_, err := s.db.Exec(`DELETE FROM destinations WHERE id = ?`, id)
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		if msg, qerr := s.inUse(id); qerr == nil && msg != "" {
			return &ErrInUse{msg}
		}
		return &ErrInUse{"Tujuan masih dipakai stream dan tidak bisa dihapus."}
	}
	return err
}

func (s *Store) inUse(id int64) (string, error) {
	rows, err := s.db.Query(
		`SELECT name FROM streams WHERE destination_id = ? ORDER BY name`, id)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return "", err
		}
		names = append(names, "“"+name+"”")
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(names) == 0 {
		return "", nil
	}
	return "Tujuan masih dipakai stream " + strings.Join(names, ", ") +
		". Lepaskan dulu dari stream itu sebelum menghapus.", nil
}

// Get satu tujuan (key hanya bentuk masked).
func (s *Store) Get(id int64) (Destination, error) {
	var d Destination
	var blob []byte
	var ytChannel sql.NullInt64
	err := s.db.QueryRow(`SELECT id, name, platform, rtmp_url, stream_key_encrypted,
		youtube_channel_id FROM destinations WHERE id = ?`, id).
		Scan(&d.ID, &d.Name, &d.Platform, &d.RTMPURL, &blob, &ytChannel)
	d.YouTubeChannelID = ytChannel.Int64
	if errors.Is(err, sql.ErrNoRows) {
		return Destination{}, ErrNotFound
	}
	if err != nil {
		return Destination{}, err
	}
	d.fillMask(s.cipher, blob)
	return d, nil
}

// List tujuan manual urut nama (key hanya bentuk masked). Tujuan
// placeholder YouTube API tidak ikut: bukan tujuan yang bisa dipilih
// atau diedit user, URL/key efektifnya dari API tiap run.
func (s *Store) List() ([]Destination, error) {
	rows, err := s.db.Query(`SELECT id, name, platform, rtmp_url, stream_key_encrypted
		FROM destinations WHERE youtube_channel_id IS NULL
		ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Destination
	for rows.Next() {
		var d Destination
		var blob []byte
		if err := rows.Scan(&d.ID, &d.Name, &d.Platform, &d.RTMPURL, &blob); err != nil {
			return nil, err
		}
		d.fillMask(s.cipher, blob)
		out = append(out, d)
	}
	return out, rows.Err()
}

// fillMask mengisi KeyMasked dari ciphertext. Ciphertext yang tidak
// terbaca (kunci berubah) tampil tertutup penuh + KeyReadable=false,
// bukan error: halaman tetap jalan dan user bisa ganti key.
func (d *Destination) fillMask(c *Cipher, blob []byte) {
	if len(blob) == 0 {
		d.KeyMasked = "••••••••"
		d.KeyReadable = false
		return
	}
	key, err := c.Decrypt(blob)
	if err != nil {
		d.KeyMasked = "••••••••"
		d.KeyReadable = false
		return
	}
	d.KeyMasked = MaskKey(key)
	d.KeyReadable = true
}

// DecryptKey membuka stream key plaintext HANYA untuk engine stream
// internal kelak. Jangan pernah dipasang ke endpoint/UI/log.
func (s *Store) DecryptKey(id int64) (string, error) {
	var blob []byte
	err := s.db.QueryRow(`SELECT stream_key_encrypted FROM destinations
		WHERE id = ?`, id).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if len(blob) == 0 {
		return "", fmt.Errorf("tujuan %d belum punya stream key", id)
	}
	return s.cipher.Decrypt(blob)
}

// EnsureYouTubeDestination mengembalikan tujuan placeholder channel
// YouTube API (dibuat sekali per channel, nama diperbarui mengikuti
// nama channel). Key placeholder acak terenkripsi tidak pernah
// dipakai live: engine mengganti URL+key dari API sebelum ffmpeg.
// Placeholder membuat FK destination_id, cek tumpang tindih jadwal,
// dan klaim satu tujuan engine bekerja apa adanya untuk sesi API.
func (s *Store) EnsureYouTubeDestination(channelDBID int64, channelTitle string) (Destination, error) {
	name := "YouTube API · " + strings.TrimSpace(channelTitle)
	if utf8.RuneCountInString(name) > 80 {
		name = string([]rune(name)[:80])
	}
	var id int64
	err := s.db.QueryRow(`SELECT id FROM destinations WHERE youtube_channel_id = ?`,
		channelDBID).Scan(&id)
	if err == nil {
		if _, err := s.db.Exec(`UPDATE destinations SET name = ?, updated_at = ?
			WHERE id = ? AND name <> ?`, name, now(), id, name); err != nil {
			return Destination{}, err
		}
		return s.Get(id)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Destination{}, err
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return Destination{}, err
	}
	blob, err := s.cipher.Encrypt(hex.EncodeToString(raw))
	if err != nil {
		return Destination{}, err
	}
	res, err := s.db.Exec(`INSERT INTO destinations
		(name, platform, rtmp_url, stream_key_encrypted, youtube_channel_id)
		VALUES (?, 'youtube', ?, ?, ?)`,
		name, PresetURL(PlatformYouTube), blob, channelDBID)
	if err != nil {
		// Balapan dua pembuatan bersamaan: indeks unik menang satu,
		// yang kalah membaca baris pemenang.
		if qerr := s.db.QueryRow(`SELECT id FROM destinations
			WHERE youtube_channel_id = ?`, channelDBID).Scan(&id); qerr == nil {
			return s.Get(id)
		}
		return Destination{}, err
	}
	id, _ = res.LastInsertId()
	return s.Get(id)
}
