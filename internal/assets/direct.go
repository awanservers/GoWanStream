package assets

// Upload gambar langsung (Thumbnail Playlist → Upload Baru):
// satu file kecil, divalidasi ekstensi + ukuran + isi sungguhan
// (ffprobe) secara sinkron sebelum disimpan sebagai aset gambar.
// File besar tetap lewat upload chunked halaman Aset.

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MaxDirectImageBytes batas upload gambar langsung.
const MaxDirectImageBytes = 20 << 20 // 20 MiB

// CreateGambarUpload menyimpan satu gambar dari reader sebagai aset
// gambar baru. Menolak ekstensi bukan gambar, ukuran melebihi
// batas, dan isi yang bukan gambar sungguhan.
func (s *Store) CreateGambarUpload(filename string, r io.Reader) (Asset, error) {
	name := cleanDisplayName(filename)
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	if !uploadExtByKind[KindGambar][ext] {
		return Asset{}, &ErrValidation{fmt.Sprintf(
			"“%s” bukan file gambar. Pakai JPG, JPEG, PNG, WEBP, atau GIF.", name)}
	}
	diskID, err := randomID()
	if err != nil {
		return Asset{}, err
	}
	rel := filepath.ToSlash(filepath.Join("assets", KindGambar, diskID+"."+ext))
	abs := filepath.Join(s.dataDir, filepath.FromSlash(rel))
	f, err := os.OpenFile(abs, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Asset{}, err
	}
	size, copyErr := io.Copy(f, io.LimitReader(r, MaxDirectImageBytes+1))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(abs)
		if copyErr != nil {
			return Asset{}, copyErr
		}
		return Asset{}, closeErr
	}
	if size == 0 {
		_ = os.Remove(abs)
		return Asset{}, &ErrValidation{"File gambar kosong."}
	}
	if size > MaxDirectImageBytes {
		_ = os.Remove(abs)
		return Asset{}, &ErrValidation{"Gambar terlalu besar, maksimal 20 MiB. Kecilkan dulu atau upload lewat halaman Aset."}
	}
	if err := s.checkDisk(size); err != nil {
		_ = os.Remove(abs)
		return Asset{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	info, err := s.probeFn(ctx, abs)
	if err != nil {
		_ = os.Remove(abs)
		if isNotMedia(err) {
			return Asset{}, &ErrValidation{fmt.Sprintf(
				"Isi “%s” bukan gambar yang valid, file ditolak.", name)}
		}
		return Asset{}, &ErrValidation{fmt.Sprintf(
			"Gambar tidak bisa diperiksa: %v", err)}
	}
	// ffprobe image2 menebak format dari ekstensi: file teks
	// bernama .png terbaca "gambar" 0x0. Gambar asli selalu
	// punya dimensi.
	if info.Kind == KindGambar && (info.Width <= 0 || info.Height <= 0) {
		_ = os.Remove(abs)
		return Asset{}, &ErrValidation{fmt.Sprintf(
			"Isi “%s” bukan gambar yang valid, file ditolak.", name)}
	}
	if info.Kind != KindGambar {
		_ = os.Remove(abs)
		return Asset{}, &ErrValidation{fmt.Sprintf(
			"Isi “%s” ternyata %s, bukan gambar.", name, kindLabel(info.Kind))}
	}
	now := s.now().Format(time.RFC3339)
	var width, height any
	if info.Width > 0 {
		width = info.Width
	}
	if info.Height > 0 {
		height = info.Height
	}
	res, err := s.db.Exec(`INSERT INTO assets
		(kind, name, path, size_bytes, width, height, video_codec,
		 probe_status, readiness, created_at, updated_at)
		VALUES ('gambar', ?, ?, ?, ?, ?, ?, 'selesai', 'ready', ?, ?)`,
		name, rel, size, width, height, info.VideoCodec, now, now)
	if err != nil {
		_ = os.Remove(abs)
		return Asset{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetAsset(id)
}
