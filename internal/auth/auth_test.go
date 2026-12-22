package auth

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/awanservers/GoWanStream/internal/db"
)

func TestHashVerify(t *testing.T) {
	hash, err := HashPassword("password-rahasia")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=32768,t=3,p=2$") {
		t.Errorf("format hash tidak self-describing: %q", hash)
	}
	if strings.Contains(hash, "password-rahasia") {
		t.Error("hash mengandung password mentah")
	}
	ok, err := Verify("password-rahasia", hash)
	if err != nil || !ok {
		t.Errorf("Verify benar = %v, %v; mau true", ok, err)
	}
	ok, err = Verify("password-salah", hash)
	if err != nil || ok {
		t.Errorf("Verify salah = %v, %v; mau false tanpa error", ok, err)
	}
	// Salt acak: hash password sama tidak boleh identik.
	hash2, _ := HashPassword("password-rahasia")
	if hash == hash2 {
		t.Error("dua hash password sama identik, salt tidak acak")
	}
}

func TestVerifyHashRusak(t *testing.T) {
	rusak := []string{
		"",
		"bukan-hash",
		"$argon2id$v=19$m=32768,t=3,p=2$xxx$yyy",
		"$argon2id$v=19$m=999999999,t=3,p=2$c2FsdHNhbHRzYWx0$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"$bcrypt$v=19$m=32768,t=3,p=2$c2FsdHNhbHRzYWx0$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
	}
	for _, h := range rusak {
		ok, err := Verify("apa pun", h)
		if ok || err == nil {
			t.Errorf("Verify(%q) = %v, %v; mau false + error", h, ok, err)
		}
	}
	// DummyHash harus hash valid supaya timing login user tak ada mirip.
	ok, err := Verify("apa pun", DummyHash)
	if err != nil || ok {
		t.Errorf("Verify DummyHash = %v, %v; mau false tanpa error", ok, err)
	}
}

func newStore(t *testing.T) *Store {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "data", "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(database); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}
	return NewStore(database)
}

func TestCreateFirstUserHanyaSekali(t *testing.T) {
	s := newStore(t)
	if has, err := s.HasUser(); err != nil || has {
		t.Fatalf("HasUser awal = %v, %v; mau false", has, err)
	}
	hash, _ := HashPassword("password-pertama")
	id, err := s.CreateFirstUser("admin", hash)
	if err != nil || id == 0 {
		t.Fatalf("CreateFirstUser pertama = %d, %v", id, err)
	}
	if _, err := s.CreateFirstUser("penyusup", hash); err != ErrSetupDone {
		t.Errorf("CreateFirstUser kedua err = %v; mau ErrSetupDone", err)
	}
	// Lookup tidak membedakan huruf besar/kecil.
	u, err := s.UserByUsername("ADMIN")
	if err != nil || u.Username != "admin" {
		t.Errorf("UserByUsername(ADMIN) = %+v, %v", u, err)
	}
	if _, err := s.UserByUsername("tidak-ada"); err != ErrNotFound {
		t.Errorf("UserByUsername tak ada err = %v; mau ErrNotFound", err)
	}
}

func TestSesiTokenHashDanKedaluwarsa(t *testing.T) {
	s := newStore(t)
	hash, _ := HashPassword("password-pertama")
	userID, err := s.CreateFirstUser("admin", hash)
	if err != nil {
		t.Fatal(err)
	}
	token, csrf, expires, err := s.CreateSession(userID)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if csrf == "" || !expires.After(time.Now()) {
		t.Errorf("csrf/kedaluwarsa tidak wajar: %q %v", csrf, expires)
	}
	// DB hanya menyimpan hash token, bukan token mentah.
	var stored string
	if err := s.db.QueryRow(`SELECT token_hash FROM sessions`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == token || stored != TokenHash(token) {
		t.Errorf("token_hash tersimpan %q, mau SHA-256 token", stored)
	}
	sess, err := s.SessionByToken(token)
	if err != nil || sess.Username != "admin" || sess.CSRFToken != csrf {
		t.Fatalf("SessionByToken = %+v, %v", sess, err)
	}
	if _, err := s.SessionByToken("token-ngawur"); err != ErrNotFound {
		t.Errorf("token ngawur err = %v; mau ErrNotFound", err)
	}
	// Majukan waktu melewati kedaluwarsa: ditolak dan baris dibersihkan.
	s.Now = func() time.Time { return expires.Add(time.Minute) }
	if _, err := s.SessionByToken(token); err != ErrNotFound {
		t.Errorf("sesi kedaluwarsa err = %v; mau ErrNotFound", err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil || n != 0 {
		t.Errorf("sesi kedaluwarsa tidak dibersihkan: count=%d err=%v", n, err)
	}
}
