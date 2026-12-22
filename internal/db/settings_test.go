package db_test

import (
	"testing"

	"github.com/awanservers/GoWanStream/internal/db"
)

// SetTimezone("")/"   " dulu diterima karena time.LoadLocation("")
// mengembalikan UTC tanpa error: zona berubah diam-diam. "Local" juga
// diterima LoadLocation, padahal artinya zona mesin, bukan pilihan user.
// Ketiganya harus ditolak dan nilai lama tidak berubah.
func TestSetTimezoneRejectsEmptyAndLocal(t *testing.T) {
	d := openMigrated(t)
	s := db.NewSettings(d)
	if err := s.SetTimezone("Asia/Makassar"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "   ", "Local", " Local "} {
		if err := s.SetTimezone(bad); err == nil {
			t.Errorf("SetTimezone(%q) harus error, tapi diterima", bad)
		}
	}
	tz, err := s.Timezone()
	if err != nil || tz != "Asia/Makassar" {
		t.Errorf("Timezone sesudah set invalid = %q, %v; mau tetap Asia/Makassar", tz, err)
	}
}

// Nilai rusak yang sudah tersimpan (edit manual DB, bug lama) harus
// error jelas dari getter, bukan diam-diam jadi UTC/Local.
func TestTimezoneGetterRejectsCorruptStoredValue(t *testing.T) {
	d := openMigrated(t)
	s := db.NewSettings(d)
	for _, bad := range []string{"", "   ", "Local", "Bukan/Zona"} {
		if _, err := d.Exec(
			`INSERT INTO settings (key, value) VALUES ('timezone', ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, bad,
		); err != nil {
			t.Fatal(err)
		}
		if tz, err := s.Timezone(); err == nil {
			t.Errorf("Timezone() dengan nilai tersimpan %q = %q tanpa error, mau error jelas", bad, tz)
		}
	}
}

// Env TZ hanya benih awal: SeedTimezone mengisi settings.timezone saat
// barisnya belum ada; sesudah ada, settings menang dan env diabaikan
// (termasuk env yang tidak valid, karena memang tidak dipakai lagi).
func TestSeedTimezoneFromEnvOnlyOnce(t *testing.T) {
	d := openMigrated(t)
	s := db.NewSettings(d)

	if err := s.SeedTimezone("Asia/Makassar"); err != nil {
		t.Fatalf("SeedTimezone pertama: %v", err)
	}
	if tz, err := s.Timezone(); err != nil || tz != "Asia/Makassar" {
		t.Fatalf("Timezone sesudah seed = %q, %v; mau Asia/Makassar", tz, err)
	}

	// Seed kedua dengan TZ lain tidak menimpa.
	if err := s.SeedTimezone("Asia/Jayapura"); err != nil {
		t.Fatalf("SeedTimezone kedua: %v", err)
	}
	if tz, err := s.Timezone(); err != nil || tz != "Asia/Makassar" {
		t.Errorf("Timezone sesudah seed kedua = %q, %v; mau tetap Asia/Makassar", tz, err)
	}
	// Env rusak pun diabaikan sesudah baris ada.
	if err := s.SeedTimezone("Local"); err != nil {
		t.Errorf("SeedTimezone(Local) sesudah baris ada harus diabaikan, dapat error: %v", err)
	}
}

func TestSeedTimezoneInvalidOnEmptyDB(t *testing.T) {
	for _, bad := range []string{"", "   ", "Local", "Bukan/Zona"} {
		d := openMigrated(t)
		s := db.NewSettings(d)
		if err := s.SeedTimezone(bad); err == nil {
			t.Errorf("SeedTimezone(%q) di DB kosong harus error", bad)
		}
		// Tidak ada baris yang tertulis: getter tetap default.
		if tz, err := s.Timezone(); err != nil || tz != db.DefaultTimezone {
			t.Errorf("Timezone sesudah seed gagal %q = %q, %v; mau default %s", bad, tz, err, db.DefaultTimezone)
		}
	}
}
