package db

import (
	"path/filepath"
	"testing"
	"time"
)

// Migrasi 0010 (YouTube API) di atas skema 0009 berisi data lama:
// tabel/kolom baru ada, data stream/jadwal lama utuh, default
// konfigurasi API mati (perilaku tahap 1), indeks rotasi 0.
func TestMigrasi0010YouTubeAPI(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "sudah0009.db"))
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
		if m.version > 9 {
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
	if _, err := d.Exec(`INSERT INTO destinations
		(id, name, platform, rtmp_url)
		VALUES (1, 'YT lama', 'youtube', 'rtmp://a.rtmp.youtube.com/live2')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO assets (id, kind, name, path)
		VALUES (1, 'video', 'ambient.mp4', 'assets/video/ambient.mp4')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO streams
		(id, name, asset_id, destination_id)
		VALUES (1, 'Sesi lama', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO playlists (id, name, kind)
		VALUES (1, 'Grup Judul', 'judul')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO runs
		(id, stream_id, stream_name, owner, started_at)
		VALUES (1, 1, 'Sesi lama', 'manual', '2026-12-27T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}

	if err := Migrate(d); err != nil {
		t.Fatal(err)
	}

	var ytEnabled, rotation int
	var ytPrivacy, ytVideo string
	if err := d.QueryRow(`SELECT yt_enabled, yt_privacy FROM streams
		WHERE id = 1`).Scan(&ytEnabled, &ytPrivacy); err != nil {
		t.Fatal(err)
	}
	if ytEnabled != 0 || ytPrivacy != "public" {
		t.Errorf("default API stream lama = %d/%q, mau 0/public", ytEnabled, ytPrivacy)
	}
	if err := d.QueryRow(`SELECT rotation_next_index FROM playlists
		WHERE id = 1`).Scan(&rotation); err != nil {
		t.Fatal(err)
	}
	if rotation != 0 {
		t.Errorf("indeks rotasi awal = %d, mau 0", rotation)
	}
	if err := d.QueryRow(`SELECT yt_video_id FROM runs WHERE id = 1`).
		Scan(&ytVideo); err != nil {
		t.Fatal(err)
	}
	if ytVideo != "" {
		t.Errorf("yt_video_id run lama = %q, mau kosong", ytVideo)
	}
	for _, table := range []string{"youtube_config", "youtube_channels",
		"youtube_oauth_states"} {
		var n int
		if err := d.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
			t.Errorf("tabel %s: %v", table, err)
		}
	}
	// CHECK privasi/interval iklan menolak nilai di luar API.
	if _, err := d.Exec(`UPDATE streams SET yt_privacy = 'semua'
		WHERE id = 1`); err == nil {
		t.Error("yt_privacy tidak valid diterima")
	}
	if _, err := d.Exec(`UPDATE streams SET yt_ads_interval_minutes = 61
		WHERE id = 1`); err == nil {
		t.Error("interval iklan 61 diterima")
	}
}
