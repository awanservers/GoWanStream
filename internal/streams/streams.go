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

// Mode putar stream/jadwal (paritas panel acuan): loop urut, loop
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
	// ManualVideoIDs sumber Manual Video berurutan (stream_videos);
	// terisi = sumber manual, AssetID adalah video pertamanya.
	ManualVideoIDs []int64
	FolderID       int64 // 0 = di luar folder live
	// Platform/KeyMasked tujuan untuk badge kartu (key tidak pernah
	// polos, hanya ••••+4 dari destinations).
	Platform  string
	KeyMasked string
	CreatedAt string
	// StopAt waktu stop yang diubah user untuk run berjalan
	// (RFC3339 UTC, kosong = tidak ada); StopRunID run pemiliknya.
	StopAt    string
	StopRunID int64
	// YouTube konfigurasi siaran YouTube otomatis sesi ini (fase
	// streaming tahap 2); Enabled=false = perilaku tahap 1 persis.
	YouTube YouTubeConfig
	// YouTubeChannelName nama channel tertaut untuk badge kartu.
	YouTubeChannelName string
}

// YouTubeConfig konfigurasi buat siaran YouTube otomatis per sesi.
// Judul/deskripsi/tag manual adalah isian utama; grup Judul yang
// dipilih menimpanya per run lewat rotasi (item kosong jatuh ke
// isian manual). ThumbnailAssetID file gambar aset; grup Thumbnail
// menimpanya per run lewat rotasi. AIDisclosure "" = tidak diatur
// (field API tidak dikirim), "ya"/"tidak" = containsSyntheticMedia.
// MadeForKids nil = tidak diatur.
type YouTubeConfig struct {
	Enabled             bool
	ChannelID           int64 // id baris youtube_channels
	Title               string
	Description         string
	CategoryID          string
	Privacy             string // public | unlisted | private
	Tags                string // pisah koma
	ThumbnailAssetID    int64
	TitlePlaylistID     int64
	ThumbnailPlaylistID int64
	AIDisclosure        string
	MadeForKids         *bool
	AdsEnabled          bool
	AdsIntervalMinutes  int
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
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE streams SET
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
	// Sumber diganti lewat form biasa: pilihan Manual Video lama
	// tidak berlaku lagi.
	if _, err := tx.Exec(`DELETE FROM stream_videos WHERE stream_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateKeepSource mengubah nama, tujuan, dan mode putar saja;
// sumbernya (video tunggal, Manual Video berurutan, atau
// playlist) tidak disentuh sama sekali. Edit jadwal memakai ini
// supaya sumber Manual Video/video tunggal tidak dipaksa jadi
// playlist dan stream_videos tidak terhapus.
func (s *Store) UpdateKeepSource(id int64, name string,
	destinationID int64, playMode string) error {
	if !ValidPlayMode(playMode) {
		return &ErrValidation{"Mode putar harus Loop/Urut, Loop/Acak, atau Tanpa Loop."}
	}
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	var destCount int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM destinations WHERE id = ?`,
		destinationID).Scan(&destCount); err != nil {
		return err
	}
	if destCount == 0 {
		return &ErrValidation{"Tujuan yang dipilih tidak ditemukan. Muat ulang halaman lalu pilih lagi."}
	}
	res, err := s.db.Exec(`UPDATE streams SET
		name = ?, destination_id = ?, loop = ?, play_mode = ?,
		updated_at = ? WHERE id = ?`,
		name, destinationID, boolInt(playMode != PlayTanpaLoop),
		playMode, now(), id)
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
	COALESCE(a.name, ''), COALESCE(p.name, ''), COALESCE(p.kind, ''),
	COALESCE(d.name, ''), COALESCE(d.platform, 'custom'),
	s.folder_id, s.created_at, s.stop_at, s.stop_run_id,
	s.yt_enabled, s.yt_channel_id, s.yt_title, s.yt_description,
	s.yt_category_id, s.yt_privacy, s.yt_tags, s.yt_thumbnail_asset_id,
	s.yt_title_playlist_id, s.yt_thumbnail_playlist_id,
	s.yt_ai_disclosure, s.yt_made_for_kids, s.yt_ads_enabled,
	s.yt_ads_interval_minutes, COALESCE(yc.title, '')`

const streamJoins = `FROM streams s
	LEFT JOIN assets a ON a.id = s.asset_id
	LEFT JOIN playlists p ON p.id = s.playlist_id
	LEFT JOIN destinations d ON d.id = s.destination_id
	LEFT JOIN youtube_channels yc ON yc.id = s.yt_channel_id`

func scanStream(row interface{ Scan(...any) error }) (Stream, error) {
	var st Stream
	var assetID, playlistID, folderID, stopRunID sql.NullInt64
	var stopAt sql.NullString
	var loop int
	var assetName, playlistName string
	var ytEnabled, ytAds int
	var ytChannel, ytThumbAsset, ytTitlePL, ytThumbPL, ytKids sql.NullInt64
	err := row.Scan(&st.ID, &st.Name, &assetID, &playlistID,
		&st.DestinationID, &loop, &st.PlayMode, &assetName, &playlistName,
		&st.PlaylistKind, &st.DestinationName, &st.Platform,
		&folderID, &st.CreatedAt, &stopAt, &stopRunID,
		&ytEnabled, &ytChannel, &st.YouTube.Title, &st.YouTube.Description,
		&st.YouTube.CategoryID, &st.YouTube.Privacy, &st.YouTube.Tags,
		&ytThumbAsset, &ytTitlePL, &ytThumbPL,
		&st.YouTube.AIDisclosure, &ytKids, &ytAds,
		&st.YouTube.AdsIntervalMinutes, &st.YouTubeChannelName)
	st.YouTube.Enabled = ytEnabled == 1
	st.YouTube.ChannelID = ytChannel.Int64
	st.YouTube.ThumbnailAssetID = ytThumbAsset.Int64
	st.YouTube.TitlePlaylistID = ytTitlePL.Int64
	st.YouTube.ThumbnailPlaylistID = ytThumbPL.Int64
	st.YouTube.AdsEnabled = ytAds == 1
	if ytKids.Valid {
		kids := ytKids.Int64 == 1
		st.YouTube.MadeForKids = &kids
	}
	if err != nil {
		return Stream{}, err
	}
	st.Loop = loop == 1
	if folderID.Valid {
		st.FolderID = folderID.Int64
	}
	if stopAt.Valid {
		st.StopAt = stopAt.String
	}
	if stopRunID.Valid {
		st.StopRunID = stopRunID.Int64
	}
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

// fillManual mengisi ManualVideoIDs + label sumber manual untuk
// stream-stream ini (satu query untuk semua).
func (s *Store) fillManual(list []Stream) error {
	if len(list) == 0 {
		return nil
	}
	rows, err := s.db.Query(`SELECT stream_id, asset_id FROM stream_videos
		ORDER BY stream_id, position`)
	if err != nil {
		return err
	}
	defer rows.Close()
	byStream := map[int64][]int64{}
	for rows.Next() {
		var streamID, assetID int64
		if err := rows.Scan(&streamID, &assetID); err != nil {
			return err
		}
		byStream[streamID] = append(byStream[streamID], assetID)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range list {
		if ids := byStream[list[i].ID]; len(ids) > 0 {
			list[i].ManualVideoIDs = ids
			list[i].SourceLabel = fmt.Sprintf("Manual Video · %d video · %s",
				len(ids), PlayModeLabel(list[i].PlayMode))
		}
	}
	return nil
}

// Get satu stream beserta labelnya.
func (s *Store) Get(id int64) (Stream, error) {
	st, err := scanStream(s.db.QueryRow(
		`SELECT `+streamCols+` `+streamJoins+` WHERE s.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Stream{}, ErrNotFound
	}
	if err != nil {
		return Stream{}, err
	}
	list := []Stream{st}
	if err := s.fillManual(list); err != nil {
		return Stream{}, err
	}
	return list[0], nil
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.fillManual(out); err != nil {
		return nil, err
	}
	return out, nil
}

// validateManualVideos memeriksa pilihan Manual Video: minimal
// satu, semua aset video yang ada. Urutan + dobel dipertahankan
// apa adanya (panel urutan mengikuti centang user).
func (s *Store) validateManualVideos(videoIDs []int64) error {
	if len(videoIDs) == 0 {
		return &ErrValidation{"Pilih minimal satu video untuk sumber Manual Video."}
	}
	if len(videoIDs) > 500 {
		return &ErrValidation{"Manual Video maksimal 500 video dalam satu sesi."}
	}
	for _, id := range videoIDs {
		var kind, name string
		err := s.db.QueryRow(`SELECT kind, name FROM assets WHERE id = ?`, id).
			Scan(&kind, &name)
		if errors.Is(err, sql.ErrNoRows) {
			return &ErrValidation{"Video yang dipilih tidak ditemukan. Muat ulang halaman lalu pilih lagi."}
		}
		if err != nil {
			return err
		}
		if kind != "video" {
			return &ErrValidation{fmt.Sprintf(
				"“%s” adalah aset %s, bukan video. Manual Video hanya bisa berisi video.", name, kind)}
		}
	}
	return nil
}

func (s *Store) setManualVideosTx(tx *sql.Tx, streamID int64, videoIDs []int64) error {
	if _, err := tx.Exec(`DELETE FROM stream_videos WHERE stream_id = ?`, streamID); err != nil {
		return err
	}
	for i, id := range videoIDs {
		if _, err := tx.Exec(`INSERT INTO stream_videos
			(stream_id, asset_id, position) VALUES (?, ?, ?)`,
			streamID, id, i+1); err != nil {
			return err
		}
	}
	return nil
}

// CreateManual membuat stream sumber Manual Video (satu atau
// banyak video berurutan). asset_id diisi video pertama demi CHECK
// sumber lama; urutan penuhnya di stream_videos.
func (s *Store) CreateManual(name string, videoIDs []int64, destinationID int64, playMode string) (Stream, error) {
	if !ValidPlayMode(playMode) {
		return Stream{}, &ErrValidation{"Mode putar harus Loop/Urut, Loop/Acak, atau Tanpa Loop."}
	}
	if err := s.validateManualVideos(videoIDs); err != nil {
		return Stream{}, err
	}
	name, err := s.validate(name, videoIDs[0], 0, destinationID)
	if err != nil {
		return Stream{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Stream{}, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO streams
		(name, asset_id, playlist_id, destination_id, loop, play_mode)
		VALUES (?, ?, NULL, ?, ?, ?)`,
		name, videoIDs[0], destinationID,
		boolInt(playMode != PlayTanpaLoop), playMode)
	if err != nil {
		return Stream{}, err
	}
	id, _ := res.LastInsertId()
	if err := s.setManualVideosTx(tx, id, videoIDs); err != nil {
		return Stream{}, err
	}
	if err := tx.Commit(); err != nil {
		return Stream{}, err
	}
	return s.Get(id)
}

// UpdateManual mengubah stream menjadi sumber Manual Video
// berurutan. Berlaku start berikutnya bila sedang live (§12.6).
func (s *Store) UpdateManual(id int64, name string, videoIDs []int64, destinationID int64, playMode string) error {
	if !ValidPlayMode(playMode) {
		return &ErrValidation{"Mode putar harus Loop/Urut, Loop/Acak, atau Tanpa Loop."}
	}
	if err := s.validateManualVideos(videoIDs); err != nil {
		return err
	}
	name, err := s.validate(name, videoIDs[0], 0, destinationID)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE streams SET
		name = ?, asset_id = ?, playlist_id = NULL, destination_id = ?,
		loop = ?, play_mode = ?, updated_at = ? WHERE id = ?`,
		name, videoIDs[0], destinationID,
		boolInt(playMode != PlayTanpaLoop), playMode, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := s.setManualVideosTx(tx, id, videoIDs); err != nil {
		return err
	}
	return tx.Commit()
}

// CloneForSchedule menyalin definisi stream (nama baru) untuk
// slot/duplikat jadwal: sumber, mode, tujuan, dan video manual
// sama, tapi barisnya sendiri supaya edit satu slot tidak mengubah
// slot lain. Folder tidak ikut (jadwalnya yang diatur foldernya).
func (s *Store) CloneForSchedule(id int64, name string) (Stream, error) {
	src, err := s.Get(id)
	if err != nil {
		return Stream{}, err
	}
	var clone Stream
	if len(src.ManualVideoIDs) > 0 {
		clone, err = s.CreateManual(name, src.ManualVideoIDs, src.DestinationID, src.PlayMode)
	} else {
		var assetID, playlistID int64
		if src.AssetID != nil {
			assetID = *src.AssetID
		}
		if src.PlaylistID != nil {
			playlistID = *src.PlaylistID
		}
		clone, err = s.CreateMode(name, assetID, playlistID, src.DestinationID, src.PlayMode)
	}
	if err != nil {
		return Stream{}, err
	}
	// Konfigurasi YouTube API ikut tersalin: slot/duplikat jadwal
	// tidak diam-diam kembali ke stream key manual.
	if src.YouTube.Enabled || src.YouTube.ChannelID > 0 {
		if err := s.SetYouTubeConfig(clone.ID, src.YouTube); err != nil {
			_ = s.Delete(clone.ID)
			return Stream{}, err
		}
		return s.Get(clone.ID)
	}
	return clone, nil
}

// SetStopAt mencatat waktu stop yang diubah user untuk run persis
// runID (Ubah Stop). Scheduler menghentikan run itu saat waktunya
// tiba; run baru membersihkan penanda ini saat start.
func (s *Store) SetStopAt(id, runID int64, stopAt time.Time) error {
	res, err := s.db.Exec(`UPDATE streams SET stop_at = ?, stop_run_id = ?,
		updated_at = ? WHERE id = ?`,
		stopAt.UTC().Format(time.RFC3339), runID, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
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
	if len(st.ManualVideoIDs) > 0 {
		// Manual Video multi: peringatan kompatibilitas yang sama
		// dengan Video Playlist (concat stream-copy).
		var items []playlists.Item
		for i, assetID := range st.ManualVideoIDs {
			var it playlists.Item
			it.AssetID = assetID
			it.Position = i + 1
			var dur, fps sql.NullFloat64
			var width, height sql.NullInt64
			err := s.db.QueryRow(`SELECT name, duration_seconds,
				video_codec, audio_codec, width, height, fps,
				probe_status, readiness, readiness_reason
				FROM assets WHERE id = ?`, assetID).
				Scan(&it.AssetName, &dur, &it.VideoCodec, &it.AudioCodec,
					&width, &height, &fps, &it.ProbeStatus,
					&it.Readiness, &it.ReadinessReason)
			if errors.Is(err, sql.ErrNoRows) {
				return []string{"Video Manual Video tidak ditemukan. Pilih video lain sebelum live."}, nil
			}
			if err != nil {
				return nil, err
			}
			if dur.Valid {
				it.DurationSeconds = &dur.Float64
			}
			if width.Valid {
				it.Width = &width.Int64
			}
			if height.Valid {
				it.Height = &height.Int64
			}
			if fps.Valid {
				it.FPS = &fps.Float64
			}
			items = append(items, it)
		}
		return playlists.Warnings(items), nil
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
	FolderID   int64  // 0 = di luar folder live
	// Snapshot badge kartu saat run dibuat (migrasi 0008); kosong
	// untuk run lama yang stream-nya sudah terhapus.
	Platform    string
	PlayMode    string
	SourceLabel string
	// Snapshot YouTube API run (migrasi 0010): badge + tautan video
	// riwayat. Kosong untuk run manual platform.
	YouTubeVideoID     string
	YouTubeChannelName string
}

const runCols = `r.id, r.stream_id,
	CASE WHEN r.stream_name <> '' THEN r.stream_name
	     ELSE COALESCE(s.name, '') END,
	r.schedule_id, r.owner, r.started_at,
	COALESCE(r.finished_at, ''), COALESCE(r.result, ''),
	r.error_message, r.warning, r.folder_id,
	r.platform, r.play_mode, r.source_label,
	r.yt_video_id, r.yt_channel_name`

func scanRun(row interface{ Scan(...any) error }) (Run, error) {
	var run Run
	var streamID, scheduleID, folderID sql.NullInt64
	err := row.Scan(&run.ID, &streamID, &run.StreamName,
		&scheduleID, &run.Owner, &run.StartedAt, &run.FinishedAt,
		&run.Result, &run.Reason, &run.Warning, &folderID,
		&run.Platform, &run.PlayMode, &run.SourceLabel,
		&run.YouTubeVideoID, &run.YouTubeChannelName)
	if err != nil {
		return Run{}, err
	}
	if streamID.Valid {
		run.StreamID = &streamID.Int64
	}
	if scheduleID.Valid {
		run.ScheduleID = &scheduleID.Int64
	}
	if folderID.Valid {
		run.FolderID = folderID.Int64
	}
	return run, nil
}

// RunsQuery filter riwayat tab Live: cari nama, mode putar,
// folder live, urutan. FolderID -1 = semua, 0 = luar folder.
type RunsQuery struct {
	Search   string
	PlayMode string
	FolderID int64
	Sort     string // terbaru | terlama | nama-az | nama-za
	Limit    int
	Offset   int
}

func runSortClause(sort string) string {
	switch sort {
	case "terlama":
		return `r.started_at ASC, r.id ASC`
	case "nama-az":
		return `r.stream_name COLLATE NOCASE ASC, r.started_at DESC, r.id DESC`
	case "nama-za":
		return `r.stream_name COLLATE NOCASE DESC, r.started_at DESC, r.id DESC`
	default:
		return `r.started_at DESC, r.id DESC`
	}
}

// RunsFiltered riwayat sesuai filter + total baris hasil filter.
func (s *Store) RunsFiltered(q RunsQuery) ([]Run, int, error) {
	if q.Limit <= 0 {
		q.Limit = 50
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	where := ` WHERE 1 = 1`
	var args []any
	if strings.TrimSpace(q.Search) != "" {
		where += ` AND r.stream_name LIKE ? ESCAPE '\'`
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).
			Replace(strings.TrimSpace(q.Search))
		args = append(args, "%"+esc+"%")
	}
	if ValidPlayMode(q.PlayMode) {
		where += ` AND r.play_mode = ?`
		args = append(args, q.PlayMode)
	}
	if q.FolderID > 0 {
		where += ` AND r.folder_id = ?`
		args = append(args, q.FolderID)
	} else if q.FolderID == 0 {
		// 0 di RunsQuery berarti semua (nilai nol struct); filter
		// luar-folder tidak dipakai UI folder live.
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM runs r`+where, args...).
		Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(`SELECT `+runCols+`
		FROM runs r LEFT JOIN streams s ON s.id = r.stream_id`+where+`
		ORDER BY `+runSortClause(q.Sort)+` LIMIT ? OFFSET ?`,
		append(args, q.Limit, q.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, run)
	}
	return out, total, rows.Err()
}

// Runs riwayat terbaru dulu, sebanyak limit mulai dari offset, plus
// total baris untuk pagination.
func (s *Store) Runs(limit, offset int) ([]Run, int, error) {
	return s.RunsFiltered(RunsQuery{Limit: limit, Offset: offset})
}

// GetRun satu baris riwayat.
func (s *Store) GetRun(id int64) (Run, error) {
	run, err := scanRun(s.db.QueryRow(`SELECT `+runCols+`
		FROM runs r LEFT JOIN streams s ON s.id = r.stream_id
		WHERE r.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, ErrNotFound
	}
	return run, err
}

// DeleteRun menghapus satu baris riwayat selesai. Run yang masih
// berjalan tidak bisa dihapus (stop dulu sesinya).
func (s *Store) DeleteRun(id int64) error {
	run, err := s.GetRun(id)
	if err != nil {
		return err
	}
	if run.Result == "" {
		return &ErrValidation{"Riwayat yang masih berjalan tidak bisa dihapus. Stop dulu sesinya di tab Sesi Aktif."}
	}
	// Penanda jendela jadwal yang menunjuk run ini dilepas dulu
	// (window_run_id FK), riwayatnya sendiri yang dihapus user.
	if _, err := s.db.Exec(`UPDATE schedules SET window_run_id = NULL
		WHERE window_run_id = ?`, id); err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM runs WHERE id = ?`, id)
	return err
}

// CountRuns total baris riwayat (statistik tab Live).
func (s *Store) CountRuns() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM runs`).Scan(&n)
	return n, err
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
	rows, err := s.db.Query(`SELECT `+runCols+`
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
		run, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

// ---------- konfigurasi YouTube API per sesi ----------

// SetYouTubeConfig menyimpan konfigurasi siaran YouTube otomatis
// sesi. Enabled=false mematikan API (isian lain tetap tersimpan
// supaya menyalakan lagi tidak mengisi ulang). Validasi server-side
// penuh: channel ada, judul/deskripsi/tag dalam batas API, grup
// judul/thumbnail jenisnya benar dan tidak kosong, thumbnail aset
// gambar, interval iklan kelipatan 6 menit (batas API 360-3600 detik
// kelipatan 360). Status channel (terputus/kedaluwarsa) tidak
// menghalangi simpan: jadwal masa depan bisa jalan sesudah channel
// ditautkan ulang; start yang gagal tercatat jujur di riwayat.
func (s *Store) SetYouTubeConfig(id int64, cfg YouTubeConfig) error {
	return s.setYouTubeConfig(id, cfg, 0, false)
}

// SetYouTubeConfigForSchedule seperti SetYouTubeConfig, tapi judul
// boleh datang dari grup judul jadwal (effectiveTitleGroupID > 0)
// atau grup jadwal dimatikan eksplisit (titleGroupDisabled: judul
// manual wajib ada walau sesi punya grup). Grup sesi yang tersimpan
// tidak diubah oleh pilihan grup jadwal.
func (s *Store) SetYouTubeConfigForSchedule(id int64, cfg YouTubeConfig,
	effectiveTitleGroupID int64, titleGroupDisabled bool) error {
	return s.setYouTubeConfig(id, cfg, effectiveTitleGroupID,
		titleGroupDisabled)
}

func (s *Store) setYouTubeConfig(id int64, cfg YouTubeConfig,
	effectiveTitleGroupID int64, titleGroupDisabled bool) error {
	cfg.Title = strings.TrimSpace(cfg.Title)
	cfg.Description = strings.TrimSpace(cfg.Description)
	cfg.Tags = strings.TrimSpace(cfg.Tags)
	if cfg.CategoryID == "" {
		cfg.CategoryID = "24"
	}
	if cfg.Privacy == "" {
		cfg.Privacy = "public"
	}
	if cfg.AdsIntervalMinutes == 0 {
		// Field interval tidak terkirim (form lama/API dimatikan):
		// pertahankan interval tersimpan, jangan reset ke 12.
		var prev int
		if err := s.db.QueryRow(`SELECT yt_ads_interval_minutes
			FROM streams WHERE id = ?`, id).Scan(&prev); err == nil &&
			prev >= 6 && prev <= 60 && prev%6 == 0 {
			cfg.AdsIntervalMinutes = prev
		} else {
			cfg.AdsIntervalMinutes = 12
		}
	}
	if cfg.Enabled {
		if cfg.ChannelID <= 0 {
			return &ErrValidation{"Pilih channel YouTube yang sudah ditautkan di menu YouTube API."}
		}
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM youtube_channels
			WHERE id = ?`, cfg.ChannelID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return &ErrValidation{"Channel YouTube yang dipilih tidak ditemukan. Tautkan channel dulu di menu YouTube API."}
		}
		titleGroup := cfg.TitlePlaylistID
		if effectiveTitleGroupID > 0 {
			titleGroup = effectiveTitleGroupID
		}
		if titleGroupDisabled {
			titleGroup = 0
		}
		if cfg.Title == "" && titleGroup == 0 {
			return &ErrValidation{"Isi judul siaran YouTube, atau pilih grup Judul untuk rotasi."}
		}
	}
	if utf8.RuneCountInString(cfg.Title) > 100 {
		return &ErrValidation{"Judul siaran YouTube maksimal 100 karakter."}
	}
	if strings.ContainsAny(cfg.Title, "<>") {
		return &ErrValidation{"Judul siaran YouTube tidak boleh mengandung < atau >."}
	}
	if utf8.RuneCountInString(cfg.Description) > 5000 {
		return &ErrValidation{"Deskripsi siaran YouTube maksimal 5000 karakter."}
	}
	if len(cfg.Tags) > 500 {
		return &ErrValidation{"Tag YouTube total maksimal 500 karakter (pisah koma)."}
	}
	switch cfg.Privacy {
	case "public", "unlisted", "private":
	default:
		return &ErrValidation{"Privasi siaran harus Publik, Unlisted, atau Pribadi."}
	}
	switch cfg.AIDisclosure {
	case "", "ya", "tidak":
	default:
		return &ErrValidation{"Pilihan pengungkapan AI tidak valid."}
	}
	if cfg.AdsIntervalMinutes < 6 || cfg.AdsIntervalMinutes > 60 ||
		cfg.AdsIntervalMinutes%6 != 0 {
		return &ErrValidation{"Interval iklan harus 6, 12, 18, 24, 30, 36, 42, 48, 54, atau 60 menit (batas YouTube API)."}
	}
	if cfg.TitlePlaylistID > 0 {
		if err := s.checkGroup(cfg.TitlePlaylistID, playlists.KindJudul,
			"Grup Judul"); err != nil {
			return err
		}
	}
	if cfg.ThumbnailPlaylistID > 0 {
		if err := s.checkGroup(cfg.ThumbnailPlaylistID, playlists.KindThumbnail,
			"Grup Thumbnail"); err != nil {
			return err
		}
	}
	if cfg.ThumbnailAssetID > 0 {
		var kind, name, path string
		var size int64
		err := s.db.QueryRow(`SELECT kind, name, path, size_bytes
			FROM assets WHERE id = ?`,
			cfg.ThumbnailAssetID).Scan(&kind, &name, &path, &size)
		if errors.Is(err, sql.ErrNoRows) {
			return &ErrValidation{"File thumbnail yang dipilih tidak ditemukan. Muat ulang halaman lalu coba lagi."}
		}
		if err != nil {
			return err
		}
		if kind != "gambar" {
			return &ErrValidation{"Thumbnail harus file gambar dari Aset."}
		}
		if err := playlists.CheckThumbnailAsset(name, path, size); err != nil {
			return &ErrValidation{err.Error()}
		}
	}
	var kids any
	if cfg.MadeForKids != nil {
		kids = boolInt(*cfg.MadeForKids)
	}
	res, err := s.db.Exec(`UPDATE streams SET
		yt_enabled = ?, yt_channel_id = ?, yt_title = ?,
		yt_description = ?, yt_category_id = ?, yt_privacy = ?,
		yt_tags = ?, yt_thumbnail_asset_id = ?, yt_title_playlist_id = ?,
		yt_thumbnail_playlist_id = ?, yt_ai_disclosure = ?,
		yt_made_for_kids = ?, yt_ads_enabled = ?,
		yt_ads_interval_minutes = ?, updated_at = ?
		WHERE id = ?`,
		boolInt(cfg.Enabled), nullID(cfg.ChannelID), cfg.Title,
		cfg.Description, cfg.CategoryID, cfg.Privacy, cfg.Tags,
		nullID(cfg.ThumbnailAssetID), nullID(cfg.TitlePlaylistID),
		nullID(cfg.ThumbnailPlaylistID), cfg.AIDisclosure, kids,
		boolInt(cfg.AdsEnabled), cfg.AdsIntervalMinutes, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// checkGroup grup rotasi ada, jenisnya benar, dan semua itemnya
// layak batas YouTube API (judul <=100 tanpa <>, thumbnail format/
// ukuran layak): item tidak layak ditolak saat simpan konfigurasi
// menyebut itemnya, bukan macet berulang saat slot rotasi tiba.
func (s *Store) checkGroup(id int64, kind, label string) error {
	var gotKind string
	err := s.db.QueryRow(`SELECT kind FROM playlists WHERE id = ?`, id).
		Scan(&gotKind)
	if errors.Is(err, sql.ErrNoRows) {
		return &ErrValidation{label + " yang dipilih tidak ditemukan. Muat ulang halaman lalu coba lagi."}
	}
	if err != nil {
		return err
	}
	if gotKind != kind {
		return &ErrValidation{label + " yang dipilih jenisnya salah. Muat ulang halaman lalu coba lagi."}
	}
	if err := playlists.ValidateGroupItems(s.db, id, kind); err != nil {
		var ev *playlists.ErrValidation
		if errors.As(err, &ev) {
			return &ErrValidation{ev.Message}
		}
		return err
	}
	return nil
}
