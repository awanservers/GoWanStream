package web

import (
	"net/http"
	"strings"
	"testing"
)

// Rombak UI sesuai panel acuan (audit 2026-12-26): shell topbar +
// sidebar Kecilkan, segmented File Media/Koleksi, tab underline
// aset, pill tab playlist, tab pengaturan, login gradasi. Fungsi
// tidak berubah; tes ini mengunci penanda tampilannya saja.
func TestUIPanelShellDanHalaman(t *testing.T) {
	e := newBerandaEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)

	halaman := map[string][]string{
		"/": {
			`class="topbar"`, "Timezone Server:", "WIB", "Server Aktif",
			"data-clock", `id="sidebar-toggle"`, "Kecilkan",
			"menu-beranda active", "Status Stream", "Akses Cepat",
			"Penggunaan Disk", "/static/shell.js",
		},
		"/aset": {
			"segmented", "File Media", "Koleksi", "tabs-underline",
			"tab-video active", "tab-audio", "tab-gambar",
			"data-open-upload", "UPLOAD", "GDRIVE", "Folder Baru",
			"view-toggle", "File di Luar Folder", "modal-upload", "modal-import",
			`id="aset-cari"`, `id="aset-urut"`, "menu-aset active",
		},
		"/aset?jenis=audio":  {"tab-audio active", "kind-audio", "Upload Audio"},
		"/aset?jenis=gambar": {"tab-gambar active", "kind-gambar", "Upload Gambar"},
		"/playlist": {
			"segmented", "seg-indigo active", "pill-tab pill-video active",
			"Video Playlist", "menu-playlist active",
		},
		"/live":       {"menu-live active"},
		"/jadwal":     {"menu-jadwal active"},
		"/riwayat":    {"menu-riwayat active"},
		"/pengaturan": {"js-tabs", "menu-pengaturan active"},
	}
	for path, mau := range halaman {
		resp, body := do(t, c, "GET", e.srv.URL+path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d", path, resp.StatusCode)
		}
		for _, s := range mau {
			if !strings.Contains(body, s) {
				t.Errorf("GET %s tidak memuat %q", path, s)
			}
		}
		// Tanpa blok profil bawah sidebar gaya lama.
		if strings.Contains(body, "side-user") {
			t.Errorf("GET %s masih memuat blok profil sidebar lama", path)
		}
	}

	// shell.js terlayani (collapse persisten + jam berdetak).
	resp, body := do(t, c, "GET", e.srv.URL+"/static/shell.js", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /static/shell.js = %d", resp.StatusCode)
	}
	for _, s := range []string{"sidebar-collapsed", "localStorage", "setInterval"} {
		if !strings.Contains(body, s) {
			t.Errorf("shell.js tidak memuat %q", s)
		}
	}

	// Login gaya panel acuan: kartu putih + tombol biru auth.
	anon := newClient(t)
	resp, body = do(t, anon, "GET", e.srv.URL+"/login", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /login = %d", resp.StatusCode)
	}
	for _, s := range []string{"auth-card", "btn-auth", "name-a", "name-b"} {
		if !strings.Contains(body, s) {
			t.Errorf("login tidak memuat %q", s)
		}
	}
}

func TestTimezoneLabel(t *testing.T) {
	for tz, mau := range map[string]string{
		"Asia/Jakarta":   "WIB",
		"Asia/Pontianak": "WIB",
		"Asia/Makassar":  "WITA",
		"Asia/Jayapura":  "WIT",
	} {
		if got := timezoneLabel(tz); got != mau {
			t.Errorf("timezoneLabel(%q) = %q, mau %q", tz, got, mau)
		}
	}
}

// Minor: upload thumbnail grup tidak menawarkan BMP (format itu
// ditolak YouTube API dan validasi grup); accept + hint hanya
// format yang diterima.
func TestUploadThumbnailTanpaBMP(t *testing.T) {
	raw, err := assetsFS.ReadFile("templates/playlist.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(raw)
	if strings.Contains(html, ".bmp") || strings.Contains(html, "BMP") {
		t.Error("playlist.html masih menawarkan BMP untuk thumbnail")
	}
	if !strings.Contains(html, `accept=".jpg,.jpeg,.png,.webp,.gif"`) {
		t.Error("accept upload thumbnail harus JPG/PNG/WEBP/GIF saja")
	}
	if !strings.Contains(html, "JPG/PNG/WEBP/GIF, maksimal") {
		t.Error("hint upload thumbnail harus menyebut JPG/PNG/WEBP/GIF saja")
	}
}
