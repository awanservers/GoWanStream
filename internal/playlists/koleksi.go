package playlists

// Koleksi paritas panel acuan (fase Playlist): buat/edit Video dan
// Muxing Playlist lewat modal pemilih (isi diganti atomik sesuai
// urutan terpilih), grup Judul + Thumbnail (nama saja, isi dikelola
// di detailnya), impor/ekspor judul CSV/TXT yang aman.

import (
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Batas impor judul: file dan jumlah baris dibatasi supaya impor
// tidak bisa membanjiri DB.
const (
	MaxImportBytes = 2 << 20 // 2 MiB
	MaxImportRows  = 1000
	MaxTitleRunes  = 100 // batas judul YouTube API
	MaxDescRunes   = 5000
	MaxTagsRunes   = 500
)

// CreateKind membuat koleksi kosong satu jenis (judul/thumbnail:
// nama saja; video/muxing biasanya lewat CreateWithItems).
func (s *Store) CreateKind(name, kind string) (Playlist, error) {
	name, err := cleanName(name)
	if err != nil {
		return Playlist{}, err
	}
	if !ValidKind(kind) {
		return Playlist{}, &ErrValidation{"Jenis koleksi tidak dikenal."}
	}
	res, err := s.db.Exec(`INSERT INTO playlists (name, kind) VALUES (?, ?)`,
		name, kind)
	if err != nil {
		return Playlist{}, err
	}
	id, _ := res.LastInsertId()
	return s.Get(id)
}

// Rename mengganti nama koleksi (grup judul/thumbnail). Terkunci
// bila stream pemakai sedang live (guardEdit) ATAU grup sedang
// dipakai jadwal (DIGUNAKAN): nama grup yang dirujuk jadwal tidak
// diganti di tengah jalan; lepaskan dulu dari jadwalnya.
func (s *Store) Rename(id int64, name string) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	if err := s.guardEdit(id); err != nil {
		return err
	}
	var schedUsed int
	if err := s.db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM schedules
		 WHERE title_playlist_id = ? OR thumbnail_playlist_id = ?) +
		(SELECT COUNT(*) FROM streams
		 WHERE yt_title_playlist_id = ? OR yt_thumbnail_playlist_id = ?)`,
		id, id, id, id).Scan(&schedUsed); err != nil {
		return err
	}
	if schedUsed > 0 {
		return &ErrInUse{"Grup ini sedang dipakai jadwal (DIGUNAKAN), " +
			"jadi namanya terkunci. Lepaskan dulu grup ini dari jadwalnya, baru ganti nama."}
	}
	res, err := s.db.Exec(`UPDATE playlists SET name = ?, updated_at = ?
		WHERE id = ?`, name, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// guardEdit menolak edit isi/nama bila stream pemakai sedang aktif:
// siaran berjalan memakai snapshot start-nya, dan mengunci edit
// selama live membuat aturan itu tidak membingungkan. Edit saat
// tidak live bebas dan berlaku run berikutnya.
func (s *Store) guardEdit(id int64) error {
	active, err := s.activeUsed(id)
	if err != nil {
		return err
	}
	if active {
		return &ErrInUse{"Koleksi ini sedang dipakai stream yang live, jadi terkunci. " +
			"Stop dulu stream-nya, baru edit koleksi ini."}
	}
	return nil
}

// validateSideIDs memeriksa daftar id aset satu sisi: semua ada,
// jenisnya persis sisi itu. Item dobel BOLEH (sama seperti jalur
// lama): mengedit playlist lama yang berisi dobel lewat modal
// mempertahankan dobelnya, tidak diam-diam menyusut jadi satu.
// Di dalam tx pemanggil.
func validateSideIDs(tx *sql.Tx, side string, ids []int64) error {
	for _, id := range ids {
		if id <= 0 {
			return &ErrValidation{"Pilihan aset tidak valid. Muat ulang halaman lalu coba lagi."}
		}
		var kind, name string
		err := tx.QueryRow(`SELECT kind, name FROM assets WHERE id = ?`, id).
			Scan(&kind, &name)
		if errors.Is(err, sql.ErrNoRows) {
			return &ErrValidation{"Aset yang dipilih tidak ditemukan. Muat ulang halaman lalu coba lagi."}
		}
		if err != nil {
			return err
		}
		if kind != side {
			return &ErrValidation{fmt.Sprintf(
				"“%s” adalah aset %s, sisi %s hanya boleh diisi aset %s.",
				name, kind, side, side)}
		}
	}
	return nil
}

// setItemsTx mengganti isi sisi video/audio koleksi dalam tx.
// Video Playlist: hanya sisi video, minimal 1. Muxing: sisi video
// dan audio, masing-masing minimal 1.
func setItemsTx(tx *sql.Tx, playlistID int64, collKind string,
	videoIDs, audioIDs []int64) error {
	switch collKind {
	case KindVideo:
		if len(audioIDs) > 0 {
			return &ErrValidation{"Video Playlist tidak punya sisi audio."}
		}
		if len(videoIDs) == 0 {
			return &ErrValidation{"Pilih minimal satu video dulu."}
		}
	case KindMuxing:
		if len(videoIDs) == 0 {
			return &ErrValidation{"Pilih minimal satu video untuk sisi video muxing."}
		}
		if len(audioIDs) == 0 {
			return &ErrValidation{"Pilih minimal satu audio untuk sisi audio muxing."}
		}
	default:
		return &ErrValidation{"Koleksi ini isinya dikelola dari halaman detailnya."}
	}
	if err := validateSideIDs(tx, SideVideo, videoIDs); err != nil {
		return err
	}
	if err := validateSideIDs(tx, SideAudio, audioIDs); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM playlist_items
		WHERE playlist_id = ? AND side IN ('video', 'audio')`, playlistID); err != nil {
		return err
	}
	insert := func(side string, ids []int64) error {
		for i, id := range ids {
			if _, err := tx.Exec(`INSERT INTO playlist_items
				(playlist_id, asset_id, side, position) VALUES (?, ?, ?, ?)`,
				playlistID, id, side, i+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := insert(SideVideo, videoIDs); err != nil {
		return err
	}
	return insert(SideAudio, audioIDs)
}

// CreateWithItems membuat Video/Muxing Playlist beserta isinya
// atomik (modal Buat panel acuan).
func (s *Store) CreateWithItems(name, kind string, videoIDs, audioIDs []int64) (Playlist, error) {
	name, err := cleanName(name)
	if err != nil {
		return Playlist{}, err
	}
	if kind != KindVideo && kind != KindMuxing {
		return Playlist{}, &ErrValidation{"Jenis playlist tidak dikenal."}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Playlist{}, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO playlists (name, kind) VALUES (?, ?)`, name, kind)
	if err != nil {
		return Playlist{}, err
	}
	id, _ := res.LastInsertId()
	if err := setItemsTx(tx, id, kind, videoIDs, audioIDs); err != nil {
		return Playlist{}, err
	}
	if err := tx.Commit(); err != nil {
		return Playlist{}, err
	}
	return s.Get(id)
}

// UpdateWithItems mengganti nama + isi Video/Muxing Playlist atomik
// (modal Edit). Terkunci bila stream pemakai sedang live.
func (s *Store) UpdateWithItems(id int64, name string, videoIDs, audioIDs []int64) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	if err := s.guardEdit(id); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var kind string
	err = tx.QueryRow(`SELECT kind FROM playlists WHERE id = ?`, id).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := setItemsTx(tx, id, kind, videoIDs, audioIDs); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE playlists SET name = ?, updated_at = ?
		WHERE id = ?`, name, now(), id); err != nil {
		return err
	}
	return tx.Commit()
}

// UsedAssetIDs himpunan aset yang sedang dipakai koleksi mana pun
// atau jadi sumber langsung stream (badge SEDANG DIPAKAI di pemilih).
func (s *Store) UsedAssetIDs() (map[int64]bool, error) {
	out := map[int64]bool{}
	rows, err := s.db.Query(`SELECT DISTINCT asset_id FROM playlist_items
		UNION SELECT asset_id FROM streams WHERE asset_id IS NOT NULL`)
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

// ---------- Judul Playlist ----------

func cleanTitleFields(title, description, tags string) (string, string, string, error) {
	strip := func(v string) string {
		return strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) && r != '\n' && r != '\t' {
				return -1
			}
			return r
		}, v))
	}
	title, description, tags = strip(title), strip(description), strip(tags)
	if title == "" {
		return "", "", "", &ErrValidation{"Judul tidak boleh kosong."}
	}
	if utf8.RuneCountInString(title) > MaxTitleRunes {
		return "", "", "", &ErrValidation{fmt.Sprintf(
			"Judul maksimal %d karakter (batas YouTube API).", MaxTitleRunes)}
	}
	if strings.ContainsAny(title, "<>") {
		return "", "", "", &ErrValidation{
			"Judul tidak boleh mengandung < atau > (ditolak YouTube API)."}
	}
	if utf8.RuneCountInString(description) > MaxDescRunes {
		return "", "", "", &ErrValidation{fmt.Sprintf(
			"Deskripsi maksimal %d karakter.", MaxDescRunes)}
	}
	if utf8.RuneCountInString(tags) > MaxTagsRunes {
		return "", "", "", &ErrValidation{fmt.Sprintf(
			"Tag maksimal %d karakter.", MaxTagsRunes)}
	}
	return title, description, tags, nil
}

func (s *Store) requireKind(id int64, kind string) error {
	var got string
	err := s.db.QueryRow(`SELECT kind FROM playlists WHERE id = ?`, id).Scan(&got)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if got != kind {
		return &ErrValidation{"Koleksi ini bukan jenis yang dimaksud."}
	}
	return nil
}

// AddTitle menambah satu judul ke akhir grup.
func (s *Store) AddTitle(playlistID int64, title, description, tags string) (TitleItem, error) {
	title, description, tags, err := cleanTitleFields(title, description, tags)
	if err != nil {
		return TitleItem{}, err
	}
	if err := s.requireKind(playlistID, KindJudul); err != nil {
		return TitleItem{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return TitleItem{}, err
	}
	defer tx.Rollback()
	var pos int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(position), 0) + 1
		FROM title_items WHERE playlist_id = ?`, playlistID).Scan(&pos); err != nil {
		return TitleItem{}, err
	}
	res, err := tx.Exec(`INSERT INTO title_items
		(playlist_id, position, title, description, tags) VALUES (?, ?, ?, ?, ?)`,
		playlistID, pos, title, description, tags)
	if err != nil {
		return TitleItem{}, err
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`,
		now(), playlistID); err != nil {
		return TitleItem{}, err
	}
	if err := tx.Commit(); err != nil {
		return TitleItem{}, err
	}
	id, _ := res.LastInsertId()
	return TitleItem{ID: id, PlaylistID: playlistID, Position: pos,
		Title: title, Description: description, Tags: tags}, nil
}

// UpdateTitle mengubah satu judul.
func (s *Store) UpdateTitle(playlistID, itemID int64, title, description, tags string) error {
	title, description, tags, err := cleanTitleFields(title, description, tags)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE title_items SET title = ?, description = ?,
		tags = ?, updated_at = ? WHERE id = ? AND playlist_id = ?`,
		title, description, tags, now(), itemID, playlistID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, err = s.db.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`,
		now(), playlistID)
	return err
}

// DeleteTitle menghapus satu judul lalu merapatkan posisi.
func (s *Store) DeleteTitle(playlistID, itemID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM title_items WHERE id = ? AND playlist_id = ?`,
		itemID, playlistID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := renumberTitlesTx(tx, playlistID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`,
		now(), playlistID); err != nil {
		return err
	}
	return tx.Commit()
}

func renumberTitlesTx(tx *sql.Tx, playlistID int64) error {
	rows, err := tx.Query(`SELECT id FROM title_items
		WHERE playlist_id = ? ORDER BY position`, playlistID)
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
	const offset = 1_000_000
	if _, err := tx.Exec(`UPDATE title_items SET position = position + ?
		WHERE playlist_id = ?`, offset, playlistID); err != nil {
		return err
	}
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE title_items SET position = ? WHERE id = ?`,
			i+1, id); err != nil {
			return err
		}
	}
	return nil
}

// ImportTitles mengimpor judul dari CSV (kolom judul,deskripsi,tag;
// baris header judul/title dilewati) atau TXT (satu judul utuh per
// baris, berkoma pun tidak dipecah). Format ditentukan EKSTENSI
// nama file (.csv / .txt), bukan menebak isi: judul TXT yang
// mengandung koma tetap satu judul utuh. Ekstensi lain ditolak
// jelas. Batas ukuran dibaca pemanggil (MaxImportBytes); di sini
// batas baris + validasi tiap baris. Semua-atau-tidak: satu baris
// rusak membatalkan impor dengan pesan nomor barisnya.
func (s *Store) ImportTitles(playlistID int64, filename string, r io.Reader) (int, error) {
	if err := s.requireKind(playlistID, KindJudul); err != nil {
		return 0, err
	}
	ext := strings.ToLower(path.Ext(strings.TrimSpace(filename)))
	if ext != ".csv" && ext != ".txt" {
		return 0, &ErrValidation{"File impor harus berakhiran .csv atau .txt. " +
			"CSV kolom judul,deskripsi,tag; TXT satu judul per baris."}
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxImportBytes+1))
	if err != nil {
		return 0, err
	}
	if len(data) > MaxImportBytes {
		return 0, &ErrValidation{"File impor terlalu besar, maksimal 2 MiB."}
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	type row struct{ title, desc, tags string }
	var rows []row
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	isCSV := ext == ".csv"
	if isCSV {
		cr := csv.NewReader(strings.NewReader(text))
		cr.FieldsPerRecord = -1
		cr.TrimLeadingSpace = true
		records, err := cr.ReadAll()
		if err != nil {
			return 0, &ErrValidation{"File CSV tidak terbaca: " + err.Error()}
		}
		for i, rec := range records {
			if len(rec) == 0 || (len(rec) == 1 && strings.TrimSpace(rec[0]) == "") {
				continue
			}
			first := strings.ToLower(strings.TrimSpace(rec[0]))
			if i == 0 && (first == "judul" || first == "title") {
				continue // header
			}
			if len(rec) > 3 {
				return 0, &ErrValidation{fmt.Sprintf(
					"Baris %d punya %d kolom, maksimal 3 (judul, deskripsi, tag). Tag yang mengandung koma harus diapit tanda kutip.",
					i+1, len(rec))}
			}
			rw := row{title: rec[0]}
			if len(rec) > 1 {
				rw.desc = rec[1]
			}
			if len(rec) > 2 {
				rw.tags = rec[2]
			}
			rows = append(rows, rw)
		}
	} else {
		for _, ln := range lines {
			if strings.TrimSpace(ln) == "" {
				continue
			}
			rows = append(rows, row{title: ln})
		}
	}
	if len(rows) == 0 {
		return 0, &ErrValidation{"Tidak ada judul di file itu."}
	}
	if len(rows) > MaxImportRows {
		return 0, &ErrValidation{fmt.Sprintf(
			"File berisi %d judul, maksimal %d per impor.", len(rows), MaxImportRows)}
	}
	cleaned := make([]row, 0, len(rows))
	for i, rw := range rows {
		t, d, tg, err := cleanTitleFields(rw.title, rw.desc, rw.tags)
		if err != nil {
			return 0, &ErrValidation{fmt.Sprintf("Baris %d: %s", i+1, err.Error())}
		}
		cleaned = append(cleaned, row{t, d, tg})
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var pos int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(position), 0)
		FROM title_items WHERE playlist_id = ?`, playlistID).Scan(&pos); err != nil {
		return 0, err
	}
	for _, rw := range cleaned {
		pos++
		if _, err := tx.Exec(`INSERT INTO title_items
			(playlist_id, position, title, description, tags) VALUES (?, ?, ?, ?, ?)`,
			playlistID, pos, rw.title, rw.desc, rw.tags); err != nil {
			return 0, err
		}
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`,
		now(), playlistID); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(cleaned), nil
}

// sanitizeCSVCell menetralkan formula injection saat ekspor: sel
// yang diawali = + - @ (atau tab/CR lalu karakter itu) diberi
// awalan apostrof supaya spreadsheet membacanya sebagai teks.
func sanitizeCSVCell(v string) string {
	t := strings.TrimLeft(v, "\t\r")
	if t != "" && strings.ContainsRune("=+-@", rune(t[0])) {
		return "'" + v
	}
	return v
}

// ExportTitlesCSV menulis judul sebagai CSV berheader
// judul,deskripsi,tag dengan sel ter-sanitasi formula.
func (s *Store) ExportTitlesCSV(playlistID int64, w io.Writer) error {
	if err := s.requireKind(playlistID, KindJudul); err != nil {
		return err
	}
	titles, err := s.titles(playlistID)
	if err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"judul", "deskripsi", "tag"}); err != nil {
		return err
	}
	for _, t := range titles {
		if err := cw.Write([]string{
			sanitizeCSVCell(t.Title),
			sanitizeCSVCell(t.Description),
			sanitizeCSVCell(t.Tags),
		}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// ---------- Thumbnail Playlist ----------

// AddImages menambahkan gambar (hanya aset gambar) ke akhir grup,
// melewati yang sudah ada di grup. Mengembalikan jumlah ditambah.
func (s *Store) AddImages(playlistID int64, assetIDs []int64) (int, error) {
	if err := s.requireKind(playlistID, KindThumbnail); err != nil {
		return 0, err
	}
	if len(assetIDs) == 0 {
		return 0, &ErrValidation{"Pilih gambar dulu."}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := validateSideIDs(tx, SideGambar, assetIDs); err != nil {
		return 0, err
	}
	for _, id := range assetIDs {
		var name, path string
		var size int64
		if err := tx.QueryRow(`SELECT name, path, size_bytes FROM assets
			WHERE id = ?`, id).Scan(&name, &path, &size); err != nil {
			return 0, err
		}
		if err := CheckThumbnailAsset(name, path, size); err != nil {
			return 0, err
		}
	}
	var pos int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(position), 0)
		FROM playlist_items WHERE playlist_id = ? AND side = 'gambar'`,
		playlistID).Scan(&pos); err != nil {
		return 0, err
	}
	added := 0
	for _, id := range assetIDs {
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM playlist_items
			WHERE playlist_id = ? AND side = 'gambar' AND asset_id = ?`,
			playlistID, id).Scan(&exists); err != nil {
			return 0, err
		}
		if exists > 0 {
			continue
		}
		pos++
		if _, err := tx.Exec(`INSERT INTO playlist_items
			(playlist_id, asset_id, side, position) VALUES (?, ?, 'gambar', ?)`,
			playlistID, id, pos); err != nil {
			return 0, err
		}
		added++
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`,
		now(), playlistID); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return added, nil
}

// AddImagesFromFolder menarik semua gambar satu folder gambar
// (folderID 0 = tanpa folder) ke grup. folderID negatif ditolak
// jelas, bukan diam-diam dianggap tanpa folder.
func (s *Store) AddImagesFromFolder(playlistID, folderID int64) (int, error) {
	if folderID < 0 {
		return 0, &ErrValidation{"Folder gambar tidak valid. Pilih folder dari daftar."}
	}
	var rows *sql.Rows
	var err error
	if folderID > 0 {
		var kind string
		err = s.db.QueryRow(`SELECT kind FROM folders WHERE id = ?`, folderID).Scan(&kind)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, &ErrValidation{"Folder gambar tidak ditemukan."}
		}
		if err != nil {
			return 0, err
		}
		if kind != "gambar" {
			return 0, &ErrValidation{"Folder itu bukan folder gambar."}
		}
		rows, err = s.db.Query(`SELECT id FROM assets
			WHERE kind = 'gambar' AND folder_id = ? ORDER BY name COLLATE NOCASE, id`, folderID)
	} else {
		rows, err = s.db.Query(`SELECT id FROM assets
			WHERE kind = 'gambar' AND folder_id IS NULL ORDER BY name COLLATE NOCASE, id`)
	}
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if len(ids) == 0 {
		return 0, &ErrValidation{"Tidak ada gambar di folder itu."}
	}
	return s.AddImages(playlistID, ids)
}

// RemoveImages menghapus item gambar terpilih (bulk) lalu
// merapatkan posisi. Aset gambarnya tetap ada di Aset.
func (s *Store) RemoveImages(playlistID int64, itemIDs []int64) (int, error) {
	if err := s.requireKind(playlistID, KindThumbnail); err != nil {
		return 0, err
	}
	if len(itemIDs) == 0 {
		return 0, &ErrValidation{"Centang gambar yang mau dikeluarkan dulu."}
	}
	removed := 0
	err := s.withSideItems(playlistID, SideGambar,
		func(tx *sql.Tx, ids []int64) ([]int64, error) {
			want := map[int64]bool{}
			for _, id := range itemIDs {
				want[id] = true
			}
			var out []int64
			for _, id := range ids {
				if want[id] {
					if _, err := tx.Exec(`DELETE FROM playlist_items
						WHERE id = ? AND playlist_id = ?`, id, playlistID); err != nil {
						return nil, err
					}
					removed++
					continue
				}
				out = append(out, id)
			}
			if removed == 0 {
				return nil, ErrNotFound
			}
			return out, nil
		})
	return removed, err
}

// MaxThumbnailBytes batas ukuran thumbnail YouTube API (50 MiB).
const MaxThumbnailBytes = 50 << 20

// CheckThumbnailAsset gambar layak jadi thumbnail YouTube: format
// JPEG/PNG/WebP/GIF (WebP/GIF dikonversi panel) dan ukuran dalam
// batas API. Pesan menyebut file-nya.
func CheckThumbnailAsset(name, path string, sizeBytes int64) error {
	switch strings.ToLower(pathExt(path)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif":
	default:
		return &ErrValidation{fmt.Sprintf(
			"Thumbnail “%s” formatnya tidak diterima YouTube (JPEG/PNG/WebP/GIF). Pilih gambar lain.", name)}
	}
	if sizeBytes > MaxThumbnailBytes {
		return &ErrValidation{fmt.Sprintf(
			"Thumbnail “%s” lebih besar dari batas YouTube 50 MiB. Pilih gambar yang lebih kecil.", name)}
	}
	return nil
}

func pathExt(p string) string {
	if i := strings.LastIndex(p, "."); i >= 0 {
		return p[i:]
	}
	return ""
}

// ValidateGroupItems memeriksa SEMUA item grup Judul/Thumbnail
// terhadap batas YouTube API saat grup dipilih di konfigurasi
// sesi/jadwal: satu item tidak layak menolak simpan dengan pesan
// menyebut itemnya, bukan membuat slot macet gagal berulang saat
// rotasi tiba di item itu. Grup kosong juga ditolak di sini.
func ValidateGroupItems(database *sql.DB, playlistID int64, kind string) error {
	if kind == KindJudul {
		rows, err := database.Query(`SELECT position, title, description, tags
			FROM title_items WHERE playlist_id = ? ORDER BY position`,
			playlistID)
		if err != nil {
			return err
		}
		defer rows.Close()
		n := 0
		for rows.Next() {
			n++
			var pos int
			var title, desc, tags string
			if err := rows.Scan(&pos, &title, &desc, &tags); err != nil {
				return err
			}
			trimmed := strings.TrimSpace(title)
			switch {
			case trimmed == "":
				return &ErrValidation{fmt.Sprintf(
					"Item judul ke-%d di grup ini kosong. Perbaiki atau hapus item itu di Koleksi, lalu simpan lagi.", pos)}
			case utf8.RuneCountInString(trimmed) > MaxTitleRunes:
				return &ErrValidation{fmt.Sprintf(
					"Item judul ke-%d “%s” lebih dari %d karakter (batas YouTube API). Pendekkan item itu di Koleksi, lalu simpan lagi.",
					pos, truncateRunes(trimmed, 60), MaxTitleRunes)}
			case strings.ContainsAny(trimmed, "<>"):
				return &ErrValidation{fmt.Sprintf(
					"Item judul ke-%d “%s” mengandung < atau > yang ditolak YouTube API. Perbaiki item itu di Koleksi, lalu simpan lagi.",
					pos, truncateRunes(trimmed, 60))}
			case utf8.RuneCountInString(desc) > MaxDescRunes:
				return &ErrValidation{fmt.Sprintf(
					"Deskripsi item judul ke-%d “%s” lebih dari %d karakter. Pendekkan di Koleksi, lalu simpan lagi.",
					pos, truncateRunes(trimmed, 60), MaxDescRunes)}
			case utf8.RuneCountInString(tags) > MaxTagsRunes:
				return &ErrValidation{fmt.Sprintf(
					"Tag item judul ke-%d “%s” lebih dari %d karakter. Pendekkan di Koleksi, lalu simpan lagi.",
					pos, truncateRunes(trimmed, 60), MaxTagsRunes)}
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if n == 0 {
			return &ErrValidation{"Grup Judul masih kosong. Isi dulu itemnya di menu Playlist, atau pilih grup lain."}
		}
		return nil
	}
	rows, err := database.Query(`SELECT pi.position, a.kind, a.name, a.path,
		a.size_bytes FROM playlist_items pi
		JOIN assets a ON a.id = pi.asset_id
		WHERE pi.playlist_id = ? AND pi.side = 'gambar'
		ORDER BY pi.position`, playlistID)
	if err != nil {
		return err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
		var pos int
		var assetKind, name, path string
		var size int64
		if err := rows.Scan(&pos, &assetKind, &name, &path, &size); err != nil {
			return err
		}
		if assetKind != SideGambar {
			return &ErrValidation{fmt.Sprintf(
				"Item thumbnail ke-%d “%s” bukan file gambar. Keluarkan item itu dari grup di Koleksi, lalu simpan lagi.",
				pos, name)}
		}
		if err := CheckThumbnailAsset(name, path, size); err != nil {
			return &ErrValidation{fmt.Sprintf(
				"Item thumbnail ke-%d tidak layak: %s", pos, err.Error())}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if n == 0 {
		return &ErrValidation{"Grup Thumbnail masih kosong. Isi dulu itemnya di menu Playlist, atau pilih grup lain."}
	}
	return nil
}

func truncateRunes(v string, max int) string {
	r := []rune(v)
	if len(r) <= max {
		return v
	}
	return string(r[:max]) + "…"
}
