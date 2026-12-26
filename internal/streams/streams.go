// Package streams mengelola definisi stream GoWanStream (desain §4)
// dan riwayat run-nya: CRUD nama/sumber/tujuan, peringatan kesiapan
// sebelum live, dan daftar runs untuk halaman Riwayat.
//
// Keputusan Task 7:
//   - Sumber tepat satu: aset video tunggal ATAU playlist. Keduanya
//     terisi atau keduanya kosong ditolak; aset audio/gambar ditolak;
//     playlist kosong ditolak saat stream dibuat/diubah (playlist yang
//     belakangan dikosongkan ditolak engine saat start).
//   - Loop di stream hanya untuk sumber aset tunggal; sumber playlist
//     mengikuti loop playlist-nya sendiri.
//   - BELUM READY / item playlist tidak kompatibel BUKAN penolakan
//     simpan: Warnings() mengembalikan alasan spesifiknya dan halaman
//     Live mewajibkan konfirmasi eksplisit sebelum start/restart
//     (keputusan §12.7). Engine tetap menolak yang benar-benar tidak
//     bisa jalan (file hilang, playlist kosong, key rusak).
//   - Hapus stream: riwayat tetap terbaca. Nama stream disnapshot ke
//     runs.stream_name dan runs.stream_id ON DELETE SET NULL
//     (migrasi 0003). Stream yang masih punya jadwal tidak bisa
//     dihapus (jadwalnya dulu). Guard stream yang sedang aktif adalah
//     urusan pemanggil (engine Snapshot), karena status aktif yang
//     benar ada di supervisor, bukan kolom DB yang bisa basi.
package streams

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/awanservers/GoWanStream/internal/playlists"
)

// Mode putar stream/jadwal (paritas StreamHib): loop urut, loop
// acak, tanpa loop. Mode milik stream (jadwal boleh menimpa),
// bukan lagi milik playlist.
const (
	PlayLoopUrut  = "loop-urut"
	PlayLoopAcak  = "loop-acak"
	PlayTanpaLoop = "tanpa-loop"
)

func ValidPlayMode(mode string) bool {
	switch mode {
	case PlayLoopUrut, PlayLoopAcak, PlayTanpaLoop:
		return true
	}
	return false
}

// PlayModeLabel label tampil mode putar.
func PlayModeLabel(mode string) string {
	switch mode {
	case PlayLoopAcak:
		return "Loop/Acak"
	case PlayTanpaLoop:
		return "Tanpa Loop"
	default:
		return "Loop/Urut"
	}
}

// Stream satu definisi stream beserta label sumber/tujuannya.
type Stream struct {
	ID              int64
	Name            string
	AssetID         *int64 // tepat satu dari AssetID/PlaylistID terisi
	PlaylistID      *int64
	PlaylistKind    string // video | muxing bila sumber playlist
	DestinationID   int64
	Loop            bool // turunan PlayMode != tanpa-loop (kompatibilitas)
	PlayMode        string
	SourceLabel     string
	DestinationName string
}

var ErrNotFound = errors.New("tidak ditemukan")

// ErrValidation pesan validasi siap tampil ke user.
type ErrValidation struct{ Message string }

func (e *ErrValidation) Error() string { return e.Message }

// ErrInUse stream masih dipakai jadwal; pesan menyebut jumlahnya.
type ErrInUse struct{ Message string }

func (e *ErrInUse) Error() string { return e.Message }

// Store pengelola stream di atas database.
type Store struct {
	db        *sql.DB
	playlists *playlists.Store
}

func NewStore(database *sql.DB, pl *playlists.Store) *Store {
	return &Store{db: database, playlists: pl}
}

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
		return "", &ErrValidation{"Nama stream tidak boleh kosong."}
	}
	if utf8.RuneCountInString(name) > 80 {
		return "", &ErrValidation{"Nama stream maksimal 80 karakter."}
	}
	return name, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// validate memeriksa nama + sumber + tujuan. assetID/playlistID 0 =
// tidak dipilih. Mengembalikan nama bersih.
func (s *Store) validate(name string, assetID, playlistID, destinationID int64) (string, error) {
	name, err := cleanName(name)
	if err != nil {
		return "", err
	}
	switch {
	case assetID > 0 && playlistID > 0:
		return "", &ErrValidation{"Pilih satu sumber saja: video tunggal atau playlist, tidak keduanya."}
	case assetID <= 0 && playlistID <= 0:
		return "", &ErrValidation{"Pilih sumber dulu: satu video atau satu playlist."}
	}
	if assetID > 0 {
		var kind, assetName string
		err := s.db.QueryRow(`SELECT kind, name FROM assets WHERE id = ?`, assetID).
			Scan(&kind, &assetName)
		if errors.Is(err, sql.ErrNoRows) {
			return "", &ErrValidation{"Video yang dipilih tidak ditemukan. Muat ulang halaman lalu pilih lagi."}
		}
		if err != nil {
			return "", err
		}
		if kind != "video" {
			return "", &ErrValidation{fmt.Sprintf(
				"“%s” adalah aset %s, bukan video. Sumber live harus video.", assetName, kind)}
		}
	}
	if playlistID > 0 {
		pl, err := s.playlists.Get(playlistID)
		if errors.Is(err, playlists.ErrNotFound) {
			return "", &ErrValidation{"Playlist yang dipilih tidak ditemukan. Muat ulang halaman lalu pilih lagi."}
		}
		if err != nil {
			return "", err
		}
		if pl.Kind != playlists.KindVideo && pl.Kind != playlists.KindMuxing {
			return "", &ErrValidation{fmt.Sprintf(
				"“%s” adalah koleksi %s. Sumber live hanya bisa Video Playlist atau Muxing Playlist.", pl.Name, pl.Kind)}
		}
		if len(pl.Items) == 0 {
			return "", &ErrValidation{fmt.Sprintf(
				"Playlist “%s” masih kosong. Isi video dulu di Koleksi, baru buat stream-nya.", pl.Name)}
		}
		if pl.Kind == playlists.KindMuxing && len(pl.AudioItems) == 0 {
			return "", &ErrValidation{fmt.Sprintf(
				"Muxing Playlist “%s” belum punya audio. Isi sisi audionya dulu di Koleksi.", pl.Name)}
		}
	}
	if destinationID <= 0 {
		return "", &ErrValidation{"Pilih tujuan dulu. Belum ada tujuan? Tambahkan di bagian Tujuan di halaman ini."}
	}
	var destName string
	err = s.db.QueryRow(`SELECT name FROM destinations WHERE id = ?`, destinationID).
		Scan(&destName)
	if errors.Is(err, sql.ErrNoRows) {
		return "", &ErrValidation{"Tujuan yang dipilih tidak ditemukan. Muat ulang halaman lalu pilih lagi."}
	}
	if err != nil {
		return "", err
	}
	return name, nil
}

func nullID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

// Create membuat stream baru (loop lama dipetakan ke mode putar).
func (s *Store) Create(name string, assetID, playlistID, destinationID int64, loop bool) (Stream, error) {
	mode := PlayTanpaLoop
	if loop {
		mode = PlayLoopUrut
	}
	return s.CreateMode(name, assetID, playlistID, destinationID, mode)
}

// CreateMode membuat stream baru dengan mode putar eksplisit.
func (s *Store) CreateMode(name string, assetID, playlistID, destinationID int64, playMode string) (Stream, error) {
	if !ValidPlayMode(playMode) {
		return Stream{}, &ErrValidation{"Mode putar harus Loop/Urut, Loop/Acak, atau Tanpa Loop."}
	}
	name, err := s.validate(name, assetID, playlistID, destinationID)
	if err != nil {
		return Stream{}, err
	}
	res, err := s.db.Exec(`INSERT INTO streams
		(name, asset_id, playlist_id, destination_id, loop, play_mode)
		VALUES (?, ?, ?, ?, ?, ?)`,
		name, nullID(assetID), nullID(playlistID), destinationID,
		boolInt(playMode != PlayTanpaLoop), playMode)
	if err != nil {
		return Stream{}, err
	}
	id, _ := res.LastInsertId()
	return s.Get(id)
}

// Update mengubah definisi stream. Boleh saat stream sedang live:
// engine memakai snapshot konfigurasi start-nya, perubahan ini
// berlaku start/restart berikutnya (keputusan §12.6).
func (s *Store) Update(id int64, name string, assetID, playlistID, destinationID int64, loop bool) error {
	mode := PlayTanpaLoop
	if loop {
		mode = PlayLoopUrut
	}
	return s.UpdateMode(id, name, assetID, playlistID, destinationID, mode)
}

// UpdateMode mengubah stream termasuk mode putarnya.
func (s *Store) UpdateMode(id int64, name string, assetID, playlistID, destinationID int64, playMode string) error {
	if !ValidPlayMode(playMode) {
		return &ErrValidation{"Mode putar harus Loop/Urut, Loop/Acak, atau Tanpa Loop."}
	}
	name, err := s.validate(name, assetID, playlistID, destinationID)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE streams SET
		name = ?, asset_id = ?, playlist_id = ?, destination_id = ?,
		loop = ?, play_mode = ?, updated_at = ? WHERE id = ?`,
		name, nullID(assetID), nullID(playlistID), destinationID,
		boolInt(playMode != PlayTanpaLoop), playMode, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete menghapus definisi stream. Riwayat run-nya tetap ada
// (runs.stream_id jadi NULL, nama snapshot dipertahankan). Stream
// yang masih punya jadwal ditolak. Pemanggil wajib memastikan stream
// tidak sedang aktif lewat engine Snapshot sebelum memanggil ini.
func (s *Store) Delete(id int64) error {
	var schedules int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schedules WHERE stream_id = ?`,
		id).Scan(&schedules); err != nil {
		return err
	}
	if schedules > 0 {
		return &ErrInUse{fmt.Sprintf(
			"Stream ini masih punya %d jadwal. Hapus jadwalnya dulu di halaman Jadwal, baru stream bisa dihapus.", schedules)}
	}
	res, err := s.db.Exec(`DELETE FROM streams WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const streamCols = `s.id, s.name, s.asset_id, s.playlist_id,
	s.destination_id, s.loop, s.play_mode,
	COALESCE(a.name, ''), COALESCE(p.name, ''), COALESCE(p.kind, ''), COALESCE(d.name, '')`

const streamJoins = `FROM streams s
	LEFT JOIN assets a ON a.id = s.asset_id
	LEFT JOIN playlists p ON p.id = s.playlist_id
	LEFT JOIN destinations d ON d.id = s.destination_id`

func scanStream(row interface{ Scan(...any) error }) (Stream, error) {
	var st Stream
	var assetID, playlistID sql.NullInt64
	var loop int
	var assetName, playlistName string
	err := row.Scan(&st.ID, &st.Name, &assetID, &playlistID,
		&st.DestinationID, &loop, &st.PlayMode, &assetName, &playlistName,
		&st.PlaylistKind, &st.DestinationName)
	if err != nil {
		return Stream{}, err
	}
	st.Loop = loop == 1
	if assetID.Valid {
		st.AssetID = &assetID.Int64
		st.SourceLabel = fmt.Sprintf("Video “%s” · %s", assetName, PlayModeLabel(st.PlayMode))
	}
	if playlistID.Valid {
		st.PlaylistID = &playlistID.Int64
		kindLabel := "Video"
		if st.PlaylistKind == playlists.KindMuxing {
			kindLabel = "Muxing"
		}
		st.SourceLabel = fmt.Sprintf("Playlist “%s” (%s) · %s",
			playlistName, kindLabel, PlayModeLabel(st.PlayMode))
	}
	return st, nil
}

// Get satu stream beserta labelnya.
func (s *Store) Get(id int64) (Stream, error) {
	st, err := scanStream(s.db.QueryRow(
		`SELECT `+streamCols+` `+streamJoins+` WHERE s.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Stream{}, ErrNotFound
	}
	return st, err
}

// List semua stream urut nama.
func (s *Store) List() ([]Stream, error) {
	rows, err := s.db.Query(`SELECT ` + streamCols + ` ` + streamJoins +
		` ORDER BY s.name COLLATE NOCASE, s.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Stream
	for rows.Next() {
		st, err := scanStream(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// Warnings alasan spesifik kenapa live stream ini berisiko: sumber
// BELUM READY / masih memproses, atau item playlist tidak kompatibel
// (codec/resolusi/fps beda, item BELUM READY). Kosong = siap live
// tanpa konfirmasi ekstra. Peringatan tidak menghalangi live, tapi
// halaman Live mewajibkan konfirmasi eksplisit bila daftar ini tidak
// kosong (keputusan §12.7).
func (s *Store) Warnings(id int64) ([]string, error) {
	st, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if st.PlaylistID != nil {
		pl, err := s.playlists.Get(*st.PlaylistID)
		if errors.Is(err, playlists.ErrNotFound) {
			return []string{"Playlist sumber stream tidak ditemukan. Pilih playlist lain sebelum live."}, nil
		}
		if err != nil {
			return nil, err
		}
		if len(pl.Items) == 0 {
			return []string{fmt.Sprintf(
				"Playlist “%s” sekarang kosong. Isi video dulu sebelum live.", pl.Name)}, nil
		}
		if pl.Kind == playlists.KindMuxing && len(pl.AudioItems) == 0 {
			return []string{fmt.Sprintf(
				"Muxing Playlist “%s” belum punya audio. Isi sisi audionya dulu sebelum live.", pl.Name)}, nil
		}
		return pl.Warnings, nil
	}
	var name, probeStatus, readiness, reason string
	err = s.db.QueryRow(`SELECT name, probe_status, readiness, readiness_reason
		FROM assets WHERE id = ?`, *st.AssetID).
		Scan(&name, &probeStatus, &readiness, &reason)
	if errors.Is(err, sql.ErrNoRows) {
		return []string{"Video sumber stream tidak ditemukan. Pilih video lain sebelum live."}, nil
	}
	if err != nil {
		return nil, err
	}
	switch {
	case probeStatus == "memproses":
		return []string{fmt.Sprintf(
			"“%s” masih diperiksa isinya (BELUM READY). Tunggu probe selesai sebelum live.", name)}, nil
	case readiness != "ready":
		if reason == "" {
			reason = "alasan belum tercatat"
		}
		return []string{fmt.Sprintf(
			"“%s” BELUM READY: %s Live tetap boleh, tapi bisa ditolak platform.", name, reason)}, nil
	}
	return nil, nil
}

// Run satu baris riwayat live. Result kosong = masih berjalan.
type Run struct {
	ID         int64
	StreamID   *int64 // nil = stream sudah dihapus
	StreamName string // nama saat run dibuat (snapshot)
	ScheduleID *int64
	Owner      string // manual | jadwal
	StartedAt  string // RFC3339 UTC
	FinishedAt string // RFC3339 UTC, kosong bila berjalan
	Result     string // selesai | dihentikan | gagal | dilewati | "" berjalan
	Reason     string // alasan ringkas tanpa stream key
	Warning    string // peringatan kesiapan saat run dimulai (jadwal tanpa konfirmasi manual)
}

// Runs riwayat terbaru dulu, sebanyak limit mulai dari offset, plus
// total baris untuk pagination.
func (s *Store) Runs(limit, offset int) ([]Run, int, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM runs`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(`SELECT r.id, r.stream_id,
		CASE WHEN r.stream_name <> '' THEN r.stream_name
		     ELSE COALESCE(s.name, '') END,
		r.schedule_id, r.owner, r.started_at,
		COALESCE(r.finished_at, ''), COALESCE(r.result, ''),
		r.error_message, r.warning
		FROM runs r LEFT JOIN streams s ON s.id = r.stream_id
		ORDER BY r.started_at DESC, r.id DESC
		LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		var run Run
		var streamID, scheduleID sql.NullInt64
		if err := rows.Scan(&run.ID, &streamID, &run.StreamName,
			&scheduleID, &run.Owner, &run.StartedAt, &run.FinishedAt,
			&run.Result, &run.Reason, &run.Warning); err != nil {
			return nil, 0, err
		}
		if streamID.Valid {
			run.StreamID = &streamID.Int64
		}
		if scheduleID.Valid {
			run.ScheduleID = &scheduleID.Int64
		}
		out = append(out, run)
	}
	return out, total, rows.Err()
}

// RecentFailures kegagalan dan jadwal dilewati dalam jendela
// [since, until] (untuk lonceng notifikasi, desain §8): daftar
// gagal terbaru (maks limit) beserta total gagalnya — total
// inilah angka badge lonceng — dan daftar dilewati terbaru (maks
// limit) yang tampil di dropdown tanpa ikut berbadge. Batas waktu
// memakai finished_at: run gagal dihitung saat gagalnya, run
// dilewati finished_at = jam terjadwalnya. finished_at sesudah
// until (jam server mundur) diabaikan, bukan dihitung gagal
// "24 jam terakhir" selamanya. Run yang masih berjalan tidak
// termasuk.
func (s *Store) RecentFailures(since, until time.Time, limit int) (
	gagal []Run, gagalTotal int, dilewati []Run, err error) {
	if limit <= 0 {
		limit = 5
	}
	sinceStr := since.UTC().Format(time.RFC3339)
	untilStr := until.UTC().Format(time.RFC3339)
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM runs
		WHERE result = 'gagal' AND finished_at >= ?
			AND finished_at <= ?`,
		sinceStr, untilStr).Scan(&gagalTotal); err != nil {
		return nil, 0, nil, err
	}
	gagal, err = s.runsByResultSince("gagal", sinceStr, untilStr, limit)
	if err != nil {
		return nil, 0, nil, err
	}
	dilewati, err = s.runsByResultSince("dilewati", sinceStr, untilStr, limit)
	if err != nil {
		return nil, 0, nil, err
	}
	return gagal, gagalTotal, dilewati, nil
}

func (s *Store) runsByResultSince(result, sinceStr, untilStr string,
	limit int) ([]Run, error) {
	rows, err := s.db.Query(`SELECT r.id, r.stream_id,
		CASE WHEN r.stream_name <> '' THEN r.stream_name
		     ELSE COALESCE(s.name, '') END,
		r.schedule_id, r.owner, r.started_at,
		COALESCE(r.finished_at, ''), COALESCE(r.result, ''),
		r.error_message, r.warning
		FROM runs r LEFT JOIN streams s ON s.id = r.stream_id
		WHERE r.result = ? AND r.finished_at >= ?
			AND r.finished_at <= ?
		ORDER BY r.finished_at DESC, r.id DESC
		LIMIT ?`, result, sinceStr, untilStr, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		var run Run
		var streamID, scheduleID sql.NullInt64
		if err := rows.Scan(&run.ID, &streamID, &run.StreamName,
			&scheduleID, &run.Owner, &run.StartedAt, &run.FinishedAt,
			&run.Result, &run.Reason, &run.Warning); err != nil {
			return nil, err
		}
		if streamID.Valid {
			run.StreamID = &streamID.Int64
		}
		if scheduleID.Valid {
			run.ScheduleID = &scheduleID.Int64
		}
		out = append(out, run)
	}
	return out, rows.Err()
}
