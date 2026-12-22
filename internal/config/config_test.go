package config

import (
	"os"
	"strings"
	"testing"
)

// unsetEnv memastikan env kosong selama tes, lalu mengembalikan nilai lama.
func unsetEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		old, had := os.LookupEnv(k)
		if err := os.Unsetenv(k); err != nil {
			t.Fatalf("unset %s: %v", k, err)
		}
		t.Cleanup(func() {
			if had {
				_ = os.Setenv(k, old)
			} else {
				_ = os.Unsetenv(k)
			}
		})
	}
}

func TestLoadDefault(t *testing.T) {
	unsetEnv(t, "GOWAN_ADDR", "GOWAN_DATA", "GOWAN_SECRET", "TZ")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Addr != ":8080" {
		t.Errorf("Addr = %q, mau %q", cfg.Addr, ":8080")
	}
	if cfg.DataDir != "./data" {
		t.Errorf("DataDir = %q, mau %q", cfg.DataDir, "./data")
	}
	if cfg.Secret != "" {
		t.Errorf("Secret = %q, mau kosong", cfg.Secret)
	}
	if cfg.TZ != "Asia/Jakarta" {
		t.Errorf("TZ = %q, mau %q", cfg.TZ, "Asia/Jakarta")
	}
}

func TestLoadOverrideEnv(t *testing.T) {
	t.Setenv("GOWAN_ADDR", "127.0.0.1:9090")
	t.Setenv("GOWAN_DATA", "/srv/gowan/data")
	t.Setenv("GOWAN_SECRET", "rahasia-tes-yang-panjang")
	t.Setenv("TZ", "Asia/Makassar")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Addr != "127.0.0.1:9090" {
		t.Errorf("Addr = %q, mau %q", cfg.Addr, "127.0.0.1:9090")
	}
	if cfg.DataDir != "/srv/gowan/data" {
		t.Errorf("DataDir = %q, mau %q", cfg.DataDir, "/srv/gowan/data")
	}
	if cfg.Secret != "rahasia-tes-yang-panjang" {
		t.Errorf("Secret tidak sama dengan env")
	}
	if cfg.TZ != "Asia/Makassar" {
		t.Errorf("TZ = %q, mau %q", cfg.TZ, "Asia/Makassar")
	}
}

// TZ dibaca mentah di config, TIDAK divalidasi di sini. Dulu Load()
// menolak TZ invalid/kosong tiap boot (TestLoadTZInvalid), padahal TZ
// hanya benih awal: sesudah settings.timezone ada, settings yang menang
// dan env harus diabaikan sepenuhnya — DB lama + TZ rusak tetap boot.
// Config belum membuka database, jadi belum tahu DB lama atau baru;
// validasi TZ hanya di db.Settings.SeedTimezone saat baris settings
// belum ada (DB segar + TZ invalid/kosong/Local tetap gagal boot di sana,
// dites di internal/db dan cmd/gowanstream).
func TestLoadTZInvalidTidakError(t *testing.T) {
	unsetEnv(t, "GOWAN_ADDR", "GOWAN_DATA", "GOWAN_SECRET")

	for _, tz := range []string{"Bukan/Zona", "", "   ", "Local"} {
		t.Setenv("TZ", tz)
		cfg, err := Load()
		if err != nil {
			t.Errorf("Load() dengan TZ=%q tidak boleh error di config, dapat: %v", tz, err)
			continue
		}
		if want := strings.TrimSpace(tz); cfg.TZ != want {
			t.Errorf("Load() TZ=%q: cfg.TZ = %q, mau mentah %q", tz, cfg.TZ, want)
		}
	}
}

func TestLoadAddrKosong(t *testing.T) {
	unsetEnv(t, "GOWAN_DATA", "GOWAN_SECRET", "TZ")
	t.Setenv("GOWAN_ADDR", "")

	if _, err := Load(); err == nil {
		t.Fatal("Load() dengan GOWAN_ADDR kosong harus error, dapat nil")
	}
}

func TestLoadAddrInvalid(t *testing.T) {
	unsetEnv(t, "GOWAN_DATA", "GOWAN_SECRET", "TZ")

	for _, addr := range []string{"8080", ":99999", "  ", ":0", "127.0.0.1:0"} {
		t.Setenv("GOWAN_ADDR", addr)
		if _, err := Load(); err == nil {
			t.Errorf("Load() dengan GOWAN_ADDR=%q harus error, dapat nil", addr)
		}
	}
}

func TestLoadSecretTerlaluPendekDitolak(t *testing.T) {
	unsetEnv(t, "GOWAN_ADDR", "GOWAN_DATA", "TZ")
	for _, s := range []string{"xyz-pendek-123", "123456789012345", "   "} {
		t.Setenv("GOWAN_SECRET", s)
		_, err := Load()
		if err == nil {
			t.Errorf("Load() GOWAN_SECRET %d char harus error", len(s))
		} else if strings.TrimSpace(s) != "" && strings.Contains(err.Error(), s) {
			t.Errorf("error membocorkan nilai secret: %v", err)
		}
	}
	t.Setenv("GOWAN_SECRET", "1234567890123456")
	if _, err := Load(); err != nil {
		t.Errorf("Load() secret 16 char harus lolos: %v", err)
	}
}
