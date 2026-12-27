package db

import (
	"path/filepath"
	"testing"
	"time"
)

// Migrasi 0011 di atas skema 0010: pool rilis rotasi + penanda
// tidak-pakai grup jadwal, data jadwal lama utuh dan defaultnya
// ikut grup sesi (disabled=0).
func TestMigrasi0011RotasiGrupJadwal(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "sudah0010.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	migs, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`CREATE TABLE schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL,
		applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, m := range migs {
		if m.version > 10 {
			continue
		}
		tx, err := d.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(m.sql); err != nil {
			t.Fatalf("migrasi %d: %v", m.version, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations
			(version, name, applied_at) VALUES (?, ?, ?)`,
			m.version, m.name, time.Now().UTC().Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO destinations (id, name, platform, rtmp_url)
			VALUES (1, 'YT', 'youtube', 'rtmp://a.rtmp.youtube.com/live2')`,
		`INSERT INTO assets (id, kind, name, path)
			VALUES (1, 'video', 'a.mp4', 'assets/video/a.mp4')`,
		`INSERT INTO streams (id, name, asset_id, destination_id)
			VALUES (1, 'Sesi', 1, 1)`,
		`INSERT INTO playlists (id, name, kind) VALUES (1, 'Grup', 'judul')`,
		`INSERT INTO schedules (id, stream_id, kind, start_time,
			duration_minutes, days, enabled, title_playlist_id)
			VALUES (1, 1, 'harian', '19:00', 60, 127, 1, 1)`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := Migrate(d); err != nil {
		t.Fatal(err)
	}
	var titleID, titleDisabled, thumbDisabled int
	if err := d.QueryRow(`SELECT title_playlist_id, title_group_disabled,
		thumbnail_group_disabled FROM schedules WHERE id = 1`).
		Scan(&titleID, &titleDisabled, &thumbDisabled); err != nil {
		t.Fatal(err)
	}
	if titleID != 1 || titleDisabled != 0 || thumbDisabled != 0 {
		t.Errorf("jadwal lama = grup %d disabled %d/%d, mau 1 dan 0/0",
			titleID, titleDisabled, thumbDisabled)
	}
	if _, err := d.Exec(`INSERT INTO rotation_released
		(playlist_id, claim_index) VALUES (1, 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO rotation_released
		(playlist_id, claim_index) VALUES (1, 0)`); err == nil {
		t.Error("indeks rilis dobel diterima")
	}
	if _, err := d.Exec(`UPDATE schedules SET title_group_disabled = 2
		WHERE id = 1`); err == nil {
		t.Error("title_group_disabled=2 diterima")
	}
}
