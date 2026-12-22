// Package config membaca konfigurasi GoWanStream dari environment.
//
// Tidak ada env yang wajib (desain §3). Semua punya default:
//
//	GOWAN_ADDR    alamat dengar HTTP, default ":8080"
//	GOWAN_DATA    folder data, default "./data"
//	GOWAN_SECRET  kunci enkripsi stream key, default kosong
//	              (kosong = file kunci dibuat otomatis di folder data;
//	              terisi wajib minimal MinSecretLen karakter)
//	TZ            benih awal zona waktu, default "Asia/Jakarta"
//	              bila env tidak diset. Dibaca mentah, TIDAK divalidasi
//	              di sini: TZ hanya mengisi settings.timezone saat
//	              database baru; sesudah itu settings menang dan TZ
//	              diabaikan sepenuhnya (termasuk yang kosong/invalid).
//	              Validasi hanya di db.Settings.SeedTimezone saat baris
//	              settings belum ada.
package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MinSecretLen panjang minimal GOWAN_SECRET bila diisi. Secret pendek
// mudah ditebak dan kunci enkripsi stream key diturunkan darinya;
// kosong lebih aman (file kunci acak 0600 di folder data).
const MinSecretLen = 16

// Config adalah konfigurasi aplikasi dari env. TZ mentah apa adanya
// (sudah di-trim); jangan pakai sebagai zona aplikasi — zona efektif
// selalu dari settings database (db.Settings.Timezone).
type Config struct {
	Addr    string
	DataDir string
	Secret  string
	TZ      string
}

// Load membaca env dan menerapkan default.
//
// Env yang diset tapi kosong (atau hanya spasi) untuk GOWAN_ADDR dan
// GOWAN_DATA dianggap kesalahan, bukan diam-diam memakai default: itu
// hampir selalu tanda konfigurasi yang keliru. TZ pengecualian: kosong/
// invalid/Local tidak error di sini, karena config belum membuka
// database dan belum tahu apakah settings.timezone sudah ada (DB lama:
// TZ diabaikan, boot jalan) atau belum (DB segar: SeedTimezone menolak
// dengan pesan jelas).
func Load() (Config, error) {
	cfg := Config{
		Addr:    ":8080",
		DataDir: "./data",
		TZ:      "Asia/Jakarta",
	}

	if v, ok := os.LookupEnv("GOWAN_ADDR"); ok {
		cfg.Addr = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("GOWAN_DATA"); ok {
		cfg.DataDir = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("GOWAN_SECRET"); ok {
		cfg.Secret = v
	}
	if v, ok := os.LookupEnv("TZ"); ok {
		cfg.TZ = strings.TrimSpace(v)
	}

	if cfg.Addr == "" {
		return Config{}, fmt.Errorf("GOWAN_ADDR tidak boleh kosong (contoh: :8080)")
	}
	if err := validateAddr(cfg.Addr); err != nil {
		return Config{}, err
	}
	if cfg.DataDir == "" {
		return Config{}, fmt.Errorf("GOWAN_DATA tidak boleh kosong (contoh: ./data)")
	}
	if cfg.Secret != "" &&
		utf8.RuneCountInString(strings.TrimSpace(cfg.Secret)) < MinSecretLen {
		// Pesan tidak memuat nilai secretnya.
		return Config{}, fmt.Errorf(
			"GOWAN_SECRET terlalu pendek: minimal %d karakter, atau kosongkan supaya file kunci dibuat otomatis di folder data",
			MinSecretLen)
	}

	return cfg, nil
}

// validateAddr memastikan addr berbentuk host:port dengan port 1-65535
// (port 0 ditolak: OS akan memilih port acak, panel jadi tidak ketemu).
// Host boleh kosong (":8080" = semua interface).
func validateAddr(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("GOWAN_ADDR %q tidak valid, harus host:port (contoh: :8080): %w", addr, err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("GOWAN_ADDR %q tidak valid, port harus angka 1-65535", addr)
	}
	return nil
}
