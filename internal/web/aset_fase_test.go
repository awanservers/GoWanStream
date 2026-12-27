package web

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// seedAsetFase folder + 3 video (satu dipakai playlist = terkunci)
// + file di disk untuk preview/download.
func seedAsetFase(t *testing.T, e *testEnv) (folderID, bebasID, terkunciID int64) {
	t.Helper()
	res, err := e.db.Exec(`INSERT INTO folders (kind, name) VALUES ('video', 'Ambient')`)
	if err != nil {
		t.Fatal(err)
	}
	folderID, _ = res.LastInsertId()
	dir := filepath.Join(e.dataDir, "assets", "video")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	mk := func(name, disk string, folder any, created string) int64 {
		if err := os.WriteFile(filepath.Join(dir, disk), []byte("isi-"+name), 0o600); err != nil {
			t.Fatal(err)
		}
		res, err := e.db.Exec(
			`INSERT INTO assets (folder_id, kind, name, path, size_bytes, width, height,
			 bitrate, probe_status, readiness, created_at, updated_at)
			 VALUES (?, 'video', ?, ?, 2048, 1920, 1080, 2500000, 'selesai', 'ready', ?, ?)`,
			folder, name, "assets/video/"+disk, created, created)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	bebasID = mk("bebas.mp4", "bebas.mp4", nil, "2026-12-22T00:00:00Z")
	terkunciID = mk("terkunci.mp4", "terkunci.mp4", nil, "2026-12-23T00:00:00Z")
	mk("di-folder.mp4", "difolder.mp4", folderID, "2026-12-21T00:00:00Z")
	if _, err := e.db.Exec(`INSERT INTO playlists (name) VALUES ('Playlist Saya')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(
		`INSERT INTO playlist_items (playlist_id, asset_id, position) VALUES (1, ?, 1)`,
		terkunciID); err != nil {
		t.Fatal(err)
	}
	return folderID, bebasID, terkunciID
}

func TestAsetFileMediaViewSortFolderTerkunci(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	folderID, _, _ := seedAsetFase(t, e)

	// Root grid: folder kartu + File di Luar Folder + badge terkunci.
	resp, body := do(t, c, "GET", e.srv.URL+"/aset?jenis=video&tampilan=grid&urut=terbaru", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET aset grid = %d", resp.StatusCode)
	}
	for _, mau := range []string{
		"folder-card", "Ambient", "1 File", "File di Luar Folder",
		"bebas.mp4", "terkunci.mp4", "TERKUNCI SEDANG DIPAKAI",
		"READY", "1920×1080", "2.5 Mbps", "view-grid",
		"modal-upload", "modal-import", "MULAI UPLOAD", "Mulai Import",
		"aset-check-input", "bulk-form",
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("halaman grid tidak memuat %q", mau)
		}
	}
	if strings.Contains(body, "di-folder.mp4") {
		t.Error("file dalam folder tampil di root")
	}
	// Rename terkunci nonaktif di UI.
	if !strings.Contains(body, "disabled title=\"Terkunci: sedang dipakai\"") {
		t.Error("tombol rename aset terkunci tidak nonaktif")
	}
	// Terbaru: terkunci (23) sebelum bebas (22).
	if strings.Index(body, "terkunci.mp4") > strings.Index(body, "bebas.mp4") {
		t.Error("sort terbaru salah urutan")
	}

	// List + sort nama A-Z.
	_, body = do(t, c, "GET", e.srv.URL+"/aset?jenis=video&tampilan=list&urut=nama-az", nil)
	if !strings.Contains(body, "view-list") ||
		strings.Index(body, "bebas.mp4") > strings.Index(body, "terkunci.mp4") {
		t.Error("view list / sort nama-az salah")
	}
	// Detail.
	_, body = do(t, c, "GET", e.srv.URL+"/aset?jenis=video&tampilan=detail", nil)
	if !strings.Contains(body, "view-detail") || !strings.Contains(body, "Ubah Nama") {
		t.Error("view detail tidak berlabel")
	}
	// Audio tidak punya detail: jatuh ke grid, tombol Dengar.
	_, body = do(t, c, "GET", e.srv.URL+"/aset?jenis=audio&tampilan=detail", nil)
	if !strings.Contains(body, `data-view="grid"`) || strings.Contains(body, `data-view-link="detail"`) {
		t.Error("audio detail harus jatuh ke grid tanpa toggle detail")
	}
	// Search lintas folder.
	_, body = do(t, c, "GET", e.srv.URL+"/aset?jenis=video&cari=di-folder", nil)
	if !strings.Contains(body, "di-folder.mp4") || !strings.Contains(body, "Hasil pencarian") {
		t.Error("search lintas folder gagal")
	}
	// Dalam folder: breadcrumb Kembali + nama + petunjuk drag.
	_, body = do(t, c, "GET",
		e.srv.URL+"/aset?jenis=video&folder="+formatInt(folderID), nil)
	for _, mau := range []string{"← Kembali", "Ambient", "di-folder.mp4",
		"Tarik file ke sini untuk mengeluarkan"} {
		if !strings.Contains(body, mau) {
			t.Errorf("dalam folder tidak memuat %q", mau)
		}
	}
}

func formatInt(n int64) string { return strconv.FormatInt(n, 10) }

func TestAsetBulkRenamePreviewImportWeb(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	folderID, bebasID, terkunciID := seedAsetFase(t, e)
	_, body := do(t, c, "GET", e.srv.URL+"/aset?jenis=video", nil)
	csrf := csrfFrom(t, body)

	// Bulk tanpa CSRF ditolak.
	resp, _ := do(t, c, "POST", e.srv.URL+"/aset/bulk", url.Values{
		"jenis": {"video"}, "aksi": {"hapus"}, "ids": {formatInt(bebasID)},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("bulk tanpa CSRF = %d, mau 403", resp.StatusCode)
	}
	// Bulk pindah bebas+terkunci ke folder: bebas pindah, terkunci
	// dilewati dan dilaporkan namanya.
	resp, _ = do(t, c, "POST", e.srv.URL+"/aset/bulk", url.Values{
		"csrf_token": {csrf}, "jenis": {"video"}, "aksi": {"pindah"},
		"folder_id": {formatInt(folderID)},
		"ids":       {formatInt(bebasID), formatInt(terkunciID)},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("bulk pindah = %d", resp.StatusCode)
	}
	locBulk, _ := url.QueryUnescape(resp.Header.Get("Location"))
	if !strings.Contains(locBulk, "terkunci.mp4") ||
		!strings.Contains(locBulk, "terkunci") {
		t.Errorf("bulk pindah tidak melaporkan yang terkunci: %s", locBulk)
	}
	var inFolder int
	if err := e.db.QueryRow(
		`SELECT COUNT(*) FROM assets WHERE folder_id = ?`, folderID).Scan(&inFolder); err != nil {
		t.Fatal(err)
	}
	if inFolder != 2 {
		t.Errorf("isi folder sesudah bulk pindah = %d, mau 2 (di-folder + bebas)", inFolder)
	}
	// Pindah satuan (jalur drag + modal) aset terkunci ditolak juga.
	resp, _ = do(t, c, "POST", e.srv.URL+"/aset/"+formatInt(terkunciID)+"/pindah",
		url.Values{"csrf_token": {csrf}, "jenis": {"video"},
			"folder_id": {formatInt(folderID)}})
	locDrag, _ := url.QueryUnescape(resp.Header.Get("Location"))
	if !strings.Contains(locDrag, "galat=") || !strings.Contains(locDrag, "terkunci") {
		t.Errorf("pindah satuan terkunci tidak ditolak: %s", locDrag)
	}
	var terkunciFolder any
	if err := e.db.QueryRow(
		`SELECT folder_id FROM assets WHERE id = ?`, terkunciID).Scan(&terkunciFolder); err != nil {
		t.Fatal(err)
	}
	if terkunciFolder != nil {
		t.Errorf("aset terkunci ikut pindah: folder=%v", terkunciFolder)
	}
	// Bulk hapus: bebas terhapus, terkunci dilewati + dilaporkan.
	resp, _ = do(t, c, "POST", e.srv.URL+"/aset/bulk", url.Values{
		"csrf_token": {csrf}, "jenis": {"video"}, "aksi": {"hapus"},
		"ids": {formatInt(bebasID), formatInt(terkunciID)},
	})
	loc := resp.Header.Get("Location")
	if !strings.Contains(loc, "pesan=") || !strings.Contains(loc, "galat=") {
		t.Errorf("bulk hapus redirect tidak melaporkan hasil+yang dilewati: %s", loc)
	}
	var n int
	_ = e.db.QueryRow(`SELECT COUNT(*) FROM assets WHERE id = ?`, terkunciID).Scan(&n)
	if n != 1 {
		t.Error("aset terkunci ikut terhapus bulk web")
	}
	_ = e.db.QueryRow(`SELECT COUNT(*) FROM assets WHERE id = ?`, bebasID).Scan(&n)
	if n != 0 {
		t.Error("aset bebas tidak terhapus bulk web")
	}

	// Rename terkunci ditolak server; rename bebas ekstensi tetap.
	resp, _ = do(t, c, "POST", e.srv.URL+"/aset/"+formatInt(terkunciID)+"/rename",
		url.Values{"csrf_token": {csrf}, "jenis": {"video"}, "nama": {"Baru"}})
	if !strings.Contains(resp.Header.Get("Location"), "galat=") {
		t.Error("rename terkunci tidak ditolak server")
	}
	// Preview inline + download attachment; anon ditolak.
	resp, body = do(t, c, "GET", e.srv.URL+"/aset/"+formatInt(terkunciID)+"/file", nil)
	if resp.StatusCode != http.StatusOK || body != "isi-terkunci.mp4" ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline") {
		t.Errorf("preview file: %d %q %q", resp.StatusCode, body,
			resp.Header.Get("Content-Disposition"))
	}
	resp, _ = do(t, c, "GET", e.srv.URL+"/aset/"+formatInt(terkunciID)+"/file?unduh=1", nil)
	if !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Errorf("download disposition: %q", resp.Header.Get("Content-Disposition"))
	}
	anon := newClient(t)
	resp, _ = do(t, anon, "GET", e.srv.URL+"/aset/"+formatInt(terkunciID)+"/file", nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("file anon = %d, mau 303 login", resp.StatusCode)
	}

	// Import: tanpa CSRF 403, link SSRF ditolak galat, status API.
	resp, _ = do(t, c, "POST", e.srv.URL+"/aset/import", url.Values{
		"jenis": {"video"}, "link": {"https://127.0.0.1/x.mp4"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("import tanpa CSRF = %d, mau 403", resp.StatusCode)
	}
	resp, _ = do(t, c, "POST", e.srv.URL+"/aset/import", url.Values{
		"csrf_token": {csrf}, "jenis": {"video"},
		"link": {"https://169.254.169.254/latest/meta-data/"},
	})
	if !strings.Contains(resp.Header.Get("Location"), "galat=") {
		t.Error("import SSRF metadata tidak ditolak")
	}
	resp, body = do(t, c, "GET", e.srv.URL+"/api/aset/import", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"import"`) {
		t.Errorf("API status import: %d %s", resp.StatusCode, body)
	}
	// Hapus folder berisi ditolak pesan jelas.
	resp, _ = do(t, c, "POST", e.srv.URL+"/aset/folder/"+formatInt(folderID)+"/hapus",
		url.Values{"csrf_token": {csrf}, "jenis": {"video"}})
	loc, _ = url.QueryUnescape(resp.Header.Get("Location"))
	if !strings.Contains(loc, "masih berisi") {
		t.Errorf("hapus folder berisi redirect: %s", loc)
	}
}
