package engine

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/awanservers/GoWanStream/internal/db"
	"github.com/awanservers/GoWanStream/internal/destinations"
)

// Tes reconcile boot murni DB (tanpa ffmpeg): keadaan basi persis
// seperti sesudah server mati mendadak / restart.
func TestReconcileBootMembersihkanStatusDanRunBasi(t *testing.T) {
	dataDir := t.TempDir()
	database, err := db.Open(filepath.Join(dataDir, "gowanstream.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	seed := []string{
		`INSERT INTO assets (id, kind, name, path)
		 VALUES (1, 'video', 'ambient.mp4', 'assets/video/ambient.mp4')`,
		`INSERT INTO destinations (id, name, rtmp_url)
		 VALUES (1, 'YouTube', 'rtmp://127.0.0.1/live')`,
		// Stream per status: live/starting/retrying/stopping basi,
		// failed dan stopped keadaan akhir yang jujur.
		`INSERT INTO streams (id, name, asset_id, destination_id, status, generation, owner)
		 VALUES (1, 'Live Basi', 1, 1, 'live', 7, 'manual')`,
		`INSERT INTO streams (id, name, asset_id, destination_id, status, generation, owner)
		 VALUES (2, 'Starting Basi', 1, 1, 'starting', 3, 'jadwal')`,
		`INSERT INTO streams (id, name, asset_id, destination_id, status, generation, owner)
		 VALUES (3, 'Retrying Basi', 1, 1, 'retrying', 5, 'manual')`,
		`INSERT INTO streams (id, name, asset_id, destination_id, status, generation, owner)
		 VALUES (4, 'Stopping Basi', 1, 1, 'stopping', 2, 'manual')`,
		`INSERT INTO streams (id, name, asset_id, destination_id, status, generation, owner, stop_reason)
		 VALUES (5, 'Gagal', 1, 1, 'failed', 9, 'manual', 'koneksi RTMP putus')`,
		`INSERT INTO streams (id, name, asset_id, destination_id, status, generation, owner, stop_reason)
		 VALUES (6, 'Stop Manual', 1, 1, 'stopped', 4, 'jadwal', 'Dihentikan manual')`,
		`INSERT INTO schedules (id, stream_id, kind, start_time, duration_minutes)
		 VALUES (1, 2, 'harian', '19:00', 120)`,
		// Run terbuka basi: manual, jadwal, dan stream terhapus.
		`INSERT INTO runs (id, stream_id, stream_name, owner, started_at)
		 VALUES (1, 1, 'Live Basi', 'manual', '2026-12-22T10:00:00Z')`,
		`INSERT INTO runs (id, stream_id, stream_name, schedule_id, owner, started_at)
		 VALUES (2, 2, 'Starting Basi', 1, 'jadwal', '2026-12-22T12:00:00Z')`,
		`INSERT INTO runs (id, stream_id, stream_name, owner, started_at)
		 VALUES (3, NULL, 'Sudah Dihapus', 'manual', '2026-12-22T09:00:00Z')`,
		// Run yang sudah berakhir: tidak boleh disentuh reconcile.
		`INSERT INTO runs (id, stream_id, stream_name, owner, started_at, finished_at, result, error_message)
		 VALUES (4, 5, 'Gagal', 'manual', '2026-12-22T08:00:00Z', '2026-12-22T08:05:00Z', 'gagal', 'koneksi RTMP putus')`,
		`INSERT INTO runs (id, stream_id, stream_name, schedule_id, owner, started_at, finished_at, result, error_message)
		 VALUES (5, 6, 'Stop Manual', 1, 'jadwal', '2026-12-22T12:00:00Z', '2026-12-22T12:30:00Z', 'dihentikan', 'Dihentikan manual')`,
		`INSERT INTO runs (id, stream_id, stream_name, owner, started_at, finished_at, result, error_message)
		 VALUES (6, 6, 'Stop Manual', 'manual', '2026-12-22T07:00:00Z', '2026-12-22T08:00:00Z', 'selesai', '')`,
	}
	for _, q := range seed {
		if _, err := database.Exec(q); err != nil {
			t.Fatalf("seed: %v\n%s", err, q)
		}
	}
	cipher, err := destinations.NewCipher("secret-tes-reconcile-123", dataDir)
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := New(database, dataDir, destinations.NewStore(database, cipher),
		Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown(context.Background())

	res, err := mgr.ReconcileBoot()
	if err != nil {
		t.Fatalf("ReconcileBoot: %v", err)
	}
	if res.StreamsStopped != 4 || res.RunsClosed != 3 {
		t.Fatalf("hasil reconcile = %+v, mau 4 stream / 3 run", res)
	}

	type streamRow struct {
		status     string
		generation int64
		reason     string
	}
	wantStreams := map[int64]streamRow{
		1: {"stopped", 8, "Server berhenti"},
		2: {"stopped", 4, "Server berhenti"},
		3: {"stopped", 6, "Server berhenti"},
		// Stopping tanpa alasan tersimpan: stop sudah dimulai,
		// bukan Server berhenti (tidak boleh di-resume).
		4: {"stopped", 3, "Dihentikan"},
		// Failed tetap failed + alasannya; tidak dihidupkan,
		// generasi tidak naik.
		5: {"failed", 9, "koneksi RTMP putus"},
		// Stop manual tetap persis; reconcile tidak menimpanya
		// jadi "Server berhenti" (scheduler membedakan keduanya).
		6: {"stopped", 4, "Dihentikan manual"},
	}
	for id, want := range wantStreams {
		var got streamRow
		if err := database.QueryRow(`SELECT status, generation, stop_reason
			FROM streams WHERE id = ?`, id).
			Scan(&got.status, &got.generation, &got.reason); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("stream %d = %+v, mau %+v", id, got, want)
		}
	}

	type runRow struct {
		result   string
		reason   string
		finished string
	}
	wantRuns := map[int64]runRow{
		1: {"dihentikan", "Server berhenti", ""}, // finished terisi, dicek di bawah
		2: {"dihentikan", "Server berhenti", ""},
		3: {"dihentikan", "Server berhenti", ""},
		4: {"gagal", "koneksi RTMP putus", "2026-12-22T08:05:00Z"},
		5: {"dihentikan", "Dihentikan manual", "2026-12-22T12:30:00Z"},
		6: {"selesai", "", "2026-12-22T08:00:00Z"},
	}
	for id, want := range wantRuns {
		var got runRow
		if err := database.QueryRow(`SELECT COALESCE(result, ''),
			error_message, COALESCE(finished_at, '')
			FROM runs WHERE id = ?`, id).
			Scan(&got.result, &got.reason, &got.finished); err != nil {
			t.Fatal(err)
		}
		if got.result != want.result || got.reason != want.reason {
			t.Errorf("run %d = %+v, mau result %q alasan %q",
				id, got, want.result, want.reason)
		}
		if want.finished != "" && got.finished != want.finished {
			t.Errorf("run %d finished_at = %q, mau tetap %q",
				id, got.finished, want.finished)
		}
		if want.finished == "" {
			if _, err := time.Parse(time.RFC3339, got.finished); err != nil {
				t.Errorf("run %d finished_at = %q, mau RFC3339 terisi",
					id, got.finished)
			}
		}
	}
	// Tidak ada run terbuka yatim tersisa.
	var open int
	if err := database.QueryRow(
		`SELECT COUNT(*) FROM runs WHERE result IS NULL`).Scan(&open); err != nil {
		t.Fatal(err)
	}
	if open != 0 {
		t.Errorf("run terbuka tersisa %d, mau 0", open)
	}
	// Snapshot sesudah reconcile jujur stopped/failed.
	if snap, err := mgr.Snapshot(1); err != nil ||
		snap.Status != StatusStopped || snap.Generation != 8 {
		t.Errorf("snapshot live basi = %+v, %v", snap, err)
	}
	if snap, err := mgr.Snapshot(5); err != nil ||
		snap.Status != StatusFailed {
		t.Errorf("snapshot gagal = %+v, %v", snap, err)
	}
	// Reconcile kedua ditolak, tidak mengubah apa pun.
	if _, err := mgr.ReconcileBoot(); err == nil {
		t.Error("ReconcileBoot kedua harus error")
	}
}

// Reconcile sesudah supervisor lahir ditolak: keadaan in-memory
// supervisor yang benar, DB tidak boleh ditulis ulang dari belakang.
func TestReconcileBootSesudahSupervisorDitolak(t *testing.T) {
	dataDir := t.TempDir()
	database, err := db.Open(filepath.Join(dataDir, "gowanstream.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO assets (id, kind, name, path)
		 VALUES (1, 'video', 'a.mp4', 'assets/video/a.mp4')`,
		`INSERT INTO destinations (id, name, rtmp_url)
		 VALUES (1, 'Tujuan', 'rtmp://127.0.0.1/live')`,
		`INSERT INTO streams (id, name, asset_id, destination_id, status)
		 VALUES (1, 'Stream', 1, 1, 'live')`,
	} {
		if _, err := database.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	cipher, err := destinations.NewCipher("secret-tes-reconcile-123", dataDir)
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := New(database, dataDir, destinations.NewStore(database, cipher),
		Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown(context.Background())
	if _, err := mgr.Snapshot(1); err != nil { // supervisor lahir
		t.Fatal(err)
	}
	if _, err := mgr.ReconcileBoot(); err == nil {
		t.Fatal("reconcile sesudah supervisor harus error")
	}
	var status string
	if err := database.QueryRow(
		`SELECT status FROM streams WHERE id = 1`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "live" {
		t.Errorf("status DB berubah jadi %q padahal reconcile ditolak", status)
	}
}

// Mayor Task 9: crash persis saat stopping (stop_reason sudah
// tersimpan supervisor sebelum killProc grace, run masih terbuka)
// tidak boleh menelan alasan stop itu jadi "Server berhenti" —
// kalau ditelan, tick boot me-resume jendela yang barusan di-stop
// manual / jadwalnya dihapus / di-restart manual. "Server
// berhenti" hanya untuk starting/live/retrying dan stopping yang
// alasannya memang shutdown server.
func TestReconcileBootCrashSaatStoppingPertahankanAlasan(t *testing.T) {
	dataDir := t.TempDir()
	database, err := db.Open(filepath.Join(dataDir, "gowanstream.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	seed := []string{
		`INSERT INTO assets (id, kind, name, path)
		 VALUES (1, 'video', 'ambient.mp4', 'assets/video/ambient.mp4')`,
		`INSERT INTO destinations (id, name, rtmp_url)
		 VALUES (1, 'YouTube', 'rtmp://127.0.0.1/live')`,
	}
	// status, stop_reason tersimpan, alasan akhir yang diharapkan
	// pada stream + run terbukanya sesudah reconcile.
	cases := []struct {
		status string
		reason string
		want   string
	}{
		{"stopping", "Dihentikan manual", "Dihentikan manual"},
		{"stopping", "Jadwal dihapus", "Jadwal dihapus"},
		{"stopping", "Restart manual", "Restart manual"},
		{"stopping", "Jadwal dinonaktifkan", "Jadwal dinonaktifkan"},
		{"stopping", "Durasi jadwal selesai", "Durasi jadwal selesai"},
		// Crash di tengah shutdown server: tetap Server berhenti
		// (jadwal dalam jendela boleh dilanjutkan).
		{"stopping", "Server berhenti", "Server berhenti"},
		// Stopping tanpa alasan (data rusak/lama): stop sudah
		// dimulai seseorang, jangan dihidupkan lagi sebagai
		// Server berhenti.
		{"stopping", "", "Dihentikan"},
		// Kontrol crash biasa: Server berhenti.
		{"live", "", "Server berhenti"},
		{"starting", "", "Server berhenti"},
		// Retrying stop_reason-nya penyebab kegagalan attempt,
		// bukan maksud stop: tetap Server berhenti.
		{"retrying", "koneksi RTMP putus", "Server berhenti"},
	}
	for i, tc := range cases {
		id := i + 1
		seed = append(seed,
			`INSERT INTO streams (id, name, asset_id, destination_id, status, generation, owner, stop_reason)
			 VALUES (`+strconv.Itoa(id)+`, 'Stream `+strconv.Itoa(id)+`', 1, 1, '`+tc.status+`', 2, 'jadwal', '`+tc.reason+`')`,
			`INSERT INTO runs (id, stream_id, stream_name, owner, started_at)
			 VALUES (`+strconv.Itoa(id)+`, `+strconv.Itoa(id)+`, 'Stream `+strconv.Itoa(id)+`', 'jadwal', '2026-12-22T10:00:00Z')`,
		)
	}
	for _, q := range seed {
		if _, err := database.Exec(q); err != nil {
			t.Fatalf("seed: %v\n%s", err, q)
		}
	}
	cipher, err := destinations.NewCipher("secret-tes-reconcile-123", dataDir)
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := New(database, dataDir, destinations.NewStore(database, cipher),
		Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown(context.Background())

	res, err := mgr.ReconcileBoot()
	if err != nil {
		t.Fatalf("ReconcileBoot: %v", err)
	}
	if res.StreamsStopped != int64(len(cases)) ||
		res.RunsClosed != int64(len(cases)) {
		t.Fatalf("hasil reconcile = %+v, mau %d/%d",
			res, len(cases), len(cases))
	}
	for i, tc := range cases {
		id := int64(i + 1)
		var status, streamReason, runResult, runReason string
		var generation int64
		if err := database.QueryRow(`SELECT status, generation, stop_reason
			FROM streams WHERE id = ?`, id).
			Scan(&status, &generation, &streamReason); err != nil {
			t.Fatal(err)
		}
		if status != "stopped" || generation != 3 ||
			streamReason != tc.want {
			t.Errorf("stream %d (%s/%q) = %q gen %d alasan %q, mau stopped gen 3 %q",
				id, tc.status, tc.reason, status, generation,
				streamReason, tc.want)
		}
		if err := database.QueryRow(`SELECT COALESCE(result, ''),
			error_message FROM runs WHERE id = ?`, id).
			Scan(&runResult, &runReason); err != nil {
			t.Fatal(err)
		}
		if runResult != "dihentikan" || runReason != tc.want {
			t.Errorf("run %d (%s/%q) = %q/%q, mau dihentikan/%q",
				id, tc.status, tc.reason, runResult, runReason, tc.want)
		}
	}
}
