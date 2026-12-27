package db_test

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/awanservers/GoWanStream/internal/db"
)

func openMigrated(t *testing.T) *sql.DB {
	t.Helper()
	// Folder induk sengaja belum ada: Open harus membuatnya.
	path := filepath.Join(t.TempDir(), "sub", "gowanstream.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(d); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return d
}

func TestMigrateFromEmptyCreatesAllTables(t *testing.T) {
	d := openMigrated(t)
	want := []string{
		"users", "sessions", "assets", "folders", "playlists",
		"playlist_items", "destinations", "streams", "schedules",
		"runs", "settings", "schema_migrations",
		"upload_sessions", "asset_notices", "title_items", "import_jobs",
		"youtube_config", "youtube_channels", "youtube_oauth_states",
		"rotation_released",
	}
	for _, table := range want {
		var name string
		err := d.QueryRow(
			`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table,
		).Scan(&name)
		if err != nil {
			t.Errorf("tabel %s tidak ada: %v", table, err)
		}
	}
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatalf("hitung schema_migrations: %v", err)
	}
	if n != 11 {
		t.Errorf("schema_migrations berisi %d baris, mau 11 (0001-0011)", n)
	}
}

func TestMigrateIdempotent(t *testing.T) {
	d := openMigrated(t)
	for i := 0; i < 2; i++ {
		if err := db.Migrate(d); err != nil {
			t.Fatalf("Migrate ulang ke-%d: %v", i+1, err)
		}
	}
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 11 {
		t.Errorf("sesudah Migrate berulang schema_migrations %d baris, mau tetap 11", n)
	}
}

func TestPragmasWALAndForeignKeys(t *testing.T) {
	d := openMigrated(t)
	var mode string
	if err := d.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, mau wal", mode)
	}
	var fk int
	if err := d.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if fk != 1 {
		t.Errorf("foreign_keys = %d, mau 1 (on)", fk)
	}
}

func insertAsset(t *testing.T, d *sql.DB, path string) int64 {
	t.Helper()
	res, err := d.Exec(
		`INSERT INTO assets (kind, name, path) VALUES ('video', 'Lagu', ?)`, path)
	if err != nil {
		t.Fatalf("insert asset: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func insertDestination(t *testing.T, d *sql.DB) int64 {
	t.Helper()
	res, err := d.Exec(
		`INSERT INTO destinations (name, rtmp_url) VALUES ('YT', 'rtmp://a.rtmp.youtube.com/live2')`)
	if err != nil {
		t.Fatalf("insert destination: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestForeignKeyRestrictAssetInPlaylist(t *testing.T) {
	d := openMigrated(t)
	assetID := insertAsset(t, d, "assets/abc.mp4")
	res, err := d.Exec(`INSERT INTO playlists (name) VALUES ('Mix')`)
	if err != nil {
		t.Fatal(err)
	}
	playlistID, _ := res.LastInsertId()
	if _, err := d.Exec(
		`INSERT INTO playlist_items (playlist_id, asset_id, position) VALUES (?, ?, 1)`,
		playlistID, assetID); err != nil {
		t.Fatal(err)
	}

	// Aset dipakai playlist: hapus harus ditolak RESTRICT.
	if _, err := d.Exec(`DELETE FROM assets WHERE id = ?`, assetID); err == nil {
		t.Fatal("hapus aset yang dipakai playlist_items harus ditolak, tapi berhasil")
	}

	// Hapus playlist: item ikut terhapus (cascade dari playlist).
	if _, err := d.Exec(`DELETE FROM playlists WHERE id = ?`, playlistID); err != nil {
		t.Fatalf("hapus playlist: %v", err)
	}
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM playlist_items`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("playlist_items tersisa %d sesudah playlist dihapus, mau 0 (cascade)", n)
	}
	// Sekarang aset bebas dihapus.
	if _, err := d.Exec(`DELETE FROM assets WHERE id = ?`, assetID); err != nil {
		t.Errorf("hapus aset bebas: %v", err)
	}
}

func TestStreamSourceExactlyOne(t *testing.T) {
	d := openMigrated(t)
	assetID := insertAsset(t, d, "assets/abc.mp4")
	destID := insertDestination(t, d)
	res, err := d.Exec(`INSERT INTO playlists (name) VALUES ('Mix')`)
	if err != nil {
		t.Fatal(err)
	}
	playlistID, _ := res.LastInsertId()

	// Tanpa sumber: ditolak.
	if _, err := d.Exec(
		`INSERT INTO streams (name, destination_id) VALUES ('S', ?)`, destID); err == nil {
		t.Error("stream tanpa sumber harus ditolak CHECK")
	}
	// Dua sumber: ditolak.
	if _, err := d.Exec(
		`INSERT INTO streams (name, asset_id, playlist_id, destination_id) VALUES ('S', ?, ?, ?)`,
		assetID, playlistID, destID); err == nil {
		t.Error("stream dengan aset+playlist harus ditolak CHECK")
	}
	// Tepat satu: diterima, default status stopped, owner manual, generation 0.
	res, err = d.Exec(
		`INSERT INTO streams (name, asset_id, destination_id) VALUES ('S', ?, ?)`,
		assetID, destID)
	if err != nil {
		t.Fatalf("stream satu sumber: %v", err)
	}
	id, _ := res.LastInsertId()
	var status, owner string
	var generation int
	if err := d.QueryRow(
		`SELECT status, owner, generation FROM streams WHERE id = ?`, id,
	).Scan(&status, &owner, &generation); err != nil {
		t.Fatal(err)
	}
	if status != "stopped" || owner != "manual" || generation != 0 {
		t.Errorf("default stream = %s/%s/gen %d, mau stopped/manual/0", status, owner, generation)
	}
	// Owner di luar manual/jadwal ditolak.
	if _, err := d.Exec(`UPDATE streams SET owner = 'hantu' WHERE id = ?`, id); err == nil {
		t.Error("owner tidak valid harus ditolak CHECK")
	}
}

func TestCheckConstraints(t *testing.T) {
	d := openMigrated(t)
	assetID := insertAsset(t, d, "assets/abc.mp4")
	destID := insertDestination(t, d)
	res, err := d.Exec(
		`INSERT INTO streams (name, asset_id, destination_id) VALUES ('S', ?, ?)`,
		assetID, destID)
	if err != nil {
		t.Fatal(err)
	}
	streamID, _ := res.LastInsertId()

	bad := []struct {
		name string
		sql  string
		args []any
	}{
		{"asset kind", `INSERT INTO assets (kind, name, path) VALUES ('dokumen', 'X', 'assets/x')`, nil},
		{"asset readiness", `INSERT INTO assets (kind, name, path, readiness) VALUES ('video', 'X', 'assets/y', 'mungkin')`, nil},
		{"asset path dobel", `INSERT INTO assets (kind, name, path) VALUES ('video', 'X', 'assets/abc.mp4')`, nil},
		{"schedule kind", `INSERT INTO schedules (stream_id, kind, start_time, duration_minutes) VALUES (?, 'mingguan', '19:00', 60)`, []any{streamID}},
		{"schedule durasi 0", `INSERT INTO schedules (stream_id, kind, start_time, duration_minutes) VALUES (?, 'harian', '19:00', 0)`, []any{streamID}},
		{"schedule days 0", `INSERT INTO schedules (stream_id, kind, start_time, duration_minutes, days) VALUES (?, 'harian', '19:00', 60, 0)`, []any{streamID}},
		{"schedule days 128", `INSERT INTO schedules (stream_id, kind, start_time, duration_minutes, days) VALUES (?, 'harian', '19:00', 60, 128)`, []any{streamID}},
		{"schedule days -1", `INSERT INTO schedules (stream_id, kind, start_time, duration_minutes, days) VALUES (?, 'harian', '19:00', 60, -1)`, []any{streamID}},
		{"run result", `INSERT INTO runs (stream_id, started_at, result) VALUES (?, '2026-12-20T12:00:00Z', 'hilang')`, []any{streamID}},
		{"username dobel", `INSERT INTO users (username, password_hash) VALUES ('admin', 'x')`, nil}, // pertama lolos, dicek terpisah di bawah
	}
	for _, tc := range bad[:len(bad)-1] {
		if _, err := d.Exec(tc.sql, tc.args...); err == nil {
			t.Errorf("%s: harus ditolak, tapi berhasil", tc.name)
		}
	}
	// Username unik.
	if _, err := d.Exec(`INSERT INTO users (username, password_hash) VALUES ('admin', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO users (username, password_hash) VALUES ('admin', 'y')`); err == nil {
		t.Error("username dobel harus ditolak")
	}
	// Schedule valid: days default 127.
	res, err = d.Exec(
		`INSERT INTO schedules (stream_id, kind, start_time, duration_minutes) VALUES (?, 'harian', '19:00', 60)`,
		streamID)
	if err != nil {
		t.Fatalf("schedule valid: %v", err)
	}
	schedID, _ := res.LastInsertId()
	var days, enabled int
	if err := d.QueryRow(`SELECT days, enabled FROM schedules WHERE id = ?`, schedID).Scan(&days, &enabled); err != nil {
		t.Fatal(err)
	}
	if days != 127 || enabled != 1 {
		t.Errorf("default schedule days=%d enabled=%d, mau 127/1", days, enabled)
	}
}

func TestSettingsDefaultsAndRoundtrip(t *testing.T) {
	d := openMigrated(t)
	s := db.NewSettings(d)

	// Belum ada baris: default.
	tz, err := s.Timezone()
	if err != nil || tz != "Asia/Jakarta" {
		t.Errorf("Timezone default = %q, %v; mau Asia/Jakarta", tz, err)
	}
	maxUp, err := s.MaxUploadBytes()
	if err != nil || maxUp != db.DefaultMaxUploadBytes {
		t.Errorf("MaxUploadBytes default = %d, %v; mau %d", maxUp, err, db.DefaultMaxUploadBytes)
	}
	ret, err := s.LogRetentionDays()
	if err != nil || ret != db.DefaultLogRetentionDays {
		t.Errorf("LogRetentionDays default = %d, %v; mau %d", ret, err, db.DefaultLogRetentionDays)
	}
	v, err := s.Get("belum_ada", "cadangan")
	if err != nil || v != "cadangan" {
		t.Errorf("Get belum ada = %q, %v; mau cadangan", v, err)
	}

	// Roundtrip string + typed.
	if err := s.Set("kunci", "nilai"); err != nil {
		t.Fatal(err)
	}
	if v, err = s.Get("kunci", ""); err != nil || v != "nilai" {
		t.Errorf("Get sesudah Set = %q, %v; mau nilai", v, err)
	}
	if err := s.SetTimezone("Asia/Makassar"); err != nil {
		t.Fatal(err)
	}
	if tz, err = s.Timezone(); err != nil || tz != "Asia/Makassar" {
		t.Errorf("Timezone sesudah set = %q, %v", tz, err)
	}
	if err := s.SetTimezone("Bukan/Zona"); err == nil {
		t.Error("SetTimezone zona invalid harus error")
	}
	if err := s.SetMaxUploadBytes(12345); err != nil {
		t.Fatal(err)
	}
	if maxUp, err = s.MaxUploadBytes(); err != nil || maxUp != 12345 {
		t.Errorf("MaxUploadBytes sesudah set = %d, %v", maxUp, err)
	}
	if err := s.SetMaxUploadBytes(0); err == nil {
		t.Error("SetMaxUploadBytes(0) harus error")
	}
	if err := s.SetLogRetentionDays(7); err != nil {
		t.Fatal(err)
	}
	if ret, err = s.LogRetentionDays(); err != nil || ret != 7 {
		t.Errorf("LogRetentionDays sesudah set = %d, %v", ret, err)
	}
	if err := s.SetLogRetentionDays(0); err == nil {
		t.Error("SetLogRetentionDays(0) harus error")
	}
}

// Run 'dilewati': jadwal yang tidak dijalankan (mis. stream sudah live
// manual). started_at = jam terjadwal, finished_at = started_at
// (keadaan akhir, bukan NULL yang artinya masih berjalan).
func TestRunResultDilewati(t *testing.T) {
	d := openMigrated(t)
	assetID := insertAsset(t, d, "assets/abc.mp4")
	destID := insertDestination(t, d)
	res, err := d.Exec(
		`INSERT INTO streams (name, asset_id, destination_id) VALUES ('S', ?, ?)`,
		assetID, destID)
	if err != nil {
		t.Fatal(err)
	}
	streamID, _ := res.LastInsertId()

	if _, err := d.Exec(
		`INSERT INTO runs (stream_id, owner, started_at, finished_at, result, error_message)
		 VALUES (?, 'jadwal', '2026-12-20T12:00:00Z', '2026-12-20T12:00:00Z', 'dilewati', 'stream sudah live manual')`,
		streamID); err != nil {
		t.Errorf("insert run result dilewati harus lolos: %v", err)
	}
	for _, ok := range []string{"selesai", "dihentikan", "gagal"} {
		if _, err := d.Exec(
			`INSERT INTO runs (stream_id, started_at, finished_at, result)
			 VALUES (?, '2026-12-20T12:00:00Z', '2026-12-20T13:00:00Z', ?)`,
			streamID, ok); err != nil {
			t.Errorf("insert run result %s harus lolos: %v", ok, err)
		}
	}
	if _, err := d.Exec(
		`INSERT INTO runs (stream_id, started_at, result) VALUES (?, '2026-12-20T12:00:00Z', 'ngawur')`,
		streamID); err == nil {
		t.Error("insert run result ngawur harus ditolak CHECK")
	}
	// days=1 (Senin saja) valid; days=0 ditolak di TestCheckConstraints.
	if _, err := d.Exec(
		`INSERT INTO schedules (stream_id, kind, start_time, duration_minutes, days)
		 VALUES (?, 'harian', '19:00', 60, 1)`, streamID); err != nil {
		t.Errorf("schedule days=1 harus lolos: %v", err)
	}
}
