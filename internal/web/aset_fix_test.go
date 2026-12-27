package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Fixer fase aset M2: load-more offset menjangkau file ke-601+
// (dulu mentok cap 600 padahal HasMore tetap true).
func TestAsetLoadMoreOffsetLebihDari600(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	const total = 650
	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < total; i++ {
		created := base.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)
		if _, err := tx.Exec(
			`INSERT INTO assets (kind, name, path, size_bytes, probe_status,
			 readiness, created_at, updated_at)
			 VALUES ('video', ?, ?, 100, 'selesai', 'ready', ?, ?)`,
			fmt.Sprintf("file-%03d.mp4", i),
			fmt.Sprintf("assets/video/file-%03d.mp4", i), created, created); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	// Chunk pertama: 60 kartu, load-more ke mulai=60, hitungan jujur.
	resp, body := do(t, c, "GET", e.srv.URL+"/aset?jenis=video&urut=terlama", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET aset = %d", resp.StatusCode)
	}
	if n := strings.Count(body, "aset-card"); n < 60 {
		t.Errorf("chunk pertama kartu=%d, mau >=60", n)
	}
	for _, mau := range []string{"mulai=60", "(60 dari 650)", "file-000.mp4"} {
		if !strings.Contains(body, mau) {
			t.Errorf("chunk pertama tidak memuat %q", mau)
		}
	}
	if strings.Contains(body, "file-649.mp4") {
		t.Error("chunk pertama sudah memuat file terakhir (render tidak per chunk)")
	}

	// Chunk melewati 600: file 601-650 terjangkau, tidak ada
	// load-more lagi sesudahnya (HasMore jujur false di ekor).
	resp, body = do(t, c, "GET",
		e.srv.URL+"/aset?jenis=video&urut=terlama&mulai=600", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET mulai=600 = %d", resp.StatusCode)
	}
	for _, mau := range []string{"file-600.mp4", "file-649.mp4"} {
		if !strings.Contains(body, mau) {
			t.Errorf("chunk mulai=600 tidak memuat %q (file 601+ tak terjangkau)", mau)
		}
	}
	if strings.Contains(body, `id="load-more"`) {
		t.Error("chunk terakhir masih menawarkan load-more")
	}

	// Fragmen append: hanya kartu + header chunk berikutnya.
	resp, body = do(t, c, "GET",
		e.srv.URL+"/aset?jenis=video&urut=terlama&mulai=60&fragmen=1", nil)
	if resp.StatusCode != http.StatusOK ||
		resp.Header.Get("X-Aset-Has-More") != "1" ||
		resp.Header.Get("X-Aset-Next-Mulai") != "120" ||
		resp.Header.Get("X-Aset-Shown") != "120" ||
		resp.Header.Get("X-Aset-Total") != "650" {
		t.Errorf("fragmen mulai=60: status=%d header=%v", resp.StatusCode, resp.Header)
	}
	if !strings.Contains(body, "file-060.mp4") || strings.Contains(body, "sidebar") {
		t.Error("fragmen harus berisi kartu chunk itu saja tanpa layout")
	}
	resp, body = do(t, c, "GET",
		e.srv.URL+"/aset?jenis=video&urut=terlama&mulai=600&fragmen=1", nil)
	if resp.Header.Get("X-Aset-Has-More") != "0" ||
		resp.Header.Get("X-Aset-Shown") != "650" ||
		!strings.Contains(body, "file-649.mp4") {
		t.Errorf("fragmen terakhir: header=%v", resp.Header)
	}

	// mulai melewati akhir mundur ke chunk terakhir, bukan kosong.
	_, body = do(t, c, "GET",
		e.srv.URL+"/aset?jenis=video&urut=terlama&mulai=9999", nil)
	if !strings.Contains(body, "file-649.mp4") {
		t.Error("mulai melewati akhir tidak mundur ke chunk terakhir")
	}
}

// Kartu status import: job aktif lama tetap tampil + polling aktif
// walau tertimbun job selesai lebih baru; job selesai bisa ditutup,
// job aktif tidak.
func TestAsetImportStatusAktifLamaDanDismiss(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	mk := func(url, status string) int64 {
		res, err := e.db.Exec(
			`INSERT INTO import_jobs (url, status, message) VALUES (?, ?, 'catatan')`,
			url, status)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	aktifID := mk("https://drive.google.com/file/d/aktif-lama-sekali", "jalan")
	var selesaiID int64
	for i := 0; i < 6; i++ {
		selesaiID = mk(fmt.Sprintf("https://example.com/selesai-%d.mp4", i), "selesai")
	}

	_, body := do(t, c, "GET", e.srv.URL+"/aset?jenis=video", nil)
	if !strings.Contains(body, "aktif-lama-sekali") ||
		!strings.Contains(body, `data-active="1"`) {
		t.Error("job aktif lama tidak tampil / polling tidak aktif")
	}
	csrf := csrfFrom(t, body)

	// API polling juga memuat job aktif lama itu.
	_, body = do(t, c, "GET", e.srv.URL+"/api/aset/import", nil)
	if !strings.Contains(body, `"jalan"`) {
		t.Errorf("API import tidak memuat job aktif lama: %s", body)
	}

	// Tutup job selesai terbaru: hilang dari kartu.
	resp, _ := do(t, c, "POST",
		e.srv.URL+"/aset/import/"+formatInt(selesaiID)+"/tutup",
		url.Values{"csrf_token": {csrf}, "jenis": {"video"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("dismiss selesai = %d", resp.StatusCode)
	}
	_, body = do(t, c, "GET", e.srv.URL+"/aset?jenis=video", nil)
	if strings.Contains(body, "selesai-5.mp4") {
		t.Error("job selesai yang ditutup masih tampil di kartu")
	}
	// Job aktif tidak bisa ditutup.
	resp, _ = do(t, c, "POST",
		e.srv.URL+"/aset/import/"+formatInt(aktifID)+"/tutup",
		url.Values{"csrf_token": {csrf}, "jenis": {"video"}})
	if !strings.Contains(resp.Header.Get("Location"), "galat=") {
		t.Error("dismiss job aktif tidak ditolak")
	}
	_, body = do(t, c, "GET", e.srv.URL+"/aset?jenis=video", nil)
	if !strings.Contains(body, "aktif-lama-sekali") {
		t.Error("job aktif hilang sesudah percobaan dismiss")
	}
	// Tanpa CSRF ditolak.
	resp, _ = do(t, c, "POST",
		e.srv.URL+"/aset/import/"+formatInt(selesaiID)+"/tutup",
		url.Values{"jenis": {"video"}})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("dismiss tanpa CSRF = %d, mau 403", resp.StatusCode)
	}
}
