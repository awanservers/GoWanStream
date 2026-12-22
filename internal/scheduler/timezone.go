package scheduler

import (
	"fmt"
	"strings"
	"time"
)

// ChangeTimezone mengganti zona waktu aplikasi dan menghitung ulang
// next_run_at semua jadwal AKTIF di zona baru, diserialisasi dengan
// tick/CRUD jadwal (mu yang sama) supaya tidak ada tick yang membaca
// zona baru dengan next_run lama atau sebaliknya.
//
// Zona yang sama dengan yang aktif adalah no-op penuh: handler
// Pengaturan selalu memanggil ini walau user cuma ganti batas
// upload, dan menghitung ulang saat itu bisa membuang occurrence
// penyatuan DST di dalam jendela berjalan (stream mati ~23 jam).
//
// Semantik ganti zona sungguhan:
//   - Jadwal harian mengikuti jam dindingnya di zona baru (19.00
//     tetap 19.00, instant-nya bergeser mengikuti offset zona baru).
//     Occurrence berikutnya dihitung seperti buat/aktifkan jadwal:
//     termasuk occurrence yang baru saja tiba di zona baru
//     (terlambat ≤10 menit) yang akan mulai sisa durasi pada tick
//     berikutnya.
//   - Jadwal yang hari ini sudah terminal (selesai/gagal/dilewati/
//     dihentikan manual) tidak jalan lagi hari yang sama: bila
//     occurrence zona baru itu tanggalnya sama dengan tanggal
//     jendela terminal di zona lama (padanan hari yang sama),
//     next_run dilompat ke occurrence sesudahnya. Tanpa ini stop
//     manual jam 19.00 WIB hidup lagi jam 19.00 zona yang lebih
//     lambat di hari yang sama.
//   - Jadwal sekali instant-nya tetap (tanggal+jamnya sudah
//     tersimpan sebagai instant); yang berubah hanya label zonanya
//     saat ditampilkan.
//   - Jendela yang sedang berjalan TIDAK diubah: awal, akhir,
//     stream, dan run-nya tetap persis. next_run di dalam jendela
//     yang diperlukan penyatuan DST (harian ~24 jam spring-forward:
//     occurrence berikutnya jatuh sebelum akhir jendela) DIPERTAHANKAN
//     apa adanya, juga sesudah ganti zona sungguhan —
//     membuangnya membuat stream berhenti di akhir jendela asal
//     lalu mati ~23 jam; tick menyatukannya (perpanjang tanpa
//     celah) dan occurrence sesudah itu mengikuti zona baru.
//     Sama halnya occurrence zona baru yang jatuh di dalam
//     jendela tetapi label tanggalnya hari berikut (ganti ke zona
//     lebih maju saat jendela ~24 jam): itu occurrence hari
//     berikut yang menyatu, dijadikan next_run, bukan dibuang
//     (membuangnya juga celah ~23 jam). Occurrence zona baru
//     berlabel tanggal sama dengan awal jendela adalah run yang
//     sama yang sedang jalan.
//     Selain itu next_run adalah occurrence pertama di zona baru
//     yang mulai pada/sesudah akhir jendela berjalan — occurrence
//     zona baru yang jatuh di dalam jendela berjalan dianggap run
//     yang sama yang sedang jalan, bukan alasan memperpanjang
//     jendela atau start dobel.
//   - Jadwal nonaktif tidak disentuh (next_run-nya memang kosong;
//     diaktifkan lagi nanti dihitung di zona yang berlaku saat itu).
//
// Zona tidak valid (kosong, "Local", bukan nama IANA) ditolak
// sebelum apa pun berubah: settings dan semua next_run tetap lama.
func (s *Service) ChangeTimezone(tz string) error {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return &ErrValidation{
			"Zona waktu tidak boleh kosong. Pilih dari daftar atau isi nama zona IANA, contoh Asia/Jakarta."}
	}
	if tz == "Local" {
		return &ErrValidation{
			"Zona waktu \"Local\" tidak boleh dipakai karena mengikuti mesin server. Pakai nama zona IANA, contoh Asia/Jakarta."}
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return &ErrValidation{fmt.Sprintf(
			"Zona waktu %q tidak dikenal. Pakai nama zona IANA, contoh Asia/Jakarta, Asia/Makassar, atau UTC.", tz)}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// Zona lama untuk no-op zona sama + penjaga terminal hari
	// sama. Setting rusak tidak menghalangi ganti zona (justru
	// ini jalan memperbaikinya); penjaga hari sama dilewati.
	var oldLoc *time.Location
	if current, err := s.settings.Timezone(); err == nil {
		if current == tz {
			return nil
		}
		oldLoc, _ = time.LoadLocation(current)
	}
	now := s.nowFn()
	list, err := s.listLocked()
	if err != nil {
		return err
	}
	// Hitung semua next_run baru dulu di memori; baru sesudah itu
	// settings + jadwal ditulis, jadi kegagalan hitung tidak
	// meninggalkan separuh jadwal di zona lama.
	type update struct {
		sch  Schedule
		next *time.Time
	}
	var updates []update
	for i := range list {
		sch := list[i]
		if !sch.Enabled {
			continue
		}
		var next *time.Time
		if sch.WindowState == WindowBerjalan && sch.WindowEndAt != nil {
			if sch.Kind == KindHarian && sch.NextRunAt != nil &&
				sch.NextRunAt.Before(*sch.WindowEndAt) &&
				(sch.WindowStartAt == nil ||
					sch.NextRunAt.After(*sch.WindowStartAt)) {
				// Occurrence penyatuan DST di dalam jendela:
				// pertahankan instant-nya, tick yang menyatukan.
				next = sch.NextRunAt
			} else if occ, ok := mergeOccurrence(sch, oldLoc, loc); ok {
				// Occurrence hari berikut zona baru di dalam
				// jendela: penyatuan, tick yang memperpanjang.
				next = &occ
			} else if t, ok := sch.pattern().occurrenceAfter(
				loc, sch.WindowEndAt.Add(-time.Second), false); ok {
				// Occurrence pertama yang mulai pada/sesudah akhir
				// jendela berjalan (jendela tidak diubah).
				next = &t
			}
		} else {
			next = computeNextRun(sch.pattern(), &sch, loc, now)
			if next == nil && sch.Kind == KindSekali &&
				sch.WindowState == WindowNone {
				// Sekali yang sudah lewat dan belum pernah
				// diproses: pertahankan instant-nya supaya tick
				// mencatatnya dilewati sekali (sama seperti
				// repairNextRun), bukan hilang diam-diam karena
				// ganti zona.
				if t, err := time.Parse(time.RFC3339, sch.StartTime); err == nil &&
					!t.After(now) {
					next = &t
				}
			}
			if next != nil && sch.Kind == KindHarian && oldLoc != nil &&
				sch.WindowStartAt != nil && windowTerminal(sch.WindowState) &&
				sameLocalDate(*sch.WindowStartAt, oldLoc, *next, loc) {
				// Hari ini sudah terminal di zona lama dan
				// occurrence zona baru ini padanan hari yang
				// sama: lompat ke occurrence sesudahnya.
				if t, ok := sch.pattern().occurrenceAfter(
					loc, *next, false); ok {
					next = &t
				} else {
					next = nil
				}
			}
		}
		updates = append(updates, update{sch: sch, next: next})
	}
	if err := s.settings.SetTimezone(tz); err != nil {
		return err
	}
	for _, u := range updates {
		sch := u.sch
		sch.NextRunAt = u.next
		if err := s.persist(&sch); err != nil {
			return fmt.Errorf("hitung ulang jadwal %d sesudah ganti zona: %w",
				sch.ID, err)
		}
	}
	return nil
}

// mergeOccurrence occurrence pertama pola di zona baru sesudah
// awal jendela berjalan, bila jatuh di dalam jendela dan label
// tanggalnya sesudah label tanggal awal jendela di zona lama:
// occurrence hari berikut yang harus menyatu dengan jendela ini,
// bukan run hari sama yang sedang jalan.
func mergeOccurrence(sch Schedule, oldLoc, loc *time.Location) (
	time.Time, bool) {
	if sch.Kind != KindHarian || oldLoc == nil ||
		sch.WindowStartAt == nil || sch.WindowEndAt == nil {
		return time.Time{}, false
	}
	occ, ok := sch.pattern().occurrenceAfter(
		loc, *sch.WindowStartAt, false)
	if !ok || !occ.Before(*sch.WindowEndAt) {
		return time.Time{}, false
	}
	oy, om, od := sch.WindowStartAt.In(oldLoc).Date()
	ny, nm, nd := occ.In(loc).Date()
	if ny < oy || (ny == oy && (nm < om || (nm == om && nd <= od))) {
		return time.Time{}, false
	}
	return occ, true
}

// windowTerminal keadaan akhir jendela (bukan berjalan/belum ada).
func windowTerminal(state string) bool {
	switch state {
	case WindowSelesai, WindowDilewati, WindowGagal,
		WindowDihentikanManual:
		return true
	}
	return false
}

// sameLocalDate tanggal kalender a di zona aLoc sama dengan tanggal
// kalender b di zona bLoc.
func sameLocalDate(a time.Time, aLoc *time.Location,
	b time.Time, bLoc *time.Location) bool {
	ay, am, ad := a.In(aLoc).Date()
	by, bm, bd := b.In(bLoc).Date()
	return ay == by && am == bm && ad == bd
}

// listLocked daftar semua jadwal; pemanggil memegang mu. (List
// publik mengambil mu sendiri, jadi tidak bisa dipakai di sini.)
func (s *Service) listLocked() ([]Schedule, error) {
	rows, err := s.db.Query(`SELECT ` + scheduleCols + ` ` + scheduleJoins +
		` ORDER BY s.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Schedule
	for rows.Next() {
		sch, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sch)
	}
	return out, rows.Err()
}
