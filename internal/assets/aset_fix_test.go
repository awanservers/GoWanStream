package assets

import (
	"errors"
	"net"
	"strings"
	"testing"
)

// Fixer fase aset: blokir IP tambahan, pesan kuota Drive, kartu
// status import (semua job aktif + dismiss selesai/gagal).

func TestIsPublicIPBlokirTambahan(t *testing.T) {
	blocked := []string{
		"0.0.0.0", "0.1.2.3", // 0.0.0.0/8
		"2001::1", "2001:0:4136:e378:8000:63bf:3fff:fdd2", // Teredo 2001::/32
		"2002::1", "2002:0a00:0001::1", // 6to4 2002::/16
		"100::1", "100::dead:beef", // discard 100::/64
		"2001:2::1", "2001:2:0:1::1", // benchmarking 2001:2::/48
		// yang lama tetap terblokir
		"127.0.0.1", "10.0.0.1", "100.64.1.1", "169.254.169.254",
		"::1", "fe80::1", "fd00::1", "64:ff9b::a00:1",
	}
	for _, s := range blocked {
		if isPublicIP(net.ParseIP(s)) {
			t.Errorf("isPublicIP(%s) = true, mau terblokir", s)
		}
	}
	public := []string{
		"8.8.8.8", "93.184.216.34", "1.1.1.1",
		"2606:4700:4700::1111", "2001:4860:4860::8888",
	}
	for _, s := range public {
		if !isPublicIP(net.ParseIP(s)) {
			t.Errorf("isPublicIP(%s) = false, mau publik", s)
		}
	}
	if isPublicIP(nil) {
		t.Error("isPublicIP(nil) = true")
	}
}

func TestImportKuotaDrivePesanJelas(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeMarker()
	srv := serverImportPalsu(t)
	ts.izinkanServerTes(srv)

	// Halaman kuota Drive datang sebagai 403 HTML "too many users":
	// pesan job menyebut kuota + coba besok, bukan HTTP 403 mentah.
	job, err := ts.store.StartImport(
		"https://drive.google.com/file/d/fileKuota12345/view", nil)
	if err != nil {
		t.Fatal(err)
	}
	job = ts.tungguImport(t, job.ID)
	if job.Status != "gagal" ||
		!strings.Contains(job.Message, "Kuota unduh Google Drive") ||
		!strings.Contains(job.Message, "besok") {
		t.Errorf("job kuota Drive: %+v, mau gagal berpesan kuota/coba besok", job)
	}
	if n := ts.countRows(t, "assets"); n != 0 {
		t.Errorf("aset masuk dari halaman kuota: %d", n)
	}
	// Varian HTML 200 juga dikenali detektor yang sama.
	if err := driveQuotaError([]byte(
		"Too many users have viewed or downloaded this file recently")); err == nil ||
		!strings.Contains(err.Error(), "Kuota") {
		t.Errorf("driveQuotaError 200: %v", err)
	}
	if err := driveQuotaError([]byte("<html>halaman biasa</html>")); err != nil {
		t.Errorf("driveQuotaError halaman biasa: %v, mau nil", err)
	}
}

func TestImportDisplaySemuaAktifDanDismiss(t *testing.T) {
	ts := newTestStore(t)
	db := ts.store.db
	mk := func(url, status string) int64 {
		res, err := db.Exec(
			`INSERT INTO import_jobs (url, status) VALUES (?, ?)`, url, status)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	// Job aktif paling tua, tertimbun 6 job selesai lebih baru:
	// daftar 5 terakhir lama akan menghilangkannya dari polling.
	aktifID := mk("https://drive.google.com/file/d/aktif-lama", "jalan")
	var selesaiIDs []int64
	for i := 0; i < 6; i++ {
		selesaiIDs = append(selesaiIDs,
			mk("https://example.com/selesai-"+string(rune('a'+i))+".mp4", "selesai"))
	}
	gagalID := mk("https://example.com/gagal.mp4", "gagal")

	jobs, err := ts.store.ListImportJobsDisplay()
	if err != nil {
		t.Fatal(err)
	}
	// Semua aktif (1) + selesai/gagal belum ditutup maks 5.
	if len(jobs) != 6 {
		t.Fatalf("ListImportJobsDisplay = %d job, mau 6: %+v", len(jobs), jobs)
	}
	if jobs[0].ID != aktifID {
		t.Errorf("job aktif lama tidak di depan/tidak tampil: %+v", jobs)
	}
	// Selesai tertua (ke-6 dari belakang) tidak ikut tampil.
	for _, j := range jobs {
		if j.ID == selesaiIDs[0] {
			t.Errorf("selesai tertua ikut tampil melewati batas 5: %+v", jobs)
		}
	}

	// Dismiss selesai/gagal berhasil dan hilang dari tampilan;
	// dismiss aktif / dobel / tidak ada ditolak ErrNotFound.
	if err := ts.store.DismissImportJob(gagalID); err != nil {
		t.Fatalf("dismiss gagal: %v", err)
	}
	if err := ts.store.DismissImportJob(gagalID); !errors.Is(err, ErrNotFound) {
		t.Errorf("dismiss dobel err=%v, mau ErrNotFound", err)
	}
	if err := ts.store.DismissImportJob(aktifID); !errors.Is(err, ErrNotFound) {
		t.Errorf("dismiss aktif err=%v, mau ErrNotFound", err)
	}
	if err := ts.store.DismissImportJob(99999); !errors.Is(err, ErrNotFound) {
		t.Errorf("dismiss tidak ada err=%v, mau ErrNotFound", err)
	}
	jobs, _ = ts.store.ListImportJobsDisplay()
	for _, j := range jobs {
		if j.ID == gagalID {
			t.Errorf("job yang ditutup masih tampil: %+v", jobs)
		}
	}
	// Sesudah satu ditutup, selesai berikutnya (ke-5 dari belakang
	// yang tadinya tertahan batas) naik tampil.
	found := false
	for _, j := range jobs {
		if j.ID == selesaiIDs[1] {
			found = true
		}
	}
	if !found {
		t.Errorf("selesai berikutnya tidak naik sesudah dismiss: %+v", jobs)
	}
}
