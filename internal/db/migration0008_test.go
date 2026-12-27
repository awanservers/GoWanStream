package db

import (
	"path/filepath"
	"testing"
	"time"
)

// Migrasi 0008 pada database lama (versi 7): tujuan lama terbaca
// platform-nya dari host URL (YouTube/Facebook/Custom) tanpa URL
// diubah, folder live + stream_videos tersedia, snapshot riwayat
// lama terisi dari stream-nya.
func TestMigrasi0008StreamingLama(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "lama.db"))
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
		if m.version > 7 {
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
		`INSERT INTO assets (id, kind, name, path) VALUES
			(1, 'video', 'a.mp4', 'assets/video/a.mp4')`,
		`INSERT INTO destinations (id, name, rtmp_url) VALUES
			(1, 'YT', 'rtmp://a.rtmp.youtube.com/live2'),
			(2, 'FB', 'rtmps://live-api-s.facebook.com:443/rtmp/'),
			(3, 'Sendiri', 'rtmp://127.0.0.1:1935/live'),
			(4, 'Cadangan', 'rtmp://b.rtmp.youtube.com/live2'),
			(5, 'Jahat', 'rtmp://notyoutube.com/live2'),
			(6, 'Jahat2', 'rtmp://youtube.com.evil.example/live2'),
			(7, 'Path', 'rtmp://127.0.0.1:1935/youtube.com/live2'),
			(8, 'JahatFB', 'rtmp://notfacebook.com/rtmp/'),
			(9, 'JahatFB2', 'rtmp://facebook.com.evil.example/rtmp/')`,
		`INSERT INTO streams (id, name, asset_id, destination_id, loop, play_mode)
		 VALUES (1, 'Ambient', 1, 1, 1, 'loop-acak')`,
		`INSERT INTO schedules (id, stream_id, kind, start_time, duration_minutes, days, enabled)
		 VALUES (1, 1, 'harian', '19:00', 60, 127, 1)`,
		`INSERT INTO runs (id, stream_id, stream_name, owner, started_at, finished_at, result)
		 VALUES (1, 1, 'Ambient', 'manual', '2026-12-26T12:00:00Z', '2026-12-26T13:00:00Z', 'selesai')`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := Migrate(d); err != nil {
		t.Fatalf("Migrate ke 0008: %v", err)
	}
	if err := Migrate(d); err != nil {
		t.Fatalf("Migrate ulang: %v", err)
	}
	platforms := map[int64][2]string{}
	rows, err := d.Query(`SELECT id, platform, rtmp_url FROM destinations ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var platform, rtmpURL string
		if err := rows.Scan(&id, &platform, &rtmpURL); err != nil {
			t.Fatal(err)
		}
		platforms[id] = [2]string{platform, rtmpURL}
	}
	rows.Close()
	want := map[int64][2]string{
		1: {"youtube", "rtmp://a.rtmp.youtube.com/live2"},
		2: {"facebook", "rtmps://live-api-s.facebook.com:443/rtmp/"},
		3: {"custom", "rtmp://127.0.0.1:1935/live"},
		// Non-preset/host jahat/path teks: custom, URL utuh.
		4: {"custom", "rtmp://b.rtmp.youtube.com/live2"},
		5: {"custom", "rtmp://notyoutube.com/live2"},
		6: {"custom", "rtmp://youtube.com.evil.example/live2"},
		7: {"custom", "rtmp://127.0.0.1:1935/youtube.com/live2"},
		8: {"custom", "rtmp://notfacebook.com/rtmp/"},
		9: {"custom", "rtmp://facebook.com.evil.example/rtmp/"},
	}
	for id, w := range want {
		if platforms[id] != w {
			t.Errorf("tujuan %d = %v, mau %v", id, platforms[id], w)
		}
	}
	var runPlatform, runMode string
	if err := d.QueryRow(`SELECT platform, play_mode FROM runs WHERE id = 1`).
		Scan(&runPlatform, &runMode); err != nil {
		t.Fatal(err)
	}
	if runPlatform != "youtube" || runMode != "loop-acak" {
		t.Errorf("snapshot riwayat lama = %q/%q, mau youtube/loop-acak",
			runPlatform, runMode)
	}
	// Folder live + stream_videos bisa dipakai, FK menjaga isi.
	if _, err := d.Exec(`INSERT INTO live_folders (id, name) VALUES (1, 'Utama')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE streams SET folder_id = 1 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM live_folders WHERE id = 1`); err == nil {
		t.Fatal("hapus folder berisi sesi harus gagal FK")
	}
	if _, err := d.Exec(`INSERT INTO stream_videos (stream_id, asset_id, position)
		VALUES (1, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM assets WHERE id = 1`); err == nil {
		t.Fatal("hapus video manual dipakai harus gagal FK")
	}
}
