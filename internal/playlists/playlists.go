// Package playlists mengelola playlist video GoWanStream (desain §4):
// nama, mode urutan (urut/acak), loop on/off, dan item berurutan.
//
// Keputusan Task 5:
//   - Item hanya aset video; audio/gambar ditolak dengan pesan jelas
//     (muxing menyusul, desain §1).
//   - Item dobel BOLEH: video yang sama bisa masuk berkali-kali,
//     berguna untuk mengulang satu video di tengah playlist loop.
//     Tiap kemunculan adalah baris item sendiri dengan posisinya.
//   - Posisi selalu rapat 1..n sesudah tambah/hapus/geser/reorder,
//     dijaga dalam satu transaksi.
//   - Peringatan kompatibilitas (codec/resolusi/fps beda antar item,
//     item BELUM READY) hanya peringatan: simpan dan live tetap boleh
//     (desain §6, keputusan §12.7). Toleransi fps 1%: 29.97 vs 30 dan
//     23.976 vs 24 dianggap sama, 25 vs 30 diperingatkan.
package playlists

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Mode urutan lama di playlist (kolom warisan; mode putar kini milik
// stream/jadwal, lihat streams.play_mode).
const (
	ModeUrut = "urut"
	ModeAcak = "acak"
)

// Jenis koleksi (playlists.kind, migrasi 0005).
const (
	KindVideo     = "video"
	KindMuxing    = "muxing"
	KindJudul     = "judul"
	KindThumbnail = "thumbnail"
)

// Sisi item playlist_items.side.
const (
	SideVideo  = "video"
	SideAudio  = "audio"
	SideGambar = "gambar"
)

func ValidKind(kind string) bool {
	switch kind {
	case KindVideo, KindMuxing, KindJudul, KindThumbnail:
		return true
	}
	return false
}

// fpsTolerance selisih relatif fps yang masih dianggap sama (1%).
const fpsTolerance = 0.01

// Playlist satu playlist beserta item dan peringatannya.
type Playlist struct {
	ID            int64
	Name          string
	Kind          string // video | muxing | judul | thumbnail
	OrderMode     string // warisan, tidak lagi menentukan putar
	Loop          bool   // warisan, tidak lagi menentukan putar
	CreatedAt     string
	UpdatedAt     string
	Items         []Item // sisi video (video playlist / muxing)
	AudioItems    []Item // sisi audio (muxing)
	ImageItems    []Item // item gambar (thumbnail)
	Titles        []TitleItem
	TotalDuration float64 // detik, dari durasi item video yang diketahui
	Warnings      []string
	// Used true bila koleksi dirujuk stream (video/muxing) atau
	// jadwal (judul/thumbnail): hapus terkunci. UsedLabel menyebut
	// pemakainya. ActiveUsed true bila stream pemakai sedang aktif
	// (starting/live/retrying/stopping): edit ikut terkunci supaya
	// siaran berjalan tidak berubah; edit saat tidak live berlaku
	// run berikutnya (jadwal membaca isi terkini tiap start).
	Used       bool
	UsedLabel  string
	ActiveUsed bool
}

// TitleItem satu judul di Judul Playlist.
type TitleItem struct {
	ID          int64
	PlaylistID  int64
	Position    int
	Title       string
	Description string
	Tags        string // dipisah koma
}

// Item satu baris playlist_items + ringkasan asetnya.
type Item struct {
	ID              int64
	PlaylistID      int64
	AssetID         int64
	Position        int
	AssetName       string
	DurationSeconds *float64
	VideoCodec      string
	AudioCodec      string
	Width           *int64
	Height          *int64
	FPS             *float64
	ProbeStatus     string
	Readiness       string
	ReadinessReason string
	ThumbnailPath   string
	Side            string
	SizeBytes       int64
	Bitrate         *int64
	FolderID        *int64
	AssetKind       string
}

var ErrNotFound = errors.New("tidak ditemukan")

// ErrValidation pesan validasi siap tampil ke user.
type ErrValidation struct{ Message string }

func (e *ErrValidation) Error() string { return e.Message }

// ErrInUse playlist masih dipakai stream; pesan menyebut pemakainya.
type ErrInUse struct{ Message string }

func (e *ErrInUse) Error() string { return e.Message }

// Store pengelola playlist di atas database.
type Store struct {
	db *sql.DB
}

func NewStore(database *sql.DB) *Store { return &Store{db: database} }

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func cleanName(name string) (string, error) {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	name = strings.TrimSpace(name)
	if name == "" {
		return "", &ErrValidation{"Nama playlist tidak boleh kosong."}
	}
	if utf8.RuneCountInString(name) > 80 {
		return "", &ErrValidation{"Nama playlist maksimal 80 karakter."}
	}
	return name, nil
}

func cleanMode(mode string) (string, error) {
	if mode != ModeUrut && mode != ModeAcak {
		return "", &ErrValidation{"Mode urutan harus “urut” atau “acak”."}
	}
	return mode, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Create membuat playlist kosong.
func (s *Store) Create(name, mode string, loop bool) (Playlist, error) {
	name, err := cleanName(name)
	if err != nil {
		return Playlist{}, err
	}
	mode, err = cleanMode(mode)
	if err != nil {
		return Playlist{}, err
	}
	res, err := s.db.Exec(`INSERT INTO playlists (name, order_mode, loop)
		VALUES (?, ?, ?)`, name, mode, boolInt(loop))
	if err != nil {
		return Playlist{}, err
	}
	id, _ := res.LastInsertId()
	return s.Get(id)
}

// Update mengganti nama/mode/loop.
func (s *Store) Update(id int64, name, mode string, loop bool) error {
	if err := s.guardEdit(id); err != nil {
		return err
	}
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	mode, err = cleanMode(mode)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE playlists
		SET name = ?, order_mode = ?, loop = ?, updated_at = ?
		WHERE id = ?`, name, mode, boolInt(loop), now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete menghapus playlist + itemnya (cascade); aset tidak ikut
// terhapus. Ditolak menyebut nama stream bila dipakai stream.
func (s *Store) Delete(id int64) error {
	if _, err := s.Get(id); err != nil {
		return err
	}
	if msg, err := s.inUse(id); err != nil {
		return err
	} else if msg != "" {
		return &ErrInUse{msg}
	}
	_, err := s.db.Exec(`DELETE FROM playlists WHERE id = ?`, id)
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		// Pemakai muncul di antara cek dan hapus: FK pengaman terakhir.
		if msg, qerr := s.inUse(id); qerr == nil && msg != "" {
			return &ErrInUse{msg}
		}
		return &ErrInUse{"Playlist masih dipakai stream dan tidak bisa dihapus."}
	}
	return err
}

// inUse pesan pemakai koleksi (stream untuk video/muxing, jadwal
// untuk judul/thumbnail), "" bila bebas. Guard hapus di server,
// bukan hanya tombol nonaktif di UI.
func (s *Store) inUse(id int64) (string, error) {
	names := func(query string, args ...any) ([]string, error) {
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
			out = append(out, "“"+name+"”")
		}
		return out, rows.Err()
	}
	var parts []string
	streams, err := names(`SELECT name FROM streams
		WHERE playlist_id = ? OR yt_title_playlist_id = ?
		   OR yt_thumbnail_playlist_id = ? ORDER BY name`, id, id, id)
	if err != nil {
		return "", err
	}
	if len(streams) > 0 {
		parts = append(parts, "stream "+strings.Join(streams, ", "))
	}
	scheds, err := names(`SELECT DISTINCT st.name FROM schedules sc
		JOIN streams st ON st.id = sc.stream_id
		WHERE sc.title_playlist_id = ? OR sc.thumbnail_playlist_id = ?
		ORDER BY st.name`, id, id)
	if err != nil {
		return "", err
	}
	if len(scheds) > 0 {
		parts = append(parts, "jadwal stream "+strings.Join(scheds, ", "))
	}
	if len(parts) == 0 {
		return "", nil
	}
	return "Koleksi ini masih dipakai " + strings.Join(parts, " dan ") +
		". Lepaskan dulu dari sana sebelum menghapus.", nil
}

// activeUsed true bila stream pemakai koleksi sedang aktif.
func (s *Store) activeUsed(id int64) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM streams
		WHERE (playlist_id = ? OR yt_title_playlist_id = ?
		       OR yt_thumbnail_playlist_id = ?)
		  AND status IN ('starting','live','retrying','stopping')`,
		id, id, id).Scan(&n)
	return n > 0, err
}

// Get satu koleksi beserta item semua sisi + judul + peringatan +
// status dipakai.
func (s *Store) Get(id int64) (Playlist, error) {
	var p Playlist
	var loop int
	err := s.db.QueryRow(`SELECT id, name, kind, order_mode, loop, created_at, updated_at
		FROM playlists WHERE id = ?`, id).Scan(&p.ID, &p.Name, &p.Kind,
		&p.OrderMode, &loop, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Playlist{}, ErrNotFound
	}
	if err != nil {
		return Playlist{}, err
	}
	p.Loop = loop == 1
	items, err := s.items(id)
	if err != nil {
		return Playlist{}, err
	}
	for _, it := range items {
		switch it.Side {
		case SideAudio:
			p.AudioItems = append(p.AudioItems, it)
		case SideGambar:
			p.ImageItems = append(p.ImageItems, it)
		default:
			p.Items = append(p.Items, it)
		}
	}
	if p.Kind == KindJudul {
		titles, err := s.titles(id)
		if err != nil {
			return Playlist{}, err
		}
		p.Titles = titles
	}
	if msg, err := s.inUse(id); err != nil {
		return Playlist{}, err
	} else if msg != "" {
		p.Used = true
		p.UsedLabel = msg
	}
	active, err := s.activeUsed(id)
	if err != nil {
		return Playlist{}, err
	}
	p.ActiveUsed = active
	p.finish()
	return p, nil
}

func (s *Store) titles(playlistID int64) ([]TitleItem, error) {
	rows, err := s.db.Query(`SELECT id, playlist_id, position, title,
		description, tags FROM title_items WHERE playlist_id = ?
		ORDER BY position`, playlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TitleItem
	for rows.Next() {
		var t TitleItem
		if err := rows.Scan(&t.ID, &t.PlaylistID, &t.Position, &t.Title,
			&t.Description, &t.Tags); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// List semua koleksi (nama urut abjad) beserta isinya.
func (s *Store) List() ([]Playlist, error) { return s.listKind("") }

// ListKind koleksi satu jenis saja.
func (s *Store) ListKind(kind string) ([]Playlist, error) {
	if !ValidKind(kind) {
		return nil, &ErrValidation{"Jenis koleksi tidak dikenal."}
	}
	return s.listKind(kind)
}

func (s *Store) listKind(kind string) ([]Playlist, error) {
	query := `SELECT id FROM playlists`
	var args []any
	if kind != "" {
		query += ` WHERE kind = ?`
		args = append(args, kind)
	}
	query += ` ORDER BY name COLLATE NOCASE, id`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	out := make([]Playlist, 0, len(ids))
	for _, id := range ids {
		p, err := s.Get(id)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// Counts jumlah koleksi per jenis (pill tab Koleksi).
func (s *Store) Counts() (map[string]int, error) {
	out := map[string]int{KindVideo: 0, KindMuxing: 0, KindJudul: 0, KindThumbnail: 0}
	rows, err := s.db.Query(`SELECT kind, COUNT(*) FROM playlists GROUP BY kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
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

func (s *Store) items(playlistID int64) ([]Item, error) {
	rows, err := s.db.Query(`SELECT pi.id, pi.playlist_id, pi.asset_id,
			pi.position, a.name, a.duration_seconds, a.video_codec,
			a.audio_codec, a.width, a.height, a.fps, a.probe_status,
			a.readiness, a.readiness_reason, a.thumbnail_path,
			pi.side, a.size_bytes, a.bitrate, a.folder_id, a.kind
		FROM playlist_items pi JOIN assets a ON a.id = pi.asset_id
		WHERE pi.playlist_id = ? ORDER BY pi.side, pi.position`, playlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		var it Item
		var dur, fps sql.NullFloat64
		var w, h, bitrate, folderID sql.NullInt64
		if err := rows.Scan(&it.ID, &it.PlaylistID, &it.AssetID, &it.Position,
			&it.AssetName, &dur, &it.VideoCodec, &it.AudioCodec, &w, &h,
			&fps, &it.ProbeStatus, &it.Readiness, &it.ReadinessReason,
			&it.ThumbnailPath, &it.Side, &it.SizeBytes, &bitrate,
			&folderID, &it.AssetKind); err != nil {
			return nil, err
		}
		if dur.Valid {
			it.DurationSeconds = &dur.Float64
		}
		if w.Valid {
			it.Width = &w.Int64
		}
		if h.Valid {
			it.Height = &h.Int64
		}
		if fps.Valid {
			it.FPS = &fps.Float64
		}
		if bitrate.Valid {
			it.Bitrate = &bitrate.Int64
		}
		if folderID.Valid {
			it.FolderID = &folderID.Int64
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// finish menghitung durasi total + peringatan kompatibilitas.
func (p *Playlist) finish() {
	p.TotalDuration = 0
	for _, it := range p.Items {
		if it.DurationSeconds != nil {
			p.TotalDuration += *it.DurationSeconds
		}
	}
	if p.Kind == KindMuxing {
		p.Warnings = muxingWarnings(p.Items, p.AudioItems)
		return
	}
	p.Warnings = Warnings(p.Items)
}

// muxingWarnings peringatan kesiapan muxing. Audio asli video
// DIBUANG saat live muxing (suara dari sisi audio), jadi video
// bisu / codec audio video bukan AAC tidak diperingatkan, dan
// codec audio antar video tidak relevan. Codec beda antar audio
// sisi audio juga tidak diperingatkan: engine menormalisasi tiap
// file audio (decode per file + concat filter) sebelum encode AAC.
// Yang tetap diperingatkan: item masih diperiksa, alasan BELUM
// READY selain audio video (codec video/GOP), dan beda
// codec/resolusi/fps antar video (sisi video stream-copy concat).
func muxingWarnings(videos, audios []Item) []string {
	var out []string
	for _, it := range videos {
		switch {
		case it.ProbeStatus == "memproses":
			out = append(out, fmt.Sprintf(
				"“%s” masih diperiksa isinya (BELUM READY). Tunggu probe selesai sebelum live.",
				it.AssetName))
		case it.Readiness != "ready":
			if reason := stripAudioReadiness(it.ReadinessReason); reason != "" {
				out = append(out, fmt.Sprintf(
					"“%s” BELUM READY: %s Live tetap boleh, tapi bisa ditolak platform.",
					it.AssetName, reason))
			}
		}
	}
	for _, it := range audios {
		if it.ProbeStatus == "memproses" {
			out = append(out, fmt.Sprintf(
				"Audio “%s” masih diperiksa isinya. Tunggu probe selesai sebelum live.", it.AssetName))
		}
	}
	if len(videos) < 2 {
		return out
	}
	if vals := distinct(videos, func(it Item) string { return it.VideoCodec }); len(vals) > 1 {
		out = append(out, "Codec video antar item beda ("+strings.Join(vals, ", ")+
			"). Samakan codec semua video supaya sambungan antar video mulus.")
	}
	if vals := distinct(videos, func(it Item) string {
		if it.Width == nil || it.Height == nil {
			return ""
		}
		return fmt.Sprintf("%d×%d", *it.Width, *it.Height)
	}); len(vals) > 1 {
		out = append(out, "Resolusi antar item beda ("+strings.Join(vals, ", ")+
			"). Samakan resolusi semua video supaya sambungan antar video mulus.")
	}
	if clusters := fpsClusters(videos); len(clusters) > 1 {
		parts := make([]string, len(clusters))
		for i, fps := range clusters {
			parts[i] = formatFPS(fps) + " fps"
		}
		out = append(out, "FPS antar item beda ("+strings.Join(parts, ", ")+
			"). Samakan fps semua video supaya sambungan antar video mulus.")
	}
	return out
}

// stripAudioReadiness membuang kalimat alasan readiness yang soal
// trek/codec audio video (tidak relevan muxing: audio video
// dibuang). Alasan readiness digabung per kalimat oleh probe.
func stripAudioReadiness(reason string) string {
	var keep []string
	for _, sentence := range strings.Split(reason, ". ") {
		s := strings.TrimSpace(sentence)
		if s == "" {
			continue
		}
		lower := strings.ToLower(s)
		if strings.Contains(lower, "trek audio") ||
			strings.Contains(lower, "codec audio") {
			continue
		}
		keep = append(keep, s)
	}
	if len(keep) == 0 {
		return ""
	}
	out := strings.Join(keep, ". ")
	if !strings.HasSuffix(out, ".") {
		out += "."
	}
	return out
}

// Warnings peringatan kompatibilitas antar item. Kosong = seragam dan
// semua READY. Peringatan tidak menghalangi simpan/live.
func Warnings(items []Item) []string {
	var out []string
	if len(items) == 0 {
		return out
	}
	// Item BELUM READY / masih diperiksa.
	for _, it := range items {
		switch {
		case it.ProbeStatus == "memproses":
			out = append(out, fmt.Sprintf(
				"“%s” masih diperiksa isinya (BELUM READY). Tunggu probe selesai sebelum live.",
				it.AssetName))
		case it.Readiness != "ready":
			reason := it.ReadinessReason
			if reason == "" {
				reason = "alasan belum tercatat"
			}
			out = append(out, fmt.Sprintf(
				"“%s” BELUM READY: %s Live tetap boleh, tapi bisa ditolak platform.",
				it.AssetName, reason))
		}
	}
	if len(items) < 2 {
		return out
	}
	// Beda codec/resolusi/fps antar item: concat stream-copy butuh
	// format seragam, beda format bisa membuat live putus di sambungan.
	if vals := distinct(items, func(it Item) string { return it.VideoCodec }); len(vals) > 1 {
		out = append(out, "Codec video antar item beda ("+strings.Join(vals, ", ")+
			"). Samakan codec semua video supaya sambungan antar video mulus.")
	}
	if vals := distinct(items, func(it Item) string { return it.AudioCodec }); len(vals) > 1 {
		out = append(out, "Codec audio antar item beda ("+strings.Join(vals, ", ")+
			"). Samakan codec audio semua video supaya sambungan antar video mulus.")
	}
	if vals := distinct(items, func(it Item) string {
		if it.Width == nil || it.Height == nil {
			return ""
		}
		return fmt.Sprintf("%d×%d", *it.Width, *it.Height)
	}); len(vals) > 1 {
		out = append(out, "Resolusi antar item beda ("+strings.Join(vals, ", ")+
			"). Samakan resolusi semua video supaya sambungan antar video mulus.")
	}
	if clusters := fpsClusters(items); len(clusters) > 1 {
		parts := make([]string, len(clusters))
		for i, fps := range clusters {
			parts[i] = formatFPS(fps) + " fps"
		}
		out = append(out, "FPS antar item beda ("+strings.Join(parts, ", ")+
			"). Samakan fps semua video supaya sambungan antar video mulus.")
	}
	return out
}

// distinct nilai non-kosong unik terurut.
func distinct(items []Item, get func(Item) string) []string {
	seen := map[string]bool{}
	var out []string
	for _, it := range items {
		v := get(it)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// fpsClusters mengelompokkan fps yang selisih relatifnya <= toleransi
// (29.97~30 satu kelompok, 25 vs 30 beda kelompok). Mengembalikan
// wakil tiap kelompok terurut naik.
func fpsClusters(items []Item) []float64 {
	var vals []float64
	for _, it := range items {
		if it.FPS != nil && *it.FPS > 0 {
			vals = append(vals, *it.FPS)
		}
	}
	sort.Float64s(vals)
	var clusters []float64
	for _, v := range vals {
		if n := len(clusters); n > 0 {
			ref := clusters[n-1]
			if math.Abs(v-ref)/math.Max(v, ref) <= fpsTolerance {
				continue
			}
		}
		clusters = append(clusters, v)
	}
	return clusters
}

func formatFPS(fps float64) string {
	s := fmt.Sprintf("%.3f", fps)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s
}

// sideFor menentukan sisi item dari jenis koleksi + jenis aset.
// Validasi tipe per sisi di server: video hanya video, audio hanya
// audio, thumbnail hanya gambar, judul tidak menerima aset.
func sideFor(collKind, assetKind string) (string, bool) {
	switch collKind {
	case KindVideo:
		return SideVideo, assetKind == "video"
	case KindMuxing:
		if assetKind == "video" {
			return SideVideo, true
		}
		if assetKind == "audio" {
			return SideAudio, true
		}
	case KindThumbnail:
		return SideGambar, assetKind == "gambar"
	}
	return "", false
}

// AddItem menambahkan aset ke akhir sisi yang sesuai jenis koleksi.
// Item dobel boleh (jalur lama); modal Koleksi memakai SetItems.
func (s *Store) AddItem(playlistID, assetID int64) (Item, error) {
	if err := s.guardEdit(playlistID); err != nil {
		return Item{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Item{}, err
	}
	defer tx.Rollback()

	var collKind string
	err = tx.QueryRow(`SELECT kind FROM playlists WHERE id = ?`,
		playlistID).Scan(&collKind)
	if errors.Is(err, sql.ErrNoRows) {
		return Item{}, ErrNotFound
	}
	if err != nil {
		return Item{}, err
	}
	var kind, name, path string
	var size int64
	err = tx.QueryRow(`SELECT kind, name, path, size_bytes FROM assets WHERE id = ?`, assetID).
		Scan(&kind, &name, &path, &size)
	if errors.Is(err, sql.ErrNoRows) {
		return Item{}, &ErrValidation{"Aset yang dipilih tidak ditemukan. Muat ulang halaman lalu coba lagi."}
	}
	if err != nil {
		return Item{}, err
	}
	side, ok := sideFor(collKind, kind)
	if !ok {
		if collKind == KindVideo {
			return Item{}, &ErrValidation{fmt.Sprintf(
				"“%s” adalah aset %s. Video Playlist hanya bisa diisi video.",
				name, kind)}
		}
		return Item{}, &ErrValidation{fmt.Sprintf(
			"“%s” adalah aset %s dan tidak bisa masuk koleksi %s ini.",
			name, kind, collKind)}
	}
	if collKind == KindThumbnail {
		// Jalur lama ini wajib validasi batas API yang sama
		// seperti AddImages: gambar format tidak diterima
		// YouTube (mis. BMP) atau >50 MiB tidak boleh masuk grup
		// thumbnail lewat pintu mana pun.
		if err := CheckThumbnailAsset(name, path, size); err != nil {
			return Item{}, err
		}
	}
	var pos int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(position), 0) + 1
		FROM playlist_items WHERE playlist_id = ? AND side = ?`,
		playlistID, side).Scan(&pos); err != nil {
		return Item{}, err
	}
	res, err := tx.Exec(`INSERT INTO playlist_items (playlist_id, asset_id, side, position)
		VALUES (?, ?, ?, ?)`, playlistID, assetID, side, pos)
	if err != nil {
		return Item{}, err
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`,
		now(), playlistID); err != nil {
		return Item{}, err
	}
	if err := tx.Commit(); err != nil {
		return Item{}, err
	}
	id, _ := res.LastInsertId()
	return Item{ID: id, PlaylistID: playlistID, AssetID: assetID, Position: pos, Side: side}, nil
}

// RemoveItem menghapus satu item lalu merapatkan posisi 1..n.
func (s *Store) RemoveItem(playlistID, itemID int64) error {
	if err := s.guardEdit(playlistID); err != nil {
		return err
	}
	side, err := s.itemSide(playlistID, itemID)
	if err != nil {
		return err
	}
	return s.withSideItems(playlistID, side, func(tx *sql.Tx, ids []int64) ([]int64, error) {
		out := ids[:0:0]
		found := false
		for _, id := range ids {
			if id == itemID {
				found = true
				continue
			}
			out = append(out, id)
		}
		if !found {
			return nil, ErrNotFound
		}
		if _, err := tx.Exec(`DELETE FROM playlist_items
			WHERE id = ? AND playlist_id = ?`, itemID, playlistID); err != nil {
			return nil, err
		}
		return out, nil
	})
}

// MoveItem menggeser item satu langkah: dir -1 naik, +1 turun.
// Di ujung ditolak sopan (pesan validasi), urutan tidak berubah.
func (s *Store) MoveItem(playlistID, itemID int64, dir int) error {
	if dir != -1 && dir != 1 {
		return &ErrValidation{"Arah geser tidak valid."}
	}
	if err := s.guardEdit(playlistID); err != nil {
		return err
	}
	side, err := s.itemSide(playlistID, itemID)
	if err != nil {
		return err
	}
	return s.withSideItems(playlistID, side, func(tx *sql.Tx, ids []int64) ([]int64, error) {
		i := indexOf(ids, itemID)
		if i < 0 {
			return nil, ErrNotFound
		}
		j := i + dir
		if j < 0 {
			return nil, &ErrValidation{"Item sudah paling atas."}
		}
		if j >= len(ids) {
			return nil, &ErrValidation{"Item sudah paling bawah."}
		}
		ids[i], ids[j] = ids[j], ids[i]
		return ids, nil
	})
}

// Reorder memasang urutan penuh baru (drag JS). Daftar harus persis
// berisi semua item playlist ini, tanpa dobel/kurang/asing.
func (s *Store) Reorder(playlistID int64, orderedIDs []int64) error {
	if err := s.guardEdit(playlistID); err != nil {
		return err
	}
	return s.withSideItems(playlistID, SideVideo, func(tx *sql.Tx, ids []int64) ([]int64, error) {
		if len(orderedIDs) != len(ids) {
			return nil, &ErrValidation{"Urutan baru tidak lengkap. Muat ulang halaman lalu coba lagi."}
		}
		known := map[int64]bool{}
		for _, id := range ids {
			known[id] = true
		}
		seen := map[int64]bool{}
		for _, id := range orderedIDs {
			if !known[id] || seen[id] {
				return nil, &ErrValidation{"Urutan baru tidak cocok dengan isi playlist. Muat ulang halaman lalu coba lagi."}
			}
			seen[id] = true
		}
		return orderedIDs, nil
	})
}

func indexOf(ids []int64, want int64) int {
	for i, id := range ids {
		if id == want {
			return i
		}
	}
	return -1
}

func (s *Store) itemSide(playlistID, itemID int64) (string, error) {
	var side string
	err := s.db.QueryRow(`SELECT side FROM playlist_items
		WHERE id = ? AND playlist_id = ?`, itemID, playlistID).Scan(&side)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return side, err
}

// withSideItems menjalankan mutasi urutan satu sisi dalam satu transaksi: baca id
// item terurut, fn menentukan urutan akhir (dan boleh menghapus baris
// lewat tx), lalu posisi ditulis ulang rapat 1..n. Penulisan dua tahap
// (geser ke offset besar dulu) menghindari tabrakan UNIQUE
// (playlist_id, position) di tengah jalan.
func (s *Store) withSideItems(playlistID int64, side string,
	fn func(tx *sql.Tx, ids []int64) ([]int64, error)) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM playlists WHERE id = ?`,
		playlistID).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrNotFound
	}
	rows, err := tx.Query(`SELECT id FROM playlist_items
		WHERE playlist_id = ? AND side = ? ORDER BY position`, playlistID, side)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	final, err := fn(tx, ids)
	if err != nil {
		return err
	}
	const offset = 1_000_000
	if _, err := tx.Exec(`UPDATE playlist_items SET position = position + ?
		WHERE playlist_id = ? AND side = ?`, offset, playlistID, side); err != nil {
		return err
	}
	for i, id := range final {
		if _, err := tx.Exec(`UPDATE playlist_items SET position = ?
			WHERE id = ? AND playlist_id = ?`, i+1, id, playlistID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`,
		now(), playlistID); err != nil {
		return err
	}
	return tx.Commit()
}
