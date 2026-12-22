package db

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Folder data baru 0700, file database 0600; database lama tetap bisa
// dibuka ulang (izin diketatkan, isi tidak rusak).
func TestOpenIzinFolderDanFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("izin POSIX tidak berlaku di Windows")
	}
	dir := filepath.Join(t.TempDir(), "data")
	path := filepath.Join(dir, "gowanstream.db")

	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := Migrate(d); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("izin folder data = %v, %v; mau 0700", info.Mode().Perm(), err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("izin file database = %v, %v; mau 0600", info.Mode().Perm(), err)
	}

	// Longgarkan izin seolah database lama, buka ulang: harus tetap
	// jalan dan izin diketatkan lagi.
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	d, err = Open(path)
	if err != nil {
		t.Fatalf("Open ulang database lama: %v", err)
	}
	defer d.Close()
	if err := Migrate(d); err != nil {
		t.Fatalf("Migrate ulang: %v", err)
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Errorf("izin folder lama sesudah buka ulang = %v, mau 0700", info.Mode().Perm())
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("izin database lama sesudah buka ulang = %v, mau 0600", info.Mode().Perm())
	}
}
