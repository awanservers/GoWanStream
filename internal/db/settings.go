package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	// Embed database zona waktu supaya validasi timezone bekerja di
	// container minimal/Windows tanpa tzdata sistem.
	_ "time/tzdata"
)

// Kunci settings yang dikenal. Nilai disimpan TEXT di tabel settings;
// helper typed di bawah yang memvalidasi dan memberi default.
const (
	SettingTimezone         = "timezone"
	SettingMaxUploadBytes   = "max_upload_bytes"
	SettingLogRetentionDays = "log_retention_days"
)

// Default settings bila barisnya belum ada di database.
const (
	DefaultTimezone         = "Asia/Jakarta"
	DefaultMaxUploadBytes   = 10 << 30 // 10 GiB
	DefaultLogRetentionDays = 30
)

// Settings membaca/menulis tabel settings. Database harus sudah
// dimigrasi (Migrate) sebelum dipakai.
type Settings struct {
	db *sql.DB
}

func NewSettings(d *sql.DB) *Settings { return &Settings{db: d} }

// Get mengembalikan nilai key, atau fallback bila barisnya belum ada.
func (s *Settings) Get(key, fallback string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return fallback, nil
	}
	if err != nil {
		return "", fmt.Errorf("baca setting %s: %w", key, err)
	}
	return v, nil
}

// Set menyimpan nilai key (insert atau update).
func (s *Settings) Set(key, value string) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("kunci setting kosong")
	}
	_, err := s.db.Exec(
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value,
		                                updated_at = excluded.updated_at`,
		key, value, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("simpan setting %s: %w", key, err)
	}
	return nil
}

// validateTimezone menolak nama zona yang diterima time.LoadLocation
// tapi bukan pilihan user yang sah: "" (LoadLocation mengembalikan UTC
// tanpa error, zona berubah diam-diam) dan "Local" (zona mesin tempat
// binary jalan, bisa berubah kalau pindah server). Yang sah hanya nama
// zona IANA, contoh "Asia/Jakarta" (termasuk "UTC" bila memang dipilih).
func validateTimezone(tz string) error {
	if strings.TrimSpace(tz) == "" {
		return fmt.Errorf("timezone tidak boleh kosong (contoh: Asia/Jakarta)")
	}
	if tz == "Local" {
		return fmt.Errorf("timezone %q tidak boleh dipakai; pakai nama zona IANA (contoh: Asia/Jakarta)", tz)
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return fmt.Errorf("timezone %q tidak valid: %w", tz, err)
	}
	return nil
}

// Timezone zona waktu aplikasi (tampilan + jadwal), default Asia/Jakarta.
// Nilai tersimpan yang rusak (kosong, "Local", bukan zona IANA) adalah
// error jelas, bukan diam-diam diganti UTC/default.
func (s *Settings) Timezone() (string, error) {
	v, err := s.Get(SettingTimezone, DefaultTimezone)
	if err != nil {
		return "", err
	}
	if err := validateTimezone(v); err != nil {
		return "", fmt.Errorf("setting timezone rusak: %w", err)
	}
	return v, nil
}

func (s *Settings) SetTimezone(tz string) error {
	tz = strings.TrimSpace(tz)
	if err := validateTimezone(tz); err != nil {
		return err
	}
	return s.Set(SettingTimezone, tz)
}

// SeedTimezone mengisi settings.timezone dari env TZ, hanya saat
// barisnya belum ada (boot pertama / database baru). Sesudah baris ada,
// settings yang menang dan env TZ diabaikan sepenuhnya (tidak divalidasi,
// tidak menimpa): mengganti TZ sesudah itu tidak mengubah zona aplikasi,
// ubah lewat panel/settings. Dipanggil sekali saat boot sesudah Migrate.
func (s *Settings) SeedTimezone(tz string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("seed timezone: %w", err)
	}
	defer tx.Rollback()

	var existing string
	err = tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, SettingTimezone).Scan(&existing)
	if err == nil {
		// Sudah ada: settings menang, env diabaikan.
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("seed timezone: baca setting: %w", err)
	}

	tz = strings.TrimSpace(tz)
	if err := validateTimezone(tz); err != nil {
		return fmt.Errorf("seed timezone dari env TZ: %w", err)
	}
	if _, err := tx.Exec(
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)`,
		SettingTimezone, tz, time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		return fmt.Errorf("seed timezone: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("seed timezone: %w", err)
	}
	return nil
}

// MaxUploadBytes batas ukuran satu file upload, default 10 GiB.
func (s *Settings) MaxUploadBytes() (int64, error) {
	return s.getInt64(SettingMaxUploadBytes, DefaultMaxUploadBytes)
}

func (s *Settings) SetMaxUploadBytes(n int64) error {
	if n <= 0 {
		return fmt.Errorf("batas upload harus lebih dari 0 byte")
	}
	return s.Set(SettingMaxUploadBytes, strconv.FormatInt(n, 10))
}

// LogRetentionDays berapa hari log/riwayat disimpan, default 30.
func (s *Settings) LogRetentionDays() (int, error) {
	n, err := s.getInt64(SettingLogRetentionDays, DefaultLogRetentionDays)
	return int(n), err
}

func (s *Settings) SetLogRetentionDays(n int) error {
	if n <= 0 {
		return fmt.Errorf("retensi log harus lebih dari 0 hari")
	}
	return s.Set(SettingLogRetentionDays, strconv.Itoa(n))
}

func (s *Settings) getInt64(key string, fallback int64) (int64, error) {
	v, err := s.Get(key, "")
	if err != nil {
		return 0, err
	}
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("setting %s bernilai %q, harus angka positif", key, v)
	}
	return n, nil
}
