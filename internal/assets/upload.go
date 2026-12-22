package assets

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// UploadSession sesi upload chunked. Offset adalah offset resmi
// server: klien resume mengirim chunk mulai dari situ.
type UploadSession struct {
	ID        string
	Kind      string
	Name      string
	Size      int64
	Offset    int64
	ChunkSize int64
	// AssetID terisi sesudah complete: sesi selesai disimpan sampai
	// kedaluwarsa supaya complete/status ulang mengembalikan aset
	// yang sama (idempotent), bukan 404.
	AssetID int64
	// Completed sesi sudah complete (AssetID bisa 0 bila asetnya
	// sudah dihapus user / ditolak probe).
	Completed bool
}

type uploadRow struct {
	id          string
	userID      int64
	folderID    sql.NullInt64
	kind        string
	name        string
	ext         string
	size        int64
	received    int64
	assetID     sql.NullInt64
	completedAt sql.NullString
}

// completed sesi sudah complete; hasil complete-nya disimpan di
// assetID sampai sesi kedaluwarsa.
func (r uploadRow) completed() bool { return r.completedAt.Valid }

func (s *Store) loadSession(id string, userID int64) (uploadRow, error) {
	var r uploadRow
	err := s.db.QueryRow(
		`SELECT id, user_id, folder_id, kind, name, ext, size_bytes, received_bytes,
		        asset_id, completed_at
		 FROM upload_sessions WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&r.id, &r.userID, &r.folderID, &r.kind, &r.name, &r.ext, &r.size, &r.received,
			&r.assetID, &r.completedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return uploadRow{}, ErrNotFound
	}
	if err != nil {
		return uploadRow{}, err
	}
	return r, nil
}

// reconcile menyamakan received_bytes dengan ukuran file parsial
// sungguhan sesudah kemungkinan crash di tengah chunk: file lebih
// panjang dari catatan = chunk belum terkonfirmasi, potong; file
// lebih pendek = catatan mendahului disk, mundurkan offset.
// Dipanggil di bawah kunci sesi.
func (s *Store) reconcile(r *uploadRow) error {
	part := s.partPath(r.id)
	st, err := os.Stat(part)
	if os.IsNotExist(err) {
		if r.received != 0 {
			r.received = 0
			_, err := s.db.Exec(`UPDATE upload_sessions SET received_bytes = 0 WHERE id = ?`, r.id)
			return err
		}
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case st.Size() > r.received:
		return os.Truncate(part, r.received)
	case st.Size() < r.received:
		r.received = st.Size()
		_, err := s.db.Exec(`UPDATE upload_sessions SET received_bytes = ? WHERE id = ?`,
			r.received, r.id)
		return err
	}
	return nil
}

// humanBytes ukuran terbaca manusia ("1.5 MiB", "10.0 GiB"),
// format yang sama dengan tampilan panel.
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// checkDisk memastikan sisa disk cukup untuk need byte lagi plus
// cadangan, supaya disk tidak habis total di tengah upload.
func (s *Store) checkDisk(need int64) error {
	free, err := s.diskFreeFn(s.dataDir)
	if err != nil {
		return fmt.Errorf("cek sisa disk: %w", err)
	}
	if free < uint64(need)+s.diskReserve {
		return fmt.Errorf("%w: butuh %d byte lagi, sisa disk %d byte", ErrDiskFull, need, free)
	}
	return nil
}

// InitUpload memulai sesi upload: validasi jenis/ekstensi/tab,
// batas ukuran settings, folder sejenis, dan sisa disk, lalu buat
// file parsial kosong. Nama asli hanya nama tampil.
func (s *Store) InitUpload(userID int64, kind string, folderID *int64, filename string, size int64) (UploadSession, error) {
	if !ValidKind(kind) {
		return UploadSession{}, &ErrValidation{"Jenis aset tidak dikenal."}
	}
	name := cleanDisplayName(filename)
	if name == "" {
		return UploadSession{}, &ErrValidation{"Nama file kosong."}
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	if !extByKind[kind][ext] {
		return UploadSession{}, &ErrValidation{fmt.Sprintf(
			"File .%s tidak cocok untuk tab %s. Ekstensi yang diterima: %s.",
			ext, kindLabel(kind), strings.Join(sortedExts(kind), ", "))}
	}
	if size <= 0 {
		return UploadSession{}, &ErrValidation{"Ukuran file harus lebih dari 0."}
	}
	maxUpload, err := s.settings.MaxUploadBytes()
	if err != nil {
		return UploadSession{}, err
	}
	if size > maxUpload {
		return UploadSession{}, fmt.Errorf(
			"%w: file %s, batasnya %s", ErrTooLarge,
			humanBytes(size), humanBytes(maxUpload))
	}
	if folderID != nil {
		var folderKind string
		err := s.db.QueryRow(`SELECT kind FROM folders WHERE id = ?`, *folderID).Scan(&folderKind)
		if errors.Is(err, sql.ErrNoRows) {
			return UploadSession{}, &ErrValidation{"Folder tujuan tidak ditemukan."}
		}
		if err != nil {
			return UploadSession{}, err
		}
		if folderKind != kind {
			return UploadSession{}, &ErrValidation{"Folder tujuan beda jenis dengan file."}
		}
	}
	if err := s.checkDisk(size); err != nil {
		return UploadSession{}, err
	}

	id, err := randomID()
	if err != nil {
		return UploadSession{}, err
	}
	part := s.partPath(id)
	f, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return UploadSession{}, fmt.Errorf("buat file parsial: %w", err)
	}
	f.Close()
	now := s.now()
	_, err = s.db.Exec(
		`INSERT INTO upload_sessions
		 (id, user_id, folder_id, kind, name, ext, size_bytes, received_bytes,
		  created_at, updated_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)`,
		id, userID, folderID, kind, name, ext, size,
		now.Format(time.RFC3339), now.Format(time.RFC3339),
		now.Add(sessionTTL).Format(time.RFC3339))
	if err != nil {
		_ = os.Remove(part)
		return UploadSession{}, err
	}
	return UploadSession{
		ID: id, Kind: kind, Name: name, Size: size, Offset: 0, ChunkSize: ChunkSize,
	}, nil
}

func kindLabel(kind string) string {
	switch kind {
	case KindVideo:
		return "Video"
	case KindAudio:
		return "Audio"
	case KindGambar:
		return "Gambar"
	}
	return kind
}

func sortedExts(kind string) []string {
	var out []string
	for ext := range extByKind[kind] {
		out = append(out, "."+ext)
	}
	// Urutan tetap untuk pesan yang stabil.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// UploadStatus offset resmi server untuk resume sesudah putus.
// Sesi yang sudah complete mengembalikan offset penuh + AssetID,
// supaya klien yang kehilangan respons complete (atau menyeret file
// yang sama lagi) langsung tahu asetnya sudah jadi.
func (s *Store) UploadStatus(id string, userID int64) (UploadSession, error) {
	unlock := s.lockSession(id)
	defer unlock()
	r, err := s.loadSession(id, userID)
	if err != nil {
		return UploadSession{}, err
	}
	if r.completed() {
		return UploadSession{
			ID: r.id, Kind: r.kind, Name: r.name, Size: r.size,
			Offset: r.size, ChunkSize: ChunkSize, AssetID: r.assetID.Int64,
			Completed: true,
		}, nil
	}
	if err := s.reconcile(&r); err != nil {
		return UploadSession{}, err
	}
	return UploadSession{
		ID: r.id, Kind: r.kind, Name: r.name, Size: r.size,
		Offset: r.received, ChunkSize: ChunkSize,
	}, nil
}

// Chunk menerima satu potongan di offset yang diklaim klien.
//
//   - offset == offset server: ditambahkan.
//   - offset < offset server (chunk dobel / tumpang tindih sesudah
//     resume): bagian yang sudah diterima dilewati, hanya ekor
//     barunya yang ditambahkan. File tidak rusak.
//   - offset > offset server (chunk hilang): ditolak
//     ErrOffsetMismatch berisi offset benar, tidak ada yang ditulis.
//
// Total tidak boleh melewati ukuran deklarasi; chunk berlebih atau
// disk penuh membatalkan sesi dan menghapus file parsialnya bersih.
func (s *Store) Chunk(id string, userID, offset int64, body io.Reader) (int64, error) {
	if offset < 0 {
		return 0, &ErrValidation{"Offset chunk tidak valid."}
	}
	unlock := s.lockSession(id)
	defer unlock()
	r, err := s.loadSession(id, userID)
	if err != nil {
		return 0, err
	}
	if r.completed() {
		// Chunk dobel sesudah complete (respons complete hilang,
		// klien mengira belum selesai): semua sudah diterima.
		_, _ = io.Copy(io.Discard, io.LimitReader(body, maxChunkBytes+1))
		return r.size, nil
	}
	if err := s.reconcile(&r); err != nil {
		return 0, err
	}
	if offset > r.received {
		return r.received, &ErrOffsetMismatch{Offset: r.received}
	}
	// Baca chunk terbatas: chunk raksasa ditolak sebelum menyentuh disk.
	data, err := io.ReadAll(io.LimitReader(body, maxChunkBytes+1))
	if err != nil {
		return r.received, fmt.Errorf("baca chunk: %w", err)
	}
	if int64(len(data)) > maxChunkBytes {
		return r.received, &ErrValidation{"Chunk terlalu besar."}
	}
	skip := r.received - offset
	if skip >= int64(len(data)) {
		// Chunk dobel utuh: sudah diterima semua, tidak ada yang ditulis.
		return r.received, nil
	}
	data = data[skip:]
	if r.received+int64(len(data)) > r.size {
		s.abortLocked(r)
		return 0, &ErrValidation{
			"Upload melebihi ukuran file yang dinyatakan; upload dibatalkan."}
	}
	if err := s.checkDisk(int64(len(data))); err != nil {
		s.abortLocked(r)
		return 0, err
	}
	f, err := os.OpenFile(s.partPath(r.id), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return r.received, err
	}
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}
	cerr := f.Close()
	if werr != nil || cerr != nil {
		err := werr
		if err == nil {
			err = cerr
		}
		if errors.Is(err, syscall.ENOSPC) {
			s.abortLocked(r)
			return 0, fmt.Errorf("%w: disk penuh saat menulis chunk", ErrDiskFull)
		}
		// Tulis gagal sebagian: potong kembali ke offset resmi supaya
		// resume bersih.
		_ = os.Truncate(s.partPath(r.id), r.received)
		return r.received, fmt.Errorf("tulis chunk: %w", err)
	}
	r.received += int64(len(data))
	now := s.now()
	if _, err := s.db.Exec(
		`UPDATE upload_sessions SET received_bytes = ?, updated_at = ?, expires_at = ?
		 WHERE id = ?`,
		r.received, now.Format(time.RFC3339),
		now.Add(sessionTTL).Format(time.RFC3339), r.id); err != nil {
		return r.received, err
	}
	return r.received, nil
}

// abortLocked membatalkan sesi + file parsial. Di bawah kunci sesi.
func (s *Store) abortLocked(r uploadRow) {
	_, _ = s.db.Exec(`DELETE FROM upload_sessions WHERE id = ?`, r.id)
	_ = os.Remove(s.partPath(r.id))
}

// Abort membatalkan upload atas permintaan klien, bersih. Pada sesi
// yang sudah complete, Abort hanya melupakan hasil complete-nya;
// asetnya tidak ikut terhapus.
func (s *Store) Abort(id string, userID int64) error {
	unlock := s.lockSession(id)
	defer unlock()
	r, err := s.loadSession(id, userID)
	if err != nil {
		return err
	}
	s.abortLocked(r)
	return nil
}

// Complete menutup upload yang sudah utuh: file parsial dipindah ke
// nama disk acak + ekstensi tervalidasi, baris aset dibuat berstatus
// memproses, probe diantrekan asinkron (HTTP tidak menunggu ffprobe).
//
// Idempotent: baris sesi dipertahankan ber-asset_id sampai
// kedaluwarsa (24 jam), jadi complete ulang — respons pertama hilang
// di jaringan — mengembalikan aset yang sama, bukan 404/aset dobel.
func (s *Store) Complete(id string, userID int64) (Asset, error) {
	unlock := s.lockSession(id)
	defer unlock()
	r, err := s.loadSession(id, userID)
	if err != nil {
		return Asset{}, err
	}
	if r.completed() {
		if !r.assetID.Valid {
			// Asetnya sudah dihapus user / ditolak probe; sesi ini
			// tidak dihidupkan lagi.
			return Asset{}, ErrNotFound
		}
		return s.GetAsset(r.assetID.Int64)
	}
	if err := s.reconcile(&r); err != nil {
		return Asset{}, err
	}
	if r.received != r.size {
		return Asset{}, &ErrOffsetMismatch{Offset: r.received}
	}
	diskID, err := randomID()
	if err != nil {
		return Asset{}, err
	}
	rel := filepath.ToSlash(filepath.Join("assets", r.kind, diskID+"."+r.ext))
	abs := filepath.Join(s.dataDir, filepath.FromSlash(rel))
	if err := os.Rename(s.partPath(r.id), abs); err != nil {
		return Asset{}, fmt.Errorf("pindah file upload: %w", err)
	}
	now := s.now().Format(time.RFC3339)
	tx, err := s.db.Begin()
	if err != nil {
		_ = os.Remove(abs)
		return Asset{}, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(
		`INSERT INTO assets (folder_id, kind, name, path, size_bytes,
		 probe_status, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, 'memproses', ?, ?)`,
		r.folderID, r.kind, r.name, rel, r.size, now, now)
	if err != nil {
		_ = os.Remove(abs)
		return Asset{}, err
	}
	assetID, _ := res.LastInsertId()
	expires := s.now().Add(sessionTTL).Format(time.RFC3339)
	if _, err := tx.Exec(
		`UPDATE upload_sessions SET asset_id = ?, completed_at = ?,
		 received_bytes = ?, updated_at = ?, expires_at = ? WHERE id = ?`,
		assetID, now, r.size, now, expires, r.id); err != nil {
		_ = os.Remove(abs)
		return Asset{}, err
	}
	if err := tx.Commit(); err != nil {
		_ = os.Remove(abs)
		return Asset{}, err
	}
	s.enqueueProbe(assetID)
	return s.GetAsset(assetID)
}
