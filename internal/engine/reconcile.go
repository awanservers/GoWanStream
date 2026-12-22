package engine

import (
	"errors"
	"fmt"
	"time"
)

// ReconcileResult ringkasan pembersihan status basi saat boot.
type ReconcileResult struct {
	// StreamsStopped stream berstatus aktif basi
	// (starting/live/stopping/retrying) yang ditulis stopped.
	StreamsStopped int64
	// RunsClosed run terbuka basi yang ditutup dihentikan
	// (alasan stopping dipertahankan, sisanya "Server berhenti").
	RunsClosed int64
}

// ReconcileBoot membersihkan sisa boot sebelumnya secara eksplisit
// (desain §6): server yang baru nyala tidak punya proses ffmpeg,
// jadi status aktif di DB pasti basi dan run yang masih terbuka
// pasti yatim. Keduanya ditutup jujur dalam satu transaksi:
//
//   - Stream stopping: stop-nya sudah dimulai sebelum server mati.
//     Supervisor menyimpan stop_reason SEBELUM membunuh ffmpeg
//     (grace bisa beberapa detik), jadi crash di tengah grace
//     meninggalkan status stopping + alasan itu + run masih
//     terbuka. Alasan tersebut DIPERTAHANKAN pada stream dan
//     run-nya ("Dihentikan manual", "Jadwal dihapus", "Restart
//     manual", "Jadwal dinonaktifkan", "Durasi jadwal selesai",
//     dst) — menimpanya jadi "Server berhenti" akan membuat tick
//     boot scheduler me-resume jendela yang barusan sengaja
//     dihentikan. Stopping beralasan "Server berhenti" (crash di
//     tengah shutdown) tetap "Server berhenti" dan jadwal dalam
//     jendelanya boleh dilanjutkan scheduler. Stopping tanpa
//     alasan (data rusak/lama) ditutup "Dihentikan": stop sudah
//     dimulai seseorang, jangan dihidupkan lagi.
//   - Stream starting/live/retrying dan run terbuka lain (termasuk
//     stream terhapus): ditutup 'dihentikan' alasan "Server
//     berhenti" — termasuk run jadwal di tengah jendela, yang
//     sesudah ini dilanjutkan scheduler untuk sisa durasinya
//     (scheduler mengenali alasan ini). Stop manual yang sudah
//     selesai run-nya sudah tertutup beralasan "Dihentikan
//     manual", tidak tersentuh dan tidak dihidupkan lagi; run
//     gagal/selesai/dilewati juga sudah tertutup.
//   - Stream aktif basi ditulis stopped, generasi naik satu
//     (timer/callback generasi lama tidak bisa menghidupkan
//     lagi). Stream failed tetap failed (kegagalan terakhir tetap
//     terlihat, tidak dihidupkan), stopped tidak disentuh.
//
// Wajib dipanggil sekali saat boot, SEBELUM supervisor mana pun
// dibuat (Start/Stop/Snapshot) dan sebelum panel melayani start
// manual / tick scheduler pertama: sesudah ada supervisor, keadaan
// in-memory supervisor itu yang benar dan menulis ulang DB dari
// sini bisa menimpa run yang benar-benar jalan. Panggilan kedua,
// atau panggilan sesudah supervisor lahir / sesudah Shutdown,
// mengembalikan error dan tidak mengubah apa pun.
func (m *Manager) ReconcileBoot() (ReconcileResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ReconcileResult{}, ErrClosed
	}
	if m.reconciled {
		return ReconcileResult{},
			errors.New("reconcile boot sudah pernah dijalankan")
	}
	if len(m.sups) > 0 {
		return ReconcileResult{}, errors.New(
			"reconcile boot harus sebelum stream pertama disentuh " +
				"(supervisor sudah ada)")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := m.db.Begin()
	if err != nil {
		return ReconcileResult{}, fmt.Errorf("reconcile boot: %w", err)
	}
	defer tx.Rollback()

	// Run terbuka milik stream stopping dulu: alasannya alasan
	// stop yang sudah tersimpan, bukan "Server berhenti".
	res, err := tx.Exec(`UPDATE runs SET
		finished_at = ?, result = 'dihentikan',
		error_message = (SELECT CASE
			WHEN TRIM(s.stop_reason) = '' THEN 'Dihentikan'
			ELSE s.stop_reason END
			FROM streams s WHERE s.id = runs.stream_id)
		WHERE result IS NULL AND stream_id IN
			(SELECT id FROM streams WHERE status = 'stopping')`, now)
	if err != nil {
		return ReconcileResult{}, fmt.Errorf("reconcile boot tutup run stopping: %w", err)
	}
	runsClosed, _ := res.RowsAffected()

	// Sisa run terbuka: crash saat starting/live/retrying,
	// shutdown, atau stream-nya sudah terhapus.
	res, err = tx.Exec(`UPDATE runs SET
		finished_at = ?, result = 'dihentikan',
		error_message = 'Server berhenti'
		WHERE result IS NULL`, now)
	if err != nil {
		return ReconcileResult{}, fmt.Errorf("reconcile boot tutup run: %w", err)
	}
	n, _ := res.RowsAffected()
	runsClosed += n

	res, err = tx.Exec(`UPDATE streams SET
		status = 'stopped', generation = generation + 1,
		stop_reason = CASE
			WHEN status = 'stopping' AND TRIM(stop_reason) <> ''
				THEN stop_reason
			WHEN status = 'stopping' THEN 'Dihentikan'
			ELSE 'Server berhenti' END,
		last_stopped_at = ?, updated_at = ?
		WHERE status IN ('starting', 'live', 'stopping', 'retrying')`,
		now, now)
	if err != nil {
		return ReconcileResult{},
			fmt.Errorf("reconcile boot status stream: %w", err)
	}
	streamsStopped, _ := res.RowsAffected()

	if err := tx.Commit(); err != nil {
		return ReconcileResult{}, fmt.Errorf("reconcile boot: %w", err)
	}
	m.reconciled = true
	return ReconcileResult{
		StreamsStopped: streamsStopped,
		RunsClosed:     runsClosed,
	}, nil
}
