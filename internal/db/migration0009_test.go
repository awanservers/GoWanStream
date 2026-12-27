package db

import (
	"path/filepath"
	"testing"
	"time"
)

// Migrasi 0009 mengoreksi database yang 0008 versi awalnya sudah
// jalan: label preset yang salah (host jahat, path teks, server
// cadangan non-preset) turun jadi custom tanpa URL diubah;
// tujuan preset sah tetap preset.
func TestMigrasi0009KoreksiPlatform(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "sudah0008.db"))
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
		if m.version > 8 {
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
	// Data seperti hasil 0008 versi awal (pencocokan teks bebas).
	if _, err := d.Exec(`INSERT INTO destinations
		(id, name, platform, rtmp_url) VALUES
		(1, 'YT sah', 'youtube', 'rtmp://a.rtmp.youtube.com/live2'),
		(2, 'FB sah', 'facebook', 'rtmps://live-api-s.facebook.com:443/rtmp/'),
		(3, 'Cadangan', 'youtube', 'rtmp://b.rtmp.youtube.com/live2'),
		(4, 'Jahat', 'youtube', 'rtmp://notyoutube.com/live2'),
		(5, 'Jahat2', 'youtube', 'rtmp://youtube.com.evil.example/live2'),
		(6, 'Path', 'facebook', 'rtmp://127.0.0.1:1935/facebook.com/rtmp/'),
		(7, 'Sendiri', 'custom', 'rtmp://127.0.0.1:1935/live')`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(d); err != nil {
		t.Fatalf("Migrate ke 0009: %v", err)
	}
	if err := Migrate(d); err != nil {
		t.Fatalf("Migrate ulang: %v", err)
	}
	want := map[int64][2]string{
		1: {"youtube", "rtmp://a.rtmp.youtube.com/live2"},
		2: {"facebook", "rtmps://live-api-s.facebook.com:443/rtmp/"},
		3: {"custom", "rtmp://b.rtmp.youtube.com/live2"},
		4: {"custom", "rtmp://notyoutube.com/live2"},
		5: {"custom", "rtmp://youtube.com.evil.example/live2"},
		6: {"custom", "rtmp://127.0.0.1:1935/facebook.com/rtmp/"},
		7: {"custom", "rtmp://127.0.0.1:1935/live"},
	}
	rows, err := d.Query(`SELECT id, platform, rtmp_url FROM destinations ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var id int64
		var platform, rtmpURL string
		if err := rows.Scan(&id, &platform, &rtmpURL); err != nil {
			t.Fatal(err)
		}
		seen++
		if got := [2]string{platform, rtmpURL}; got != want[id] {
			t.Errorf("tujuan %d = %v, mau %v", id, got, want[id])
		}
	}
	if seen != len(want) {
		t.Errorf("tujuan terbaca %d, mau %d", seen, len(want))
	}
}
