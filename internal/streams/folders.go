package streams

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Folder live (paritas panel acuan): pengelompokan sesi, jadwal,
// dan riwayat. Satu folder bisa berisi ketiganya; hitungannya
// jumlah entri campuran ketiganya dan labelnya menyebut rincian
// per jenis supaya tidak terbaca sebagai jumlah sesi saja.
// Folder berisi tidak bisa dihapus: pindahkan isinya dulu
// (FK RESTRICT jadi pengaman kedua di level DB).

// LiveFolder satu folder live beserta hitungan isinya.
type LiveFolder struct {
	ID            int64
	Name          string
	Count         int // sesi + jadwal + riwayat di folder ini
	StreamCount   int
	ScheduleCount int
	RunCount      int
	CreatedAt     string
}

// CountLabel rincian hitungan campuran folder untuk label kartu.
func (f LiveFolder) CountLabel() string {
	return fmt.Sprintf("%d entri (%d sesi, %d jadwal, %d riwayat)",
		f.Count, f.StreamCount, f.ScheduleCount, f.RunCount)
}

func cleanFolderName(name string) (string, error) {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	name = strings.TrimSpace(name)
	if name == "" {
		return "", &ErrValidation{"Nama folder tidak boleh kosong."}
	}
	if utf8.RuneCountInString(name) > 60 {
		return "", &ErrValidation{"Nama folder maksimal 60 karakter."}
	}
	return name, nil
}

const folderCountSQL = `(
	(SELECT COUNT(*) FROM streams WHERE folder_id = f.id) +
	(SELECT COUNT(*) FROM schedules WHERE folder_id = f.id) +
	(SELECT COUNT(*) FROM runs WHERE folder_id = f.id))`

// ListLiveFolders semua folder live urut nama + hitungan isinya.
func (s *Store) ListLiveFolders() ([]LiveFolder, error) {
	rows, err := s.db.Query(`SELECT f.id, f.name, f.created_at, ` +
		folderCountSQL + `,
		(SELECT COUNT(*) FROM streams WHERE folder_id = f.id),
		(SELECT COUNT(*) FROM schedules WHERE folder_id = f.id),
		(SELECT COUNT(*) FROM runs WHERE folder_id = f.id)
		FROM live_folders f
		ORDER BY f.name COLLATE NOCASE, f.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LiveFolder
	for rows.Next() {
		var f LiveFolder
		if err := rows.Scan(&f.ID, &f.Name, &f.CreatedAt, &f.Count,
			&f.StreamCount, &f.ScheduleCount, &f.RunCount); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// TotalLiveEntries jumlah semua entri folder live (kartu Semua
// Sesi): sesi + jadwal + riwayat, di dalam maupun luar folder.
func (s *Store) TotalLiveEntries() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM streams) +
		(SELECT COUNT(*) FROM schedules) +
		(SELECT COUNT(*) FROM runs)`).Scan(&n)
	return n, err
}

func (s *Store) folderNameTaken(name string, excludeID int64) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM live_folders
		WHERE name = ? COLLATE NOCASE AND id <> ?`, name, excludeID).Scan(&n)
	return n > 0, err
}

// CreateLiveFolder membuat folder live baru; nama dobel ditolak.
func (s *Store) CreateLiveFolder(name string) (LiveFolder, error) {
	name, err := cleanFolderName(name)
	if err != nil {
		return LiveFolder{}, err
	}
	taken, err := s.folderNameTaken(name, 0)
	if err != nil {
		return LiveFolder{}, err
	}
	if taken {
		return LiveFolder{}, &ErrValidation{fmt.Sprintf(
			"Folder “%s” sudah ada. Pakai nama lain.", name)}
	}
	res, err := s.db.Exec(`INSERT INTO live_folders (name) VALUES (?)`, name)
	if err != nil {
		return LiveFolder{}, err
	}
	id, _ := res.LastInsertId()
	return LiveFolder{ID: id, Name: name}, nil
}

// RenameLiveFolder mengganti nama folder live.
func (s *Store) RenameLiveFolder(id int64, name string) error {
	name, err := cleanFolderName(name)
	if err != nil {
		return err
	}
	taken, err := s.folderNameTaken(name, id)
	if err != nil {
		return err
	}
	if taken {
		return &ErrValidation{fmt.Sprintf(
			"Folder “%s” sudah ada. Pakai nama lain.", name)}
	}
	res, err := s.db.Exec(`UPDATE live_folders SET name = ?, updated_at = ?
		WHERE id = ?`, name, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteLiveFolder menghapus folder kosong. Folder berisi ditolak
// menyebut jumlah isinya.
func (s *Store) DeleteLiveFolder(id int64) error {
	var name string
	var count int
	err := s.db.QueryRow(`SELECT f.name, `+folderCountSQL+`
		FROM live_folders f WHERE f.id = ?`, id).Scan(&name, &count)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if count > 0 {
		return &ErrInUse{fmt.Sprintf(
			"Folder “%s” masih berisi %d entri (sesi/jadwal/riwayat). Pindahkan isinya ke folder lain atau keluarkan dulu, baru folder bisa dihapus.",
			name, count)}
	}
	_, err = s.db.Exec(`DELETE FROM live_folders WHERE id = ?`, id)
	return err
}

// checkFolder folderID 0 = keluarkan dari folder (selalu boleh);
// selain itu foldernya harus ada.
func (s *Store) checkFolder(folderID int64) error {
	if folderID <= 0 {
		return nil
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM live_folders WHERE id = ?`,
		folderID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return &ErrValidation{"Folder yang dipilih tidak ditemukan. Muat ulang halaman lalu pilih lagi."}
	}
	return nil
}

func (s *Store) setFolder(table string, id, folderID int64) error {
	if err := s.checkFolder(folderID); err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE `+table+` SET folder_id = ? WHERE id = ?`,
		nullID(folderID), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetStreamFolder memasukkan sesi ke folder live (0 = keluarkan).
func (s *Store) SetStreamFolder(streamID, folderID int64) error {
	return s.setFolder("streams", streamID, folderID)
}

// SetScheduleFolder memasukkan jadwal ke folder live (0 = keluarkan).
func (s *Store) SetScheduleFolder(scheduleID, folderID int64) error {
	return s.setFolder("schedules", scheduleID, folderID)
}

// SetRunFolder memasukkan riwayat ke folder live (0 = keluarkan).
func (s *Store) SetRunFolder(runID, folderID int64) error {
	return s.setFolder("runs", runID, folderID)
}
