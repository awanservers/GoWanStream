package destinations

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/awanservers/GoWanStream/internal/db"
)

func TestValidateRTMP(t *testing.T) {
	terima := []string{
		"rtmp://a.rtmp.youtube.com/live2",
		"rtmps://live-api-s.facebook.com:443/rtmp/",
		"rtmp://live.twitch.tv/app",
		"rtmp://192.168.1.10:1935/live",
		"rtmp://[::1]:1935/live",
		"  rtmp://a.rtmp.youtube.com/live2  ",
		"RTMP://A.RTMP.YouTube.com/live2",
	}
	for _, u := range terima {
		got, err := ValidateRTMP(u)
		if err != nil {
			t.Errorf("ValidateRTMP(%q) ditolak: %v", u, err)
		}
		if strings.Contains(got, " ") || !strings.HasPrefix(got, "rtmp") {
			t.Errorf("ValidateRTMP(%q) = %q tidak ternormalisasi", u, got)
		}
	}
	tolak := []string{
		"",
		"http://a.rtmp.youtube.com/live2",
		"https://a.rtmp.youtube.com/live2",
		"rtmp://user:pass@a.rtmp.youtube.com/live2",
		"rtmp://user@a.rtmp.youtube.com/live2",
		"rtmp://a.rtmp.youtube.com/live2?key=rahasia",
		"rtmp://a.rtmp.youtube.com/live2?",
		"rtmp://a.rtmp.youtube.com/live2#fragmen",
		"rtmp:///live2",
		"rtmp://",
		"a.rtmp.youtube.com/live2",
		"rtmp://a.rtmp.youtube.com:99999/live2",
		"rtmp://a.rtmp.youtube.com:0/live2",
		"rtmp://a.rtmp.youtube.com:abc/live2",
		"rtmp://host dengan spasi/live2",
		"rtmp://a.rtmp.youtube.com/live 2",
	}
	for _, u := range tolak {
		if got, err := ValidateRTMP(u); err == nil {
			t.Errorf("ValidateRTMP(%q) = %q, mau ditolak", u, got)
		}
	}
}

func newTestStore(t *testing.T, secret string) (*Store, *sql.DB, string) {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	database, err := db.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	cipher, err := NewCipher(secret, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(database, cipher), database, dataDir
}

const secretTes = "secret-tes-yang-cukup-panjang-123"

func TestEnkripsiRoundtripNonceDanCiphertext(t *testing.T) {
	store, database, _ := newTestStore(t, secretTes)
	key := "abcd-efgh-ijkl-mnop-1234"
	d1, err := store.Create("YouTube", "rtmp://a.rtmp.youtube.com/live2", key)
	if err != nil {
		t.Fatal(err)
	}
	// Simpan key yang sama lagi (update ganti key eksplisit):
	// nonce acak tiap simpan -> ciphertext harus beda.
	if err := store.Update(d1.ID, "YouTube", "rtmp://a.rtmp.youtube.com/live2", key); err != nil {
		t.Fatal(err)
	}
	var blob []byte
	if err := database.QueryRow(
		`SELECT stream_key_encrypted FROM destinations WHERE id = ?`, d1.ID).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte(key)) {
		t.Fatal("ciphertext DB mengandung stream key plaintext")
	}
	// Blob pertama vs kedua: buat tujuan kedua dengan key sama.
	d2, err := store.Create("Cadangan", "rtmp://a.rtmp.youtube.com/live2", key)
	if err != nil {
		t.Fatal(err)
	}
	var blob2 []byte
	database.QueryRow(`SELECT stream_key_encrypted FROM destinations WHERE id = ?`, d2.ID).Scan(&blob2)
	if bytes.Equal(blob, blob2) {
		t.Fatal("ciphertext sama untuk key sama: nonce tidak acak")
	}
	// Roundtrip internal (untuk engine kelak).
	got, err := store.DecryptKey(d1.ID)
	if err != nil || got != key {
		t.Fatalf("DecryptKey = %q err=%v", got, err)
	}
	// Tampil hanya ••••+4 terakhir.
	list, err := store.List()
	if err != nil || len(list) != 2 {
		t.Fatalf("List = %+v err=%v", list, err)
	}
	if list[0].KeyMasked != "••••1234" {
		t.Errorf("KeyMasked = %q, mau ••••1234", list[0].KeyMasked)
	}
}

func TestMaskKeyPendekSemuaTertutup(t *testing.T) {
	if got := MaskKey("abc123"); strings.Contains(got, "c123") || strings.Contains(got, "abc") {
		t.Errorf("key pendek <8 tampil sebagian: %q", got)
	}
	if got := MaskKey("12345678"); got != "••••5678" {
		t.Errorf("MaskKey 8 char = %q", got)
	}
}

func TestUpdateKeyKosongTidakBerubah(t *testing.T) {
	store, _, _ := newTestStore(t, secretTes)
	d, err := store.Create("FB", "rtmps://live-api-s.facebook.com:443/rtmp/", "key-lama-123456")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(d.ID, "FB Baru", "rtmps://live-api-s.facebook.com:443/rtmp/", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.DecryptKey(d.ID); got != "key-lama-123456" {
		t.Errorf("key berubah padahal form kosong: %q", got)
	}
	if err := store.Update(d.ID, "FB Baru", "rtmps://live-api-s.facebook.com:443/rtmp/", "key-baru-654321"); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.DecryptKey(d.ID); got != "key-baru-654321" {
		t.Errorf("ganti key eksplisit gagal: %q", got)
	}
	// Create tanpa key / URL invalid ditolak.
	if _, err := store.Create("X", "rtmp://h/live", ""); err == nil {
		t.Error("create tanpa stream key harus ditolak")
	}
	if _, err := store.Create("X", "http://h/live", "key-12345678"); err == nil {
		t.Error("create URL http harus ditolak")
	}
}

func TestGuardHapusTujuanDipakaiStream(t *testing.T) {
	store, database, _ := newTestStore(t, secretTes)
	d, _ := store.Create("YouTube", "rtmp://a.rtmp.youtube.com/live2", "key-12345678")
	// Baris stream langsung di DB (fitur stream Task 6-7).
	if _, err := database.Exec(`INSERT INTO playlists (name) VALUES ('P')`); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO streams
		(name, playlist_id, destination_id) VALUES ('Live Ambient', 1, ?)`, d.ID); err != nil {
		t.Fatal(err)
	}
	err := store.Delete(d.ID)
	if err == nil || !strings.Contains(err.Error(), "Live Ambient") {
		t.Fatalf("hapus tujuan dipakai stream err = %v, mau menyebut nama stream", err)
	}
	database.Exec(`DELETE FROM streams`)
	if err := store.Delete(d.ID); err != nil {
		t.Fatal(err)
	}
}

func TestFileKunciOtomatis0600DanKonsisten(t *testing.T) {
	store, database, dataDir := newTestStore(t, "") // env kosong -> file kunci
	d, err := store.Create("YouTube", "rtmp://a.rtmp.youtube.com/live2", "key-file-123456")
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dataDir, KeyFileName))
	if err != nil {
		t.Fatalf("file kunci tidak dibuat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("izin file kunci = %o, mau 600", perm)
	}
	// Instance baru di data dir sama membaca file yang sama:
	// key lama tetap bisa didekripsi sesudah restart.
	cipher2, err := NewCipher("", dataDir)
	if err != nil {
		t.Fatal(err)
	}
	store2 := NewStore(database, cipher2)
	if got, err := store2.DecryptKey(d.ID); err != nil || got != "key-file-123456" {
		t.Errorf("dekripsi sesudah restart = %q err=%v", got, err)
	}
	// Secret env lain: dekripsi gagal, daftar tampil tidak terbaca
	// (bukan error halaman, bukan key utuh).
	cipher3, _ := NewCipher("secret-lain-yang-cukup-panjang-999", dataDir)
	store3 := NewStore(database, cipher3)
	if _, err := store3.DecryptKey(d.ID); err == nil {
		t.Error("dekripsi dengan kunci salah harus gagal")
	}
	list, err := store3.List()
	if err != nil || len(list) != 1 || list[0].KeyReadable {
		t.Errorf("List kunci salah = %+v err=%v, mau KeyReadable=false", list, err)
	}
	if strings.Contains(list[0].KeyMasked, "3456") {
		t.Errorf("mask kunci salah membocorkan ekor key: %q", list[0].KeyMasked)
	}
}

func TestSecretEnvTerlaluPendekDitolak(t *testing.T) {
	for _, s := range []string{"xyz-pendek-123", "123456789012345", "               "} {
		if _, err := NewCipher(s, t.TempDir()); err == nil {
			t.Errorf("secret %q (%d char) harus ditolak", s, len(s))
		} else if strings.Contains(err.Error(), s) && strings.TrimSpace(s) != "" {
			t.Errorf("error secret membocorkan nilainya: %v", err)
		}
	}
	if _, err := NewCipher("1234567890123456", t.TempDir()); err != nil {
		t.Errorf("secret 16 char harus diterima: %v", err)
	}
}
