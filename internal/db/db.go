// Package db membuka database SQLite GoWanStream dan menjalankan migrasi.
//
// Driver pure-Go modernc.org/sqlite: binary tetap bisa dibangun dengan
// CGO_ENABLED=0 untuk amd64/arm64 (desain §3).
//
// Konvensi timestamp: semua kolom waktu TEXT RFC3339 UTC
// (time.Time.UTC().Format(time.RFC3339)). Zona waktu aplikasi hanya
// untuk tampilan dan perhitungan jadwal, bukan penyimpanan.
//
// Satu writer: SetMaxOpenConns(1). Beban panel kecil, dan satu koneksi
// menghilangkan kelas error "database is locked" antar goroutine sendiri
// (supervisor, scheduler, HTTP) tanpa perlu antrean tulis terpisah.
// WAL tetap dipakai supaya pembaca eksternal (backup, sqlite3 CLI)
// tidak terblokir dan crash tidak merusak file utama.
package db

import (
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Open membuka (atau membuat) database di path. Folder induk dibuat bila
// belum ada. WAL, foreign_keys, dan busy_timeout dipasang lewat DSN
// supaya berlaku di koneksi yang dipakai pool.
//
// Izin file: folder data dibuat 0700 dan file database 0600 (database
// berisi hash password dan, kelak, stream key terenkripsi). Folder yang
// sudah ada diketatkan ke 0700 kecuali folder kerja/root — folder data
// memang khusus aplikasi ini; database lama tidak diubah isinya, hanya
// izinnya. Di Windows izin POSIX tidak berlaku, chmod di sana no-op.
func Open(path string) (*sql.DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("path database kosong")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("path database %q: %w", path, err)
	}
	dir := filepath.Dir(abs)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("buat folder database %s: %w", dir, err)
	}
	if cwd, err := os.Getwd(); err == nil && dir != cwd && dir != filepath.Dir(dir) {
		// Best-effort: folder milik user lain (volume Docker) bisa
		// gagal di-chmod; itu bukan alasan gagal boot.
		_ = os.Chmod(dir, 0o700)
	}
	// Buat file database 0600 lebih dulu supaya SQLite memakainya apa
	// adanya dan file -wal/-shm mewarisi izin yang sama.
	if f, err := os.OpenFile(abs, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		f.Close()
		_ = os.Chmod(abs, 0o600)
	}

	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "synchronous(NORMAL)")
	// Transaksi tulis langsung mengambil reserved lock: penulis kedua
	// menunggu busy_timeout, bukan gagal di tengah transaksi.
	q.Set("_txlock", "immediate")
	dsn := (&url.URL{Scheme: "file", Path: abs, RawQuery: q.Encode()}).String()

	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("buka database %s: %w", abs, err)
	}
	d.SetMaxOpenConns(1)
	d.SetMaxIdleConns(1)
	if err := d.Ping(); err != nil {
		d.Close()
		return nil, fmt.Errorf("buka database %s: %w", abs, err)
	}
	// Ketatkan file pendamping WAL database lama yang mungkin 0644.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Chmod(abs+suffix, 0o600)
	}
	return d, nil
}

type migration struct {
	version int
	name    string
	sql     string
}

func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return nil, err
	}
	var out []migration
	seen := map[int]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		base := strings.TrimSuffix(e.Name(), ".sql")
		num, _, ok := strings.Cut(base, "_")
		if !ok {
			return nil, fmt.Errorf("nama migrasi %q harus NNNN_nama.sql", e.Name())
		}
		version, err := strconv.Atoi(num)
		if err != nil || version < 1 {
			return nil, fmt.Errorf("nama migrasi %q harus NNNN_nama.sql", e.Name())
		}
		if prev, dup := seen[version]; dup {
			return nil, fmt.Errorf("versi migrasi %d dobel: %s dan %s", version, prev, e.Name())
		}
		seen[version] = e.Name()
		body, err := migrationsFS.ReadFile("migrations/" + e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: version, name: base, sql: string(body)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	if len(out) == 0 {
		return nil, fmt.Errorf("tidak ada file migrasi ter-embed")
	}
	return out, nil
}

// Migrate menjalankan migrasi yang belum terpasang, berurutan, satu
// transaksi per migrasi. Idempotent: boot ulang tidak mengulang yang
// sudah tercatat di schema_migrations. Database yang migrasinya lebih
// baru dari binary ditolak dengan pesan jelas, bukan dijalankan diam-diam.
func Migrate(d *sql.DB) error {
	migs, err := loadMigrations()
	if err != nil {
		return err
	}
	if _, err := d.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INTEGER PRIMARY KEY,
		name       TEXT NOT NULL,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return fmt.Errorf("buat schema_migrations: %w", err)
	}

	applied := map[int]bool{}
	rows, err := d.Query(`SELECT version FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("baca schema_migrations: %w", err)
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return err
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	known := map[int]bool{}
	for _, m := range migs {
		known[m.version] = true
	}
	for v := range applied {
		if !known[v] {
			return fmt.Errorf("database memakai migrasi versi %d yang tidak dikenal binary ini; pakai binary yang lebih baru", v)
		}
	}

	for _, m := range migs {
		if applied[m.version] {
			continue
		}
		if err := applyMigration(d, m); err != nil {
			return err
		}
	}
	return nil
}

func applyMigration(d *sql.DB, m migration) error {
	tx, err := d.Begin()
	if err != nil {
		return fmt.Errorf("migrasi %s: %w", m.name, err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(m.sql); err != nil {
		return fmt.Errorf("migrasi %s gagal, di-rollback: %w", m.name, err)
	}
	if _, err := tx.Exec(
		`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)`,
		m.version, m.name, time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		return fmt.Errorf("migrasi %s catat versi: %w", m.name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migrasi %s commit: %w", m.name, err)
	}
	return nil
}
