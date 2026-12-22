package main

import (
	"path/filepath"
	"testing"

	"github.com/awanservers/GoWanStream/internal/config"
)

// bootSekali menjalankan jalur boot yang sama dengan run() sampai
// database siap: config.Load() dari env, lalu bootDatabase (buka DB,
// migrasi, SeedTimezone, baca timezone efektif). Database ditutup lagi
// sebelum kembali; yang dikembalikan timezone efektifnya.
func bootSekali(t *testing.T) (string, error) {
	t.Helper()
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}
	database, tz, err := bootDatabase(cfg)
	if err != nil {
		return "", err
	}
	if err := database.Close(); err != nil {
		t.Fatalf("tutup database: %v", err)
	}
	return tz, nil
}

// DB lama (settings.timezone sudah ada) + env TZ invalid/kosong/Local:
// boot tetap jalan dan settings menang. Ini residual mayor ronde 1:
// dulu config.Load() memvalidasi TZ tiap boot sebelum DB dibuka,
// sehingga TZ rusak menggagalkan boot padahal env sudah tidak dipakai.
func TestBootDatabaseLamaTZInvalidDiabaikan(t *testing.T) {
	t.Setenv("GOWAN_ADDR", ":8080")
	t.Setenv("GOWAN_DATA", t.TempDir())

	// Boot pertama database segar: TZ jadi benih settings.
	t.Setenv("TZ", "Asia/Makassar")
	if tz, err := bootSekali(t); err != nil || tz != "Asia/Makassar" {
		t.Fatalf("boot pertama = %q, %v; mau Asia/Makassar", tz, err)
	}

	for _, bad := range []string{"Bukan/Zona", "", "Local"} {
		t.Setenv("TZ", bad)
		tz, err := bootSekali(t)
		if err != nil {
			t.Errorf("boot DB lama dengan TZ=%q harus jalan, dapat error: %v", bad, err)
			continue
		}
		if tz != "Asia/Makassar" {
			t.Errorf("boot DB lama dengan TZ=%q: timezone efektif %q, mau tetap Asia/Makassar", bad, tz)
		}
	}
}

// DB segar + env TZ invalid/kosong/Local: tetap gagal boot jelas
// (validasi di SeedTimezone saat baris settings belum ada), dan kegagalan
// itu tidak meracuni database: boot ulang dengan TZ valid berhasil.
func TestBootDatabaseSegarTZInvalidGagal(t *testing.T) {
	t.Setenv("GOWAN_ADDR", ":8080")

	for _, bad := range []string{"Bukan/Zona", "", "Local"} {
		t.Setenv("GOWAN_DATA", filepath.Join(t.TempDir(), "data"))
		t.Setenv("TZ", bad)
		if tz, err := bootSekali(t); err == nil {
			t.Errorf("boot DB segar dengan TZ=%q = %q tanpa error, mau gagal jelas", bad, tz)
		}
		// Perbaiki env, boot ulang di folder yang sama: harus jalan.
		t.Setenv("TZ", "Asia/Makassar")
		if tz, err := bootSekali(t); err != nil || tz != "Asia/Makassar" {
			t.Errorf("boot ulang sesudah TZ=%q diperbaiki = %q, %v; mau Asia/Makassar", bad, tz, err)
		}
	}
}

func TestVersionRequested(t *testing.T) {
	for _, args := range [][]string{{"-version"}, {"--version"}} {
		if !versionRequested(args) {
			t.Errorf("versionRequested(%v) = false, mau true", args)
		}
	}
	for _, args := range [][]string{nil, {"-h"}, {"-version", "extra"}, {"version"}} {
		if versionRequested(args) {
			t.Errorf("versionRequested(%v) = true, mau false", args)
		}
	}
}
