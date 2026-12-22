package db

import (
	"path/filepath"
	"testing"
	"time"
)

// Migrasi 0003 pada database lama (versi 2) yang sudah punya runs:
// baris riwayat lama dipertahankan, stream_name terisi dari nama
// stream, dan sesudahnya stream bisa dihapus tanpa menghapus
// riwayat (stream_id jadi NULL).
func TestMigrasi0003RiwayatLama(t *testing.T) {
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
	// Pasang hanya migrasi 1-2, seperti database sebelum Task 7.
	for _, m := range migs {
		if m.version > 2 {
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
	// Data lama: aset + tujuan + stream + run selesai.
	for _, q := range []string{
		`INSERT INTO assets (id, kind, name, path) VALUES (1, 'video', 'a.mp4', 'assets/video/a.mp4')`,
		`INSERT INTO destinations (id, name, rtmp_url) VALUES (1, 'YT', 'rtmp://127.0.0.1/live')`,
		`INSERT INTO streams (id, name, asset_id, destination_id) VALUES (1, 'Live Lama', 1, 1)`,
		`INSERT INTO runs (id, stream_id, owner, started_at, finished_at, result)
		 VALUES (1, 1, 'manual', '2026-12-20T10:00:00Z', '2026-12-20T11:00:00Z', 'selesai')`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// Sebelum 0003 stream tidak bisa dihapus (FK RESTRICT).
	if _, err := d.Exec(`DELETE FROM streams WHERE id = 1`); err == nil {
		t.Fatal("sebelum migrasi 0003 hapus stream ber-riwayat harus gagal FK")
	}

	if err := Migrate(d); err != nil {
		t.Fatalf("Migrate ke 0003: %v", err)
	}
	var streamName, result string
	var streamID *int64
	if err := d.QueryRow(`SELECT stream_id, stream_name, result FROM runs WHERE id = 1`).
		Scan(&streamID, &streamName, &result); err != nil {
		t.Fatal(err)
	}
	if streamID == nil || *streamID != 1 || streamName != "Live Lama" || result != "selesai" {
		t.Errorf("run lama sesudah migrasi: stream_id=%v nama=%q hasil=%q",
			streamID, streamName, result)
	}
	// Sesudah 0003: hapus stream boleh, riwayat tetap dengan nama.
	if _, err := d.Exec(`DELETE FROM streams WHERE id = 1`); err != nil {
		t.Fatalf("hapus stream sesudah 0003: %v", err)
	}
	streamID = nil
	if err := d.QueryRow(`SELECT stream_id, stream_name FROM runs WHERE id = 1`).
		Scan(&streamID, &streamName); err != nil {
		t.Fatal(err)
	}
	if streamID != nil || streamName != "Live Lama" {
		t.Errorf("riwayat sesudah stream dihapus: stream_id=%v nama=%q", streamID, streamName)
	}
	// Idempotent: migrasi ulang tidak error, data utuh.
	if err := Migrate(d); err != nil {
		t.Fatalf("Migrate ulang: %v", err)
	}
	var n int
	d.QueryRow(`SELECT COUNT(*) FROM runs`).Scan(&n)
	if n != 1 {
		t.Errorf("runs = %d sesudah migrasi ulang, mau 1", n)
	}
}
