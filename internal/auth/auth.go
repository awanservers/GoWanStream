// Package auth menangani password (argon2id), user admin pertama
// (setup), dan sesi server-side GoWanStream.
//
// Keamanan:
//   - Password di-hash argon2id, format PHC self-describing
//     ($argon2id$v=19$m=...,t=...,p=...$salt$hash), salt acak 16 byte.
//     Parameter untuk server kecil: m=32 MiB, t=3, p=2.
//   - Token sesi acak 32 byte; database hanya menyimpan hash SHA-256-nya,
//     jadi bocornya database tidak memberi token yang bisa dipakai.
//   - Token CSRF per sesi disimpan di kolom sessions.csrf_token
//     (bukan rahasia dari pemilik sesi; fungsinya menolak form lintas
//     situs yang tidak bisa membaca token itu).
//   - Verifikasi password user yang tidak ada memakai DummyHash dengan
//     parameter yang sama supaya waktu respons mirip (tidak membocorkan
//     username terdaftar atau tidak lewat timing).
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

// Parameter argon2id untuk hash baru. Hash lama tetap terverifikasi
// karena parameternya terbaca dari string hash itu sendiri.
const (
	argonTime    = 3
	argonMemory  = 32768 // KiB = 32 MiB
	argonThreads = 2
	argonSaltLen = 16
	argonKeyLen  = 32
)

// SessionLifetime umur sesi login sebelum wajib login ulang.
const SessionLifetime = 7 * 24 * time.Hour

// DummyHash hash argon2id valid (parameter sama dengan HashPassword)
// dari password acak yang tidak diketahui siapa pun. Dipakai memverifikasi
// login username yang tidak terdaftar agar waktunya mirip login asli.
const DummyHash = "$argon2id$v=19$m=32768,t=3,p=2$tS5AxSBOUV2r4BDmjJLaRg$0XsKJV3nKsRNSCpC1i+e9A6jWoqF7RHiXOJLMtnBNC4"

var (
	// ErrSetupDone setup ditolak karena user admin sudah ada.
	ErrSetupDone = errors.New("setup sudah dilakukan, user admin sudah ada")
	// ErrNotFound user/sesi tidak ditemukan (atau sesi kedaluwarsa).
	ErrNotFound = errors.New("tidak ditemukan")
)

// HashPassword membuat hash argon2id baru untuk password.
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("buat salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// Verify memeriksa password terhadap hash PHC argon2id. Hash yang rusak
// atau parameternya di luar batas wajar mengembalikan (false, error);
// pemanggil memperlakukannya sama seperti password salah. Perbandingan
// hasil hash constant-time.
func Verify(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	// ["", "argon2id", "v=19", "m=...,t=...,p=...", salt, hash]
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false, fmt.Errorf("format hash tidak dikenal")
	}
	var memory uint32
	var iter uint32
	var threads uint8
	seen := map[string]bool{}
	for _, kv := range strings.Split(parts[3], ",") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || seen[k] {
			return false, fmt.Errorf("parameter hash rusak")
		}
		seen[k] = true
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return false, fmt.Errorf("parameter hash rusak")
		}
		switch k {
		case "m":
			memory = uint32(n)
		case "t":
			iter = uint32(n)
		case "p":
			if n > 255 {
				return false, fmt.Errorf("parameter hash di luar batas")
			}
			threads = uint8(n)
		default:
			return false, fmt.Errorf("parameter hash tidak dikenal %q", k)
		}
	}
	// Batas wajar: hash dari database yang rusak/dimanipulasi tidak boleh
	// membuat server mengalokasikan memori raksasa saat login.
	if memory < 8 || memory > 262144 || iter < 1 || iter > 10 || threads < 1 || threads > 16 {
		return false, fmt.Errorf("parameter hash di luar batas")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return false, fmt.Errorf("salt hash rusak")
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) < 16 || len(want) > 64 {
		return false, fmt.Errorf("isi hash rusak")
	}
	got := argon2.IDKey([]byte(password), salt, iter, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// User adalah baris tabel users.
type User struct {
	ID           int64
	Username     string
	PasswordHash string
}

// Session adalah sesi login yang valid beserta pemiliknya.
type Session struct {
	ID        int64
	UserID    int64
	Username  string
	CSRFToken string
	ExpiresAt time.Time
}

// Store akses tabel users dan sessions. Database harus sudah dimigrasi.
type Store struct {
	db *sql.DB
	// Now sumber waktu; nil = time.Now. Diisi tes untuk kedaluwarsa.
	Now func() time.Time
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// HasUser apakah user admin sudah dibuat (setup selesai).
func (s *Store) HasUser() (bool, error) {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return false, fmt.Errorf("cek user: %w", err)
	}
	return n > 0, nil
}

// CreateFirstUser membuat user admin pertama. Hanya berhasil bila tabel
// users masih kosong: pengecekan diulang di dalam transaksi tulis
// (BEGIN IMMEDIATE lewat DSN _txlock), jadi dua setup bersamaan hanya
// satu yang menang, yang lain mendapat ErrSetupDone.
func (s *Store) CreateFirstUser(username, passwordHash string) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("setup: %w", err)
	}
	defer tx.Rollback()

	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return 0, fmt.Errorf("setup: cek user: %w", err)
	}
	if n > 0 {
		return 0, ErrSetupDone
	}
	now := s.now().UTC().Format(time.RFC3339)
	res, err := tx.Exec(
		`INSERT INTO users (username, password_hash, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		username, passwordHash, now, now)
	if err != nil {
		return 0, fmt.Errorf("setup: buat user: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("setup: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("setup: commit: %w", err)
	}
	return id, nil
}

// UserByUsername mencari user tanpa membedakan huruf besar/kecil.
// Tidak ada → ErrNotFound.
func (s *Store) UserByUsername(username string) (User, error) {
	var u User
	err := s.db.QueryRow(
		`SELECT id, username, password_hash FROM users WHERE username = ? COLLATE NOCASE`,
		username).Scan(&u.ID, &u.Username, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("cari user: %w", err)
	}
	return u, nil
}

// ChangePasswordAndRotateSession mengganti hash password user,
// mencabut SEMUA sesi user (termasuk sesi yang sedang dipakai), dan
// membuat satu sesi baru — semuanya dalam satu transaksi, jadi tidak
// ada keadaan setengah jalan (password baru tapi token lama masih
// hidup, atau sebaliknya). Mengembalikan token mentah sesi baru untuk
// cookie beserta waktu kedaluwarsanya; token CSRF sesi baru ikut
// terotasi karena sesi barunya memang baru.
func (s *Store) ChangePasswordAndRotateSession(userID int64, passwordHash string) (token string, expires time.Time, err error) {
	token, err = randomToken()
	if err != nil {
		return "", time.Time{}, err
	}
	csrf, err := randomToken()
	if err != nil {
		return "", time.Time{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", time.Time{}, fmt.Errorf("ganti password: %w", err)
	}
	defer tx.Rollback()

	now := s.now().UTC()
	res, err := tx.Exec(
		`UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`,
		passwordHash, now.Format(time.RFC3339), userID)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("ganti password: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", time.Time{}, ErrNotFound
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return "", time.Time{}, fmt.Errorf("ganti password: cabut sesi lama: %w", err)
	}
	expires = now.Add(SessionLifetime)
	if _, err := tx.Exec(
		`INSERT INTO sessions (token_hash, user_id, csrf_token, expires_at, created_at)
		 VALUES (?, ?, ?, ?, ?)`,
		TokenHash(token), userID, csrf,
		expires.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		return "", time.Time{}, fmt.Errorf("ganti password: buat sesi baru: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", time.Time{}, fmt.Errorf("ganti password: commit: %w", err)
	}
	return token, expires, nil
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("buat token acak: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// TokenHash hash SHA-256 (hex) dari token sesi; inilah yang disimpan DB.
func TokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// CreateSession membuat sesi baru untuk user dan mengembalikan token
// mentah (untuk cookie), token CSRF sesi, dan waktu kedaluwarsanya.
// Sesi kedaluwarsa milik user yang sama dibersihkan sekalian.
func (s *Store) CreateSession(userID int64) (token, csrf string, expires time.Time, err error) {
	token, err = randomToken()
	if err != nil {
		return "", "", time.Time{}, err
	}
	csrf, err = randomToken()
	if err != nil {
		return "", "", time.Time{}, err
	}
	now := s.now().UTC()
	expires = now.Add(SessionLifetime)
	if _, err := s.db.Exec(
		`DELETE FROM sessions WHERE user_id = ? AND expires_at <= ?`,
		userID, now.Format(time.RFC3339)); err != nil {
		return "", "", time.Time{}, fmt.Errorf("bersihkan sesi lama: %w", err)
	}
	if _, err := s.db.Exec(
		`INSERT INTO sessions (token_hash, user_id, csrf_token, expires_at, created_at)
		 VALUES (?, ?, ?, ?, ?)`,
		TokenHash(token), userID, csrf,
		expires.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		return "", "", time.Time{}, fmt.Errorf("buat sesi: %w", err)
	}
	return token, csrf, expires, nil
}

// SessionByToken memvalidasi token cookie. Token tidak dikenal atau
// kedaluwarsa → ErrNotFound; baris kedaluwarsa dihapus.
func (s *Store) SessionByToken(token string) (Session, error) {
	if token == "" {
		return Session{}, ErrNotFound
	}
	var sess Session
	var expires string
	err := s.db.QueryRow(
		`SELECT s.id, s.user_id, u.username, s.csrf_token, s.expires_at
		 FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = ?`, TokenHash(token)).
		Scan(&sess.ID, &sess.UserID, &sess.Username, &sess.CSRFToken, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("cari sesi: %w", err)
	}
	exp, err := time.Parse(time.RFC3339, expires)
	if err != nil {
		return Session{}, fmt.Errorf("sesi %d: expires_at rusak %q", sess.ID, expires)
	}
	sess.ExpiresAt = exp
	if !s.now().UTC().Before(exp) {
		// Kedaluwarsa: tolak dan bersihkan.
		_, _ = s.db.Exec(`DELETE FROM sessions WHERE id = ?`, sess.ID)
		return Session{}, ErrNotFound
	}
	return sess, nil
}

// DeleteSession mencabut sesi dengan token ini (logout). Token tidak
// dikenal bukan error.
func (s *Store) DeleteSession(token string) error {
	if _, err := s.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, TokenHash(token)); err != nil {
		return fmt.Errorf("cabut sesi: %w", err)
	}
	return nil
}
