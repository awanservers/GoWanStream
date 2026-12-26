package db

import (
	"path/filepath"
	"testing"
	"time"
)

// Migrasi 0005 pada database lama (versi 4): playlist video lama
// tetap terbaca (kind video, item side video, posisi sama), mode
// putar stream diturunkan dari order_mode/loop playlist atau loop
// aset tunggal, jadwal lama play_mode kosong (ikut stream).
func TestMigrasi0005KoleksiLama(t *testing.T) {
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
		if m.version > 4 {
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
			(1, 'video', 'a.mp4', 'assets/video/a.mp4'),
			(2, 'video', 'b.mp4', 'assets/video/b.mp4')`,
		`INSERT INTO playlists (id, name, order_mode, loop) VALUES
			(1, 'Acak Loop', 'acak', 1),
			(2, 'Urut Sekali', 'urut', 0)`,
		`INSERT INTO playlist_items (playlist_id, asset_id, position) VALUES
			(1, 1, 1), (1, 2, 2), (1, 1, 3), (2, 2, 1)`,
		`INSERT INTO destinations (id, name, rtmp_url) VALUES (1, 'YT', 'rtmp://127.0.0.1/live')`,
		`INSERT INTO streams (id, name, playlist_id, destination_id, loop) VALUES
			(1, 'DariAcak', 1, 1, 1), (2, 'DariSekali', 2, 1, 1)`,
		`INSERT INTO streams (id, name, asset_id, destination_id, loop) VALUES
			(3, 'AsetLoop', 1, 1, 1), (4, 'AsetSekali', 2, 1, 0)`,
		`INSERT INTO schedules (id, stream_id, kind, start_time, duration_minutes, days, enabled)
		 VALUES (1, 1, 'harian', '19:00', 60, 127, 1)`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := Migrate(d); err != nil {
		t.Fatalf("Migrate ke 0005: %v", err)
	}
	// Idempotent.
	if err := Migrate(d); err != nil {
		t.Fatalf("Migrate ulang: %v", err)
	}
	var kind string
	if err := d.QueryRow(`SELECT kind FROM playlists WHERE id = 1`).Scan(&kind); err != nil {
		t.Fatal(err)
	}
	if kind != "video" {
		t.Errorf("kind playlist lama = %q, mau video", kind)
	}
	rows, err := d.Query(`SELECT asset_id, side, position FROM playlist_items
		WHERE playlist_id = 1 ORDER BY position`)
	if err != nil {
		t.Fatal(err)
	}
	var got [][3]any
	for rows.Next() {
		var assetID, pos int64
		var side string
		if err := rows.Scan(&assetID, &side, &pos); err != nil {
			t.Fatal(err)
		}
		got = append(got, [3]any{assetID, side, pos})
	}
	rows.Close()
	want := [][3]any{{int64(1), "video", int64(1)}, {int64(2), "video", int64(2)}, {int64(1), "video", int64(3)}}
	if len(got) != len(want) {
		t.Fatalf("item playlist lama = %v, mau %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("item %d = %v, mau %v", i, got[i], want[i])
		}
	}
	modes := map[int64]string{}
	mrows, err := d.Query(`SELECT id, play_mode FROM streams ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for mrows.Next() {
		var id int64
		var mode string
		if err := mrows.Scan(&id, &mode); err != nil {
			t.Fatal(err)
		}
		modes[id] = mode
	}
	mrows.Close()
	wantModes := map[int64]string{1: "loop-acak", 2: "tanpa-loop", 3: "loop-urut", 4: "tanpa-loop"}
	for id, want := range wantModes {
		if modes[id] != want {
			t.Errorf("stream %d play_mode = %q, mau %q", id, modes[id], want)
		}
	}
	var schedMode string
	var titleID, thumbID any
	if err := d.QueryRow(`SELECT play_mode, title_playlist_id, thumbnail_playlist_id
		FROM schedules WHERE id = 1`).Scan(&schedMode, &titleID, &thumbID); err != nil {
		t.Fatal(err)
	}
	if schedMode != "" || titleID != nil || thumbID != nil {
		t.Errorf("jadwal lama play_mode=%q title=%v thumb=%v, mau kosong/NULL/NULL",
			schedMode, titleID, thumbID)
	}
	// Grup judul yang dipakai jadwal tidak bisa dihapus (FK RESTRICT).
	if _, err := d.Exec(`INSERT INTO playlists (id, name, kind) VALUES (9, 'Judul', 'judul')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE schedules SET title_playlist_id = 9 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM playlists WHERE id = 9`); err == nil {
		t.Fatal("hapus grup judul dipakai jadwal harus gagal FK")
	}
}
