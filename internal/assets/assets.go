// Package assets mengelola aset media GoWanStream (desain §5):
// upload chunked dengan resume, probe ffprobe asinkron, kesiapan
// live, folder satu tingkat per jenis, dan guard hapus aset yang
// sedang dipakai playlist/stream/jadwal.
//
// Tata letak folder data:
//
//	assets/<jenis>/<id-acak>.<ext>   file aset (nama disk acak,
//	                                  tabrakan mustahil; nama asli
//	                                  hanya nama tampil di DB)
//	thumbs/<id-acak>.jpg             thumbnail video
//	uploads/<id-sesi>.part           file parsial upload berjalan
//
// Semua path di DB relatif terhadap folder data dan selalu divalidasi
// tidak keluar dari foldernya sebelum dibuka/dihapus (path traversal
// mustahil walau baris DB rusak).
package assets

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/awanservers/GoWanStream/internal/db"
	"github.com/awanservers/GoWanStream/internal/probe"
)

// Jenis aset (sama dengan CHECK di skema).
const (
	KindVideo  = "video"
	KindAudio  = "audio"
	KindGambar = "gambar"
)

// Ekstensi yang diterima per jenis. Ini saringan awal saja; isi file
// tetap divalidasi ffprobe sesudah upload (file palsu ditolak bersih).
var extByKind = map[string]map[string]bool{
	KindVideo:  {"mp4": true, "mkv": true, "mov": true, "webm": true, "avi": true, "ts": true, "m4v": true, "mpg": true, "mpeg": true},
	KindAudio:  {"mp3": true, "aac": true, "m4a": true, "ogg": true, "opus": true, "wav": true, "flac": true},
	KindGambar: {"jpg": true, "jpeg": true, "png": true, "webp": true, "gif": true, "bmp": true},
}

// uploadExtByKind format yang diterima modal Upload per tab
// (audit panel acuan). InitUpload menegakkannya di server; import
// link/GDrive memakai extByKind yang lebih luas karena jenisnya
// terdeteksi dari isi file, bukan dipilih user.
var uploadExtByKind = map[string]map[string]bool{
	KindVideo:  {"mp4": true, "mkv": true, "webm": true},
	KindAudio:  {"mp3": true, "wav": true, "m4a": true, "flac": true, "ogg": true, "aac": true},
	KindGambar: {"jpg": true, "jpeg": true, "png": true, "webp": true, "gif": true},
}

// UploadExts daftar ekstensi upload satu jenis, urutan audit
// panel acuan (untuk teks format di modal upload).
func UploadExts(kind string) []string {
	switch kind {
	case KindVideo:
		return []string{"mp4", "mkv", "webm"}
	case KindAudio:
		return []string{"mp3", "wav", "m4a", "flac", "ogg", "aac"}
	case KindGambar:
		return []string{"jpg", "jpeg", "png", "webp", "gif"}
	}
	return nil
}

func ValidKind(kind string) bool {
	_, ok := extByKind[kind]
	return ok
}

// Asset satu baris tabel assets.
type Asset struct {
	ID              int64
	FolderID        *int64
	Kind            string
	Name            string
	Path            string
	SizeBytes       int64
	DurationSeconds *float64
	VideoCodec      string
	AudioCodec      string
	Width           *int64
	Height          *int64
	FPS             *float64
	Bitrate         *int64
	GOPSeconds      *float64
	ProbeStatus     string // "memproses" | "selesai"
	Readiness       string // "ready" | "not_ready"
	ReadinessReason string
	ThumbnailPath   string
	CreatedAt       string
}

// Folder satu folder aset satu tingkat.
type Folder struct {
	ID        int64
	Kind      string
	Name      string
	Count     int
	SizeBytes int64
	CreatedAt string
}

// Notice pemberitahuan hasil probe gagal (file ditolak bersih).
type Notice struct {
	ID        int64
	Name      string
	Message   string
	CreatedAt string
}

var (
	ErrNotFound = errors.New("tidak ditemukan")
	ErrTooLarge = errors.New("file melebihi batas ukuran upload")
	ErrDiskFull = errors.New("sisa disk tidak cukup")
)

// ErrValidation pesan validasi siap tampil ke user.
type ErrValidation struct{ Message string }

func (e *ErrValidation) Error() string { return e.Message }

// ErrOffsetMismatch chunk/complete datang dengan offset yang tidak
// sama dengan offset resmi server; Offset adalah offset yang benar
// untuk resume.
type ErrOffsetMismatch struct{ Offset int64 }

func (e *ErrOffsetMismatch) Error() string {
	return fmt.Sprintf("offset tidak cocok, server sudah menerima %d byte", e.Offset)
}

// ErrInUse aset masih dipakai; pesan menyebut pemakainya.
type ErrInUse struct{ Message string }

func (e *ErrInUse) Error() string { return e.Message }

const (
	// ChunkSize ukuran chunk yang diminta ke klien.
	ChunkSize = 4 << 20
	// maxChunkBytes batas satu request chunk (klien boleh lebih kecil).
	maxChunkBytes = 16 << 20
	// sessionTTL sesi upload tanpa aktivitas selama ini dibersihkan.
	sessionTTL = 24 * time.Hour
	// orphanMinAge file yatim baru dibersihkan sesudah umur ini,
	// supaya file yang baru di-rename sebelum baris DB-nya masuk
	// tidak ikut terhapus.
	orphanMinAge = time.Hour
	// noticeKeep pemberitahuan probe gagal yang disimpan.
	noticeKeep   = 20
	probeWorkers = 2
)

// Store pengelola aset di atas database + folder data.
type Store struct {
	db       *sql.DB
	dataDir  string
	settings *db.Settings

	// Injectable untuk tes.
	probeFn func(ctx context.Context, path string) (probe.MediaInfo, error)
	// importAllowHosts seam tes internal: host:port yang boleh
	// dihubungi import walau privat/http (server lokal tes).
	// TIDAK terekspos env/UI; produksi selalu kosong sehingga
	// SSRF guard penuh berlaku.
	importAllowHosts  map[string]bool
	importDriveBase   string
	importLookupIP    func(ctx context.Context, host string) ([]net.IP, error)
	importFileTimeout time.Duration
	importQueue       chan int64
	importPending     atomic.Int64 // job import antre/berjalan
	thumbFn           func(ctx context.Context, src, dst string, at float64) error
	diskFreeFn        func(path string) (uint64, error)
	diskReserve       uint64
	nowFn             func() time.Time

	// Kunci per sesi upload: chunk sesi yang sama diserialkan,
	// sesi berbeda jalan paralel.
	locksMu sync.Mutex
	locks   map[string]*sync.Mutex

	// Antrean probe: worker terbatas, antrean id saja. probeQueued
	// mencegah aset yang sama diantrekan dobel (complete + boot +
	// tombol Periksa ulang bersamaan).
	queue        chan int64
	probeMu      sync.Mutex
	probeQueued  map[int64]bool
	probePending atomic.Int64 // pekerjaan probe yang belum selesai
	workers      sync.WaitGroup
	ctx          context.Context
	cancel       context.CancelFunc
	started      bool
}

// NewStore menyiapkan folder aset di dalam dataDir. Panggil Start
// untuk menjalankan worker probe + pembersihan berkala.
func NewStore(database *sql.DB, dataDir string, settings *db.Settings) (*Store, error) {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("folder data %q: %w", dataDir, err)
	}
	s := &Store{
		db:          database,
		dataDir:     abs,
		settings:    settings,
		probeFn:     probe.Probe,
		thumbFn:     probe.Thumbnail,
		diskFreeFn:  diskFree,
		diskReserve: 100 << 20, // sisakan 100 MiB sesudah upload
		nowFn:       time.Now,
		locks:       map[string]*sync.Mutex{},
		queue:       make(chan int64, 256),
		probeQueued: map[int64]bool{},
		importQueue: make(chan int64, 64),
	}
	for _, sub := range []string{
		filepath.Join("assets", KindVideo),
		filepath.Join("assets", KindAudio),
		filepath.Join("assets", KindGambar),
		"thumbs", "uploads",
	} {
		if err := os.MkdirAll(filepath.Join(abs, sub), 0o700); err != nil {
			return nil, fmt.Errorf("buat folder %s: %w", sub, err)
		}
	}
	return s, nil
}

// Start menjalankan worker probe, mengantrekan ulang aset yang masih
// 'memproses' (sisa restart), dan membersihkan sesi kedaluwarsa +
// file yatim sekarang dan tiap jam sampai ctx selesai / Close.
func (s *Store) Start(ctx context.Context) {
	if s.started {
		return
	}
	s.started = true
	s.ctx, s.cancel = context.WithCancel(ctx)
	for i := 0; i < probeWorkers; i++ {
		s.workers.Add(1)
		go s.probeWorker()
	}
	s.workers.Add(1)
	go s.importWorker()
	// Job import tertinggal dari proses sebelumnya tidak
	// dilanjutkan diam-diam: tandai gagal supaya statusnya jujur
	// dan user bisa import ulang.
	if _, err := s.db.Exec(`UPDATE import_jobs SET status = 'gagal',
		message = 'Import terputus karena server berhenti. Import ulang link-nya.',
		updated_at = ? WHERE status IN ('antre', 'jalan')`,
		s.now().Format(time.RFC3339)); err != nil {
		log.Printf("aset: tandai job import tertinggal: %v", err)
	}
	if err := s.Cleanup(s.nowFn()); err != nil {
		log.Printf("aset: pembersihan awal: %v", err)
	}
	rows, err := s.db.Query(`SELECT id FROM assets WHERE probe_status = 'memproses'`)
	if err == nil {
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			s.enqueueProbe(id)
		}
	}
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case now := <-ticker.C:
				if err := s.Cleanup(now); err != nil {
					log.Printf("aset: pembersihan berkala: %v", err)
				}
			}
		}
	}()
}

// Close menghentikan worker probe sesudah antrean yang berjalan
// selesai (probe yang sedang jalan dibatalkan lewat ctx).
func (s *Store) Close() {
	if !s.started {
		return
	}
	s.cancel()
	s.workers.Wait()
}

// WaitIdle menunggu semua import + probe yang terantre selesai
// (tes/shutdown). Import yang selesai mengantrekan probe file
// hasilnya, jadi keduanya dicek bergantian sampai sama-sama nol:
// menunggu probe dulu (urutan lama) bisa pulang sebelum probe dari
// import yang masih jalan sempat diantrekan (tes import flaky).
// Counter pending dinaikkan sebelum pekerjaan masuk antrean dan
// diturunkan sesudah selesai; probe hasil import sudah terhitung
// sebelum importPending turun, jadi tidak ada celah nol palsu.
func (s *Store) WaitIdle(ctx context.Context) error {
	for {
		if s.importPending.Load() == 0 && s.probePending.Load() == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func (s *Store) now() time.Time { return s.nowFn().UTC() }

func randomID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// absPath mengubah path relatif DB menjadi absolut dan memastikan
// hasilnya tetap di dalam subfolder yang dimaksud.
func (s *Store) absPath(sub, rel string) (string, error) {
	if rel == "" || filepath.IsAbs(rel) {
		return "", fmt.Errorf("path aset tidak valid: %q", rel)
	}
	base := filepath.Join(s.dataDir, sub)
	abs := filepath.Join(s.dataDir, filepath.FromSlash(rel))
	if abs != base && !strings.HasPrefix(abs, base+string(filepath.Separator)) {
		return "", fmt.Errorf("path aset keluar folder %s: %q", sub, rel)
	}
	return abs, nil
}

// AssetAbs path absolut file aset (tervalidasi di dalam assets/).
func (s *Store) AssetAbs(a Asset) (string, error) {
	return s.absPath("assets", a.Path)
}

// ThumbnailAbs path absolut thumbnail (tervalidasi di dalam thumbs/).
func (s *Store) ThumbnailAbs(a Asset) (string, error) {
	return s.absPath("thumbs", a.ThumbnailPath)
}

// ---------- daftar & CRUD aset ----------

const assetCols = `id, folder_id, kind, name, path, size_bytes,
	duration_seconds, video_codec, audio_codec, width, height, fps,
	bitrate, gop_seconds, probe_status, readiness, readiness_reason,
	thumbnail_path, created_at`

func scanAsset(row interface{ Scan(...any) error }) (Asset, error) {
	var a Asset
	var folderID, width, height, bitrate sql.NullInt64
	var duration, fps, gop sql.NullFloat64
	err := row.Scan(&a.ID, &folderID, &a.Kind, &a.Name, &a.Path, &a.SizeBytes,
		&duration, &a.VideoCodec, &a.AudioCodec, &width, &height, &fps,
		&bitrate, &gop, &a.ProbeStatus, &a.Readiness, &a.ReadinessReason,
		&a.ThumbnailPath, &a.CreatedAt)
	if err != nil {
		return Asset{}, err
	}
	if folderID.Valid {
		a.FolderID = &folderID.Int64
	}
	if duration.Valid {
		a.DurationSeconds = &duration.Float64
	}
	if width.Valid {
		a.Width = &width.Int64
	}
	if height.Valid {
		a.Height = &height.Int64
	}
	if fps.Valid {
		a.FPS = &fps.Float64
	}
	if bitrate.Valid {
		a.Bitrate = &bitrate.Int64
	}
	if gop.Valid {
		a.GOPSeconds = &gop.Float64
	}
	return a, nil
}

func (s *Store) GetAsset(id int64) (Asset, error) {
	a, err := scanAsset(s.db.QueryRow(`SELECT `+assetCols+` FROM assets WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Asset{}, ErrNotFound
	}
	if err != nil {
		return Asset{}, fmt.Errorf("baca aset %d: %w", id, err)
	}
	return a, nil
}

// SortOrder urutan daftar aset (toolbar File Media).
const (
	SortTerbaru = "terbaru"
	SortTerlama = "terlama"
	SortNamaAZ  = "nama-az"
	SortNamaZA  = "nama-za"
)

func ValidSort(sort string) bool {
	switch sort {
	case SortTerbaru, SortTerlama, SortNamaAZ, SortNamaZA:
		return true
	}
	return false
}

func sortClause(sort string) string {
	switch sort {
	case SortTerlama:
		return ` ORDER BY created_at ASC, id ASC`
	case SortNamaAZ:
		return ` ORDER BY name COLLATE NOCASE ASC, id ASC`
	case SortNamaZA:
		return ` ORDER BY name COLLATE NOCASE DESC, id DESC`
	default:
		return ` ORDER BY created_at DESC, id DESC`
	}
}

// ListQuery saringan daftar aset halaman File Media.
type ListQuery struct {
	Kind         string
	FolderID     *int64
	FilterFolder bool   // true + FolderID nil = tanpa folder saja
	Search       string // substring nama, tidak peka huruf
	Sort         string
	Limit        int // 0 = tanpa batas
	Offset       int // lewati N baris pertama (pagination load-more)
}

// ListAssets daftar aset satu jenis, terbaru dulu. filterFolder=false
// = semua folder; true + folderID nil = tanpa folder saja.
func (s *Store) ListAssets(kind string, folderID *int64, filterFolder bool) ([]Asset, error) {
	list, _, err := s.ListAssetsQuery(ListQuery{
		Kind: kind, FolderID: folderID, FilterFolder: filterFolder,
	})
	return list, err
}

// ListAssetsQuery daftar aset tersaring + total sebelum Limit
// (untuk tombol Tampilkan Lebih Banyak).
func (s *Store) ListAssetsQuery(q ListQuery) ([]Asset, int, error) {
	where := ` WHERE kind = ?`
	args := []any{q.Kind}
	if q.FilterFolder {
		if q.FolderID == nil {
			where += ` AND folder_id IS NULL`
		} else {
			where += ` AND folder_id = ?`
			args = append(args, *q.FolderID)
		}
	}
	if search := strings.TrimSpace(q.Search); search != "" {
		// Escape wildcard LIKE supaya %/_ di nama dicari apa adanya.
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(search)
		where += ` AND name LIKE ? ESCAPE '\'`
		args = append(args, "%"+esc+"%")
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM assets`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("hitung aset: %w", err)
	}
	query := `SELECT ` + assetCols + ` FROM assets` + where + sortClause(q.Sort)
	if q.Limit > 0 {
		query += ` LIMIT ?`
		args = append(args, q.Limit)
		if q.Offset > 0 {
			query += ` OFFSET ?`
			args = append(args, q.Offset)
		}
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("daftar aset: %w", err)
	}
	defer rows.Close()
	var out []Asset
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// UsedAssetIDs himpunan aset yang sedang dipakai playlist, stream
// (sumber langsung), atau jadwal aktif (lewat stream sumber
// langsung maupun playlist-nya): badge TERKUNCI SEDANG DIPAKAI,
// rename + hapus terkunci.
func (s *Store) UsedAssetIDs() (map[int64]bool, error) {
	out := map[int64]bool{}
	rows, err := s.db.Query(
		`SELECT DISTINCT asset_id FROM playlist_items
		 UNION SELECT asset_id FROM stream_videos
		 UNION SELECT asset_id FROM streams WHERE asset_id IS NOT NULL
	 UNION SELECT yt_thumbnail_asset_id FROM streams
	   WHERE yt_thumbnail_asset_id IS NOT NULL
		 UNION SELECT st.asset_id FROM schedules sc
		   JOIN streams st ON st.id = sc.stream_id
		   WHERE sc.enabled = 1 AND st.asset_id IS NOT NULL
		 UNION SELECT pi.asset_id FROM schedules sc
		   JOIN streams st ON st.id = sc.stream_id
		   JOIN playlist_items pi ON pi.playlist_id = st.playlist_id
		   WHERE sc.enabled = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// DiskFree sisa byte yang bisa dipakai di filesystem path (folder
// data), untuk status server di Beranda. Sama dengan cek disk
// upload.
func DiskFree(path string) (uint64, error) { return diskFree(path) }

// DiskUsage total + sisa byte filesystem path, untuk kartu
// Penggunaan Disk di Beranda (tampilan saja).
func DiskUsage(path string) (total, free uint64, err error) {
	return diskUsage(path)
}

// ReadinessCounts jumlah aset BELUM READY yang sudah selesai
// diperiksa dan yang masih memproses (untuk ringkasan Beranda).
// Aset memproses readiness-nya memang 'not_ready' di DB, tapi belum
// tentu berakhir BELUM READY, jadi dihitung terpisah dan jujur.
func (s *Store) ReadinessCounts() (belumReady, memproses int, err error) {
	err = s.db.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN probe_status = 'selesai'
			AND readiness = 'not_ready' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN probe_status = 'memproses'
			THEN 1 ELSE 0 END), 0)
		FROM assets`).Scan(&belumReady, &memproses)
	return belumReady, memproses, err
}

// Counts jumlah aset per jenis (untuk tab).
func (s *Store) Counts() (map[string]int, error) {
	rows, err := s.db.Query(`SELECT kind, COUNT(*) FROM assets GROUP BY kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{KindVideo: 0, KindAudio: 0, KindGambar: 0}
	for rows.Next() {
		var kind string
		var n int
		if err := rows.Scan(&kind, &n); err != nil {
			return nil, err
		}
		out[kind] = n
	}
	return out, rows.Err()
}

// Notices pemberitahuan probe gagal terbaru.
func (s *Store) Notices(limit int) ([]Notice, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.Query(
		`SELECT id, name, message, created_at FROM asset_notices
		 ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Notice
	for rows.Next() {
		var n Notice
		if err := rows.Scan(&n.ID, &n.Name, &n.Message, &n.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// DismissNotice menutup satu pemberitahuan upload ditolak.
func (s *Store) DismissNotice(id int64) error {
	res, err := s.db.Exec(`DELETE FROM asset_notices WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func cleanDisplayName(name string) string {
	name = strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	if utf8.RuneCountInString(name) > 200 {
		name = string([]rune(name)[:200])
	}
	return strings.TrimSpace(name)
}

// RenameAsset mengganti nama tampil (nama file di disk tidak
// berubah). Ekstensi tetap: nama baru boleh tanpa ekstensi atau
// dengan ekstensi yang sama, hasilnya selalu memakai ekstensi
// file aslinya. Aset yang sedang dipakai playlist/stream/jadwal
// terkunci (TERKUNCI SEDANG DIPAKAI), rename ditolak di server.
func (s *Store) RenameAsset(id int64, name string) error {
	asset, err := s.GetAsset(id)
	if err != nil {
		return err
	}
	if msg, err := s.assetInUse(id); err != nil {
		return err
	} else if msg != "" {
		return &ErrInUse{"Aset terkunci karena sedang dipakai. " + msg}
	}
	ext := strings.ToLower(filepath.Ext(asset.Path)) // ".mp4"
	base := strings.TrimSpace(name)
	if ext != "" && strings.HasSuffix(strings.ToLower(base), ext) {
		base = strings.TrimSpace(base[:len(base)-len(ext)])
	}
	if base == "" || base == "." || base == ".." {
		return &ErrValidation{"Nama aset tidak boleh kosong."}
	}
	if strings.ContainsAny(base, `/\`) {
		return &ErrValidation{"Nama aset tidak boleh mengandung garis miring."}
	}
	base = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, base)
	base = strings.TrimSpace(base)
	if base == "" {
		return &ErrValidation{"Nama aset tidak boleh kosong."}
	}
	if utf8.RuneCountInString(base) > 180 {
		return &ErrValidation{"Nama aset maksimal 180 karakter."}
	}
	full := base + ext
	res, err := s.db.Exec(`UPDATE assets SET name = ?, updated_at = ? WHERE id = ?`,
		full, s.now().Format(time.RFC3339), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MoveAsset memindah aset ke folder (nil = tanpa folder). Folder
// harus sejenis dengan aset. Aset TERKUNCI SEDANG DIPAKAI tidak
// boleh dipindah (sama seperti rename/hapus): bulk + drag melewati
// dan melaporkan namanya, pindah satuan ditolak pesan jelas.
func (s *Store) MoveAsset(id int64, folderID *int64) error {
	asset, err := s.GetAsset(id)
	if err != nil {
		return err
	}
	if msg, err := s.assetInUse(id); err != nil {
		return err
	} else if msg != "" {
		return &ErrInUse{"Aset terkunci karena sedang dipakai, tidak dipindah. " + msg}
	}
	if folderID != nil {
		var kind string
		err := s.db.QueryRow(`SELECT kind FROM folders WHERE id = ?`, *folderID).Scan(&kind)
		if errors.Is(err, sql.ErrNoRows) {
			return &ErrValidation{"Folder tujuan tidak ditemukan."}
		}
		if err != nil {
			return err
		}
		if kind != asset.Kind {
			return &ErrValidation{"Folder tujuan beda jenis dengan aset."}
		}
	}
	_, err = s.db.Exec(`UPDATE assets SET folder_id = ?, updated_at = ? WHERE id = ?`,
		folderID, s.now().Format(time.RFC3339), id)
	return err
}

// DeleteAsset menghapus aset bersih (baris + file + thumbnail).
// Ditolak dengan pesan menyebut pemakainya bila masih dipakai
// playlist, stream (sumber langsung), atau jadwal aktif lewat stream.
func (s *Store) DeleteAsset(id int64) error {
	asset, err := s.GetAsset(id)
	if err != nil {
		return err
	}
	if msg, err := s.assetInUse(id); err != nil {
		return err
	} else if msg != "" {
		return &ErrInUse{msg}
	}
	res, err := s.db.Exec(`DELETE FROM assets WHERE id = ?`, id)
	if err != nil {
		// FK RESTRICT adalah pengaman terakhir bila pemakai muncul
		// di antara cek dan hapus.
		if strings.Contains(err.Error(), "FOREIGN KEY") {
			if msg, qerr := s.assetInUse(id); qerr == nil && msg != "" {
				return &ErrInUse{msg}
			}
			return &ErrInUse{"Aset masih dipakai dan tidak bisa dihapus."}
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.removeAssetFiles(asset)
	return nil
}

func (s *Store) removeAssetFiles(asset Asset) {
	if abs, err := s.AssetAbs(asset); err == nil {
		if err := os.Remove(abs); err != nil && !os.IsNotExist(err) {
			log.Printf("aset: hapus file %s: %v", asset.Path, err)
		}
	}
	if asset.ThumbnailPath != "" {
		if abs, err := s.ThumbnailAbs(asset); err == nil {
			if err := os.Remove(abs); err != nil && !os.IsNotExist(err) {
				log.Printf("aset: hapus thumbnail %s: %v", asset.ThumbnailPath, err)
			}
		}
	}
}

// assetInUse mengembalikan pesan pemakai, atau "" bila bebas.
func (s *Store) assetInUse(id int64) (string, error) {
	var parts []string
	names := func(query string, args ...any) ([]string, error) {
		if len(args) == 0 {
			args = []any{id}
		}
		rows, err := s.db.Query(query, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return nil, err
			}
			out = append(out, name)
		}
		return out, rows.Err()
	}
	playlists, err := names(
		`SELECT DISTINCT p.name FROM playlist_items pi
		 JOIN playlists p ON p.id = pi.playlist_id
		 WHERE pi.asset_id = ? ORDER BY p.name`)
	if err != nil {
		return "", err
	}
	if len(playlists) > 0 {
		parts = append(parts, "playlist "+quoteNames(playlists))
	}
	streams, err := names(
		`SELECT DISTINCT s.name FROM streams s
		 WHERE s.asset_id = ? OR s.yt_thumbnail_asset_id = ?
		    OR s.id IN (SELECT stream_id FROM stream_videos WHERE asset_id = ?)
		 ORDER BY s.name`, id, id, id)
	if err != nil {
		return "", err
	}
	if len(streams) > 0 {
		parts = append(parts, "stream "+quoteNames(streams))
	}
	// Jadwal aktif yang memakai aset ini lewat stream sumber langsung
	// maupun lewat playlist di stream itu.
	schedStreams, err := s.assetInUseSchedules(id)
	if err != nil {
		return "", err
	}
	if len(schedStreams) > 0 {
		parts = append(parts, "jadwal aktif di stream "+quoteNames(schedStreams))
	}
	if len(parts) == 0 {
		return "", nil
	}
	return "Aset masih dipakai " + strings.Join(parts, ", ") +
		". Lepaskan dulu dari sana sebelum menghapus.", nil
}

func (s *Store) assetInUseSchedules(id int64) ([]string, error) {
	rows, err := s.db.Query(
		`SELECT DISTINCT st.name FROM schedules sc
		 JOIN streams st ON st.id = sc.stream_id
		 WHERE sc.enabled = 1 AND (st.asset_id = ?
		    OR st.id IN (SELECT stream_id FROM stream_videos WHERE asset_id = ?)
		    OR st.playlist_id IN (SELECT playlist_id FROM playlist_items WHERE asset_id = ?))
		 ORDER BY st.name`, id, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func quoteNames(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = "“" + n + "”"
	}
	return strings.Join(quoted, ", ")
}

// ---------- folder ----------

func (s *Store) ListFolders(kind string) ([]Folder, error) {
	rows, err := s.db.Query(
		`SELECT f.id, f.kind, f.name, COUNT(a.id),
		        COALESCE(SUM(a.size_bytes), 0), f.created_at
		 FROM folders f
		 LEFT JOIN assets a ON a.folder_id = f.id
		 WHERE f.kind = ? GROUP BY f.id ORDER BY f.name COLLATE NOCASE`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Folder
	for rows.Next() {
		var f Folder
		if err := rows.Scan(&f.ID, &f.Kind, &f.Name, &f.Count, &f.SizeBytes, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetFolder satu folder beserta jumlah + ukuran isinya.
func (s *Store) GetFolder(id int64) (Folder, error) {
	var f Folder
	err := s.db.QueryRow(
		`SELECT f.id, f.kind, f.name, COUNT(a.id),
		        COALESCE(SUM(a.size_bytes), 0), f.created_at
		 FROM folders f LEFT JOIN assets a ON a.folder_id = f.id
		 WHERE f.id = ? GROUP BY f.id`, id).
		Scan(&f.ID, &f.Kind, &f.Name, &f.Count, &f.SizeBytes, &f.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Folder{}, ErrNotFound
	}
	if err != nil {
		return Folder{}, err
	}
	return f, nil
}

func cleanFolderName(name string) (string, error) {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name))
	if name == "" {
		return "", &ErrValidation{"Nama folder tidak boleh kosong."}
	}
	if utf8.RuneCountInString(name) > 80 {
		return "", &ErrValidation{"Nama folder maksimal 80 karakter."}
	}
	return name, nil
}

func (s *Store) CreateFolder(kind, name string) (Folder, error) {
	if !ValidKind(kind) {
		return Folder{}, &ErrValidation{"Jenis aset tidak dikenal."}
	}
	name, err := cleanFolderName(name)
	if err != nil {
		return Folder{}, err
	}
	res, err := s.db.Exec(`INSERT INTO folders (kind, name) VALUES (?, ?)`, kind, name)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return Folder{}, &ErrValidation{fmt.Sprintf("Folder “%s” sudah ada.", name)}
		}
		return Folder{}, err
	}
	id, _ := res.LastInsertId()
	return Folder{ID: id, Kind: kind, Name: name}, nil
}

func (s *Store) RenameFolder(id int64, name string) error {
	name, err := cleanFolderName(name)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE folders SET name = ?, updated_at = ? WHERE id = ?`,
		name, s.now().Format(time.RFC3339), id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return &ErrValidation{fmt.Sprintf("Folder “%s” sudah ada.", name)}
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteFolder menghapus folder KOSONG saja. Folder berisi ditolak
// dengan pesan jelas (paritas panel acuan): keluarkan / pindahkan
// dulu file di dalamnya, file tidak ikut terhapus diam-diam dan
// tidak dipindah diam-diam.
func (s *Store) DeleteFolder(id int64) error {
	folder, err := s.GetFolder(id)
	if err != nil {
		return err
	}
	if folder.Count > 0 {
		return &ErrValidation{fmt.Sprintf(
			"Folder “%s” masih berisi %d file, jadi belum bisa dihapus. "+
				"Pindahkan atau hapus dulu file di dalamnya.",
			folder.Name, folder.Count)}
	}
	res, err := s.db.Exec(`DELETE FROM folders WHERE id = ?`, id)
	if err != nil {
		// FK RESTRICT: aset masuk di antara cek dan hapus.
		if strings.Contains(err.Error(), "FOREIGN KEY") {
			return &ErrValidation{"Folder baru saja terisi file, jadi belum bisa dihapus. " +
				"Pindahkan atau hapus dulu file di dalamnya."}
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- aksi massal (bulk) ----------

// BulkResult hasil aksi massal: yang berhasil + pesan yang gagal
// per file (mis. terkunci sedang dipakai), supaya user tahu persis
// mana yang tidak ikut terproses.
type BulkResult struct {
	Done   int
	Failed []string
}

const maxBulkIDs = 500

func cleanBulkIDs(ids []int64) ([]int64, error) {
	seen := map[int64]bool{}
	var out []int64
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil, &ErrValidation{"Pilih dulu file yang mau diproses."}
	}
	if len(out) > maxBulkIDs {
		return nil, &ErrValidation{fmt.Sprintf(
			"Terlalu banyak file dipilih (maksimal %d sekali jalan).", maxBulkIDs)}
	}
	return out, nil
}

// BulkDelete menghapus banyak aset; yang terkunci sedang dipakai
// dilewati dan dilaporkan, sisanya tetap terhapus.
func (s *Store) BulkDelete(ids []int64) (BulkResult, error) {
	ids, err := cleanBulkIDs(ids)
	if err != nil {
		return BulkResult{}, err
	}
	var res BulkResult
	for _, id := range ids {
		asset, err := s.GetAsset(id)
		if err != nil {
			res.Failed = append(res.Failed, fmt.Sprintf("File #%d tidak ditemukan.", id))
			continue
		}
		if err := s.DeleteAsset(id); err != nil {
			res.Failed = append(res.Failed,
				fmt.Sprintf("“%s”: %s", asset.Name, err.Error()))
			continue
		}
		res.Done++
	}
	return res, nil
}

// BulkMove memindah banyak aset ke satu folder (nil = tanpa
// folder / keluar folder). Folder tujuan harus sejenis dengan
// tiap aset; yang beda jenis atau TERKUNCI SEDANG DIPAKAI
// dilewati dan dilaporkan namanya, sisanya tetap pindah.
func (s *Store) BulkMove(ids []int64, folderID *int64) (BulkResult, error) {
	ids, err := cleanBulkIDs(ids)
	if err != nil {
		return BulkResult{}, err
	}
	var res BulkResult
	for _, id := range ids {
		asset, err := s.GetAsset(id)
		if err != nil {
			res.Failed = append(res.Failed, fmt.Sprintf("File #%d tidak ditemukan.", id))
			continue
		}
		if err := s.MoveAsset(id, folderID); err != nil {
			res.Failed = append(res.Failed,
				fmt.Sprintf("“%s”: %s", asset.Name, err.Error()))
			continue
		}
		res.Done++
	}
	return res, nil
}

// ---------- kesiapan ----------

// Readiness menilai kesiapan live video: H.264 + AAC + trek audio +
// keyframe maks 2 detik (toleransi kecil untuk fps 29,97). Alasan
// bahasa manusia spesifik per masalah.
func Readiness(info probe.MediaInfo) (bool, []string) {
	if info.Kind != KindVideo {
		return true, nil
	}
	var alasan []string
	if info.VideoCodec != "h264" {
		alasan = append(alasan, fmt.Sprintf(
			"Codec video %s, harus H.264 supaya bisa live tanpa encode ulang.", info.VideoCodec))
	}
	if info.AudioCodec == "" {
		alasan = append(alasan, "Tidak ada trek audio; live butuh suara.")
	} else if info.AudioCodec != "aac" {
		alasan = append(alasan, fmt.Sprintf(
			"Codec audio %s, harus AAC supaya bisa live tanpa encode ulang.", info.AudioCodec))
	}
	if info.HasGOP && info.GOPSeconds > 2.1 {
		alasan = append(alasan, fmt.Sprintf(
			"Keyframe tiap %.1f detik, harus maksimal 2 detik.", info.GOPSeconds))
	}
	return len(alasan) == 0, alasan
}

// ---------- pembersihan ----------

// Cleanup membuang sesi upload kedaluwarsa (+file parsialnya; sesi
// selesai yang kedaluwarsa hanya baris hasil complete-nya, asetnya
// tetap), file
// parsial yatim, dan file aset/thumbnail yatim yang sudah tua.
// Pemberitahuan lama dipangkas ke noticeKeep terbaru.
func (s *Store) Cleanup(now time.Time) error {
	now = now.UTC()
	rows, err := s.db.Query(
		`SELECT id FROM upload_sessions WHERE expires_at < ?`,
		now.Format(time.RFC3339))
	if err != nil {
		return err
	}
	var expired []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			expired = append(expired, id)
		}
	}
	rows.Close()
	for _, id := range expired {
		unlock := s.lockSession(id)
		// Cek ulang di bawah kunci: chunk yang baru masuk memperpanjang
		// expires_at, sesi itu tidak jadi dibuang.
		var expires string
		err := s.db.QueryRow(`SELECT expires_at FROM upload_sessions WHERE id = ?`, id).Scan(&expires)
		if err == nil && expires < now.Format(time.RFC3339) {
			if _, err := s.db.Exec(`DELETE FROM upload_sessions WHERE id = ?`, id); err == nil {
				_ = os.Remove(s.partPath(id))
			}
		}
		unlock()
	}

	// File parsial yatim (tanpa sesi) yang sudah tua.
	live := map[string]bool{}
	rows, err = s.db.Query(`SELECT id FROM upload_sessions`)
	if err == nil {
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err == nil {
				live[id+".part"] = true
			}
		}
		rows.Close()
	}
	s.sweepDir(filepath.Join(s.dataDir, "uploads"), live, now)

	// File aset + thumbnail yatim yang sudah tua.
	known := map[string]bool{}
	rows, err = s.db.Query(`SELECT path, thumbnail_path FROM assets`)
	if err == nil {
		for rows.Next() {
			var path, thumb string
			if err := rows.Scan(&path, &thumb); err == nil {
				known[filepath.Base(path)] = true
				if thumb != "" {
					known[filepath.Base(thumb)] = true
				}
			}
		}
		rows.Close()
	}
	for _, kind := range []string{KindVideo, KindAudio, KindGambar} {
		s.sweepDir(filepath.Join(s.dataDir, "assets", kind), known, now)
	}
	s.sweepDir(filepath.Join(s.dataDir, "thumbs"), known, now)

	_, err = s.db.Exec(
		`DELETE FROM asset_notices WHERE id NOT IN
		 (SELECT id FROM asset_notices ORDER BY id DESC LIMIT ?)`, noticeKeep)
	return err
}

// sweepDir menghapus file di dir yang namanya tidak dikenal dan
// umurnya melewati orphanMinAge.
func (s *Store) sweepDir(dir string, known map[string]bool, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || known[e.Name()] {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > orphanMinAge {
			if err := os.Remove(filepath.Join(dir, e.Name())); err == nil {
				log.Printf("aset: file yatim dibersihkan: %s", filepath.Join(dir, e.Name()))
			}
		}
	}
}

func (s *Store) partPath(sessionID string) string {
	return filepath.Join(s.dataDir, "uploads", sessionID+".part")
}

func (s *Store) lockSession(id string) func() {
	s.locksMu.Lock()
	mu, ok := s.locks[id]
	if !ok {
		mu = &sync.Mutex{}
		s.locks[id] = mu
	}
	s.locksMu.Unlock()
	mu.Lock()
	return mu.Unlock
}
