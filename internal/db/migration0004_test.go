package db

import (
	"path/filepath"
	"testing"
	"time"
)

// Migrasi 0004 pada database lama (versi 3) yang sudah punya jadwal +
// run jadwal: penanda jendela ditambah kosong, riwayat dipertahankan,
// dan sesudahnya jadwal bisa dihapus tanpa menghapus riwayat
// (runs.schedule_id jadi NULL; sebelumnya RESTRICT).
func TestMigrasi0004JadwalLama(t *testing.T) {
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
		if m.version > 3 {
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
		`INSERT INTO assets (id, kind, name, path) VALUES (1, 'video', 'a.mp4', 'assets/video/a.mp4')`,
		`INSERT INTO destinations (id, name, rtmp_url) VALUES (1, 'YT', 'rtmp://127.0.0.1/live')`,
		`INSERT INTO streams (id, name, asset_id, destination_id) VALUES (1, 'Ambient', 1, 1)`,
		`INSERT INTO schedules (id, stream_id, kind, start_time, duration_minutes, days, enabled)
		 VALUES (1, 1, 'harian', '19:00', 60, 127, 1)`,
		`INSERT INTO runs (id, stream_id, stream_name, schedule_id, owner,
			started_at, finished_at, result)
		 VALUES (1, 1, 'Ambient', 1, 'jadwal',
			'2026-12-20T12:00:00Z', '2026-12-20T13:00:00Z', 'selesai')`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// Sebelum 0004 jadwal ber-riwayat tidak bisa dihapus (FK RESTRICT).
	if _, err := d.Exec(`DELETE FROM schedules WHERE id = 1`); err == nil {
		t.Fatal("sebelum migrasi 0004 hapus jadwal ber-riwayat harus gagal FK")
	}
	if err := Migrate(d); err != nil {
		t.Fatalf("Migrate ke 0004: %v", err)
	}
	var windowState, warning string
	if err := d.QueryRow(`SELECT window_state FROM schedules WHERE id = 1`).
		Scan(&windowState); err != nil {
		t.Fatalf("window_state: %v", err)
	}
	if windowState != "" {
		t.Errorf("window_state jadwal lama = %q, mau kosong", windowState)
	}
	if err := d.QueryRow(`SELECT warning FROM runs WHERE id = 1`).
		Scan(&warning); err != nil {
		t.Fatalf("warning: %v", err)
	}
	// Sesudah 0004: hapus jadwal boleh, riwayat tetap, schedule_id NULL.
	if _, err := d.Exec(`DELETE FROM schedules WHERE id = 1`); err != nil {
		t.Fatalf("hapus jadwal sesudah 0004: %v", err)
	}
	var schedID any
	var result string
	if err := d.QueryRow(`SELECT schedule_id, result FROM runs WHERE id = 1`).
		Scan(&schedID, &result); err != nil {
		t.Fatal(err)
	}
	if schedID != nil || result != "selesai" {
		t.Errorf("riwayat sesudah jadwal dihapus: schedule_id=%v result=%q",
			schedID, result)
	}
	// Idempotent.
	if err := Migrate(d); err != nil {
		t.Fatalf("Migrate ulang: %v", err)
	}
}
