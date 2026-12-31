package web

import (
	"net/http"
	"strings"
	"testing"
)

// Rombak UI sesuai panel acuan (audit 2026-12-26): shell topbar +
// sidebar Kecilkan + profil bawah, tab underline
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
			`<a href="/" class="active" title="Beranda" aria-current="page">`, "Status Stream", "Akses Cepat",
			"Penggunaan Disk", "/static/shell.js",
		},
		"/aset": {
			"tabs-underline",
			`class="tab active" aria-current="page">Video`, `>Audio <span`, `>Gambar <span`,
			"data-open-upload", "UPLOAD", "GDRIVE", "Folder Baru",
			"view-toggle", "File di Luar Folder", "modal-upload", "modal-import",
			`id="aset-cari"`, `id="aset-urut"`, `<a href="/aset" class="active" title="Aset" aria-current="page">`,
		},
		"/aset?jenis=audio":  {`class="tab active" aria-current="page">Audio`, "Upload Audio"},
		"/aset?jenis=gambar": {`class="tab active" aria-current="page">Gambar`, "Upload Gambar"},
		"/playlist": {
			`class="pill-tab active" aria-current="page">Video Playlist`,
			`<a href="/playlist" class="active" title="Playlist" aria-current="page">`,
		},
		"/live":       {`<a href="/live" class="active" title="Live" aria-current="page">`},
		"/jadwal":     {`<a href="/live" class="active" title="Live" aria-current="page">`},
		"/riwayat":    {`<a href="/live" class="active" title="Live" aria-current="page">`},
		"/pengaturan": {"js-tabs", `<a href="/pengaturan" class="active" aria-current="page">`},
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
		// Jadwal/Riwayat hanya tab di menu Live, tanpa menu
		// sidebar/bottom-nav sendiri.
		for _, s := range []string{"menu-", "kind-", "info-", "segmented", "logout-btn"} {
			if strings.Contains(body, s) {
				t.Errorf("GET %s masih memuat menu sidebar %q", path, s)
			}
		}
		// Profil bawah sidebar: avatar + username + menu
		// Pengaturan/Keluar; topbar tanpa tombol keluar.
		for _, s := range []string{"profil-avatar", "profil-meta", "profil-nama", "profil-versi", "profil-chevron", "profil-menu", "profil-keluar", "/static/app.css?v="} {
			if !strings.Contains(body, s) {
				t.Errorf("GET %s tidak memuat profil %q", path, s)
			}
		}
		if strings.Contains(body, `class="accent-`) {
			t.Errorf("GET %s masih memuat kelas aksen per menu", path)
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

	// Aset tanpa penanda versi tidak disimpan lama (CSS lama +
	// HTML baru merusak tampilan); ber-penanda versi immutable.
	resp, _ = do(t, c, "GET", e.srv.URL+"/static/app.css", nil)
	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("app.css tanpa versi Cache-Control = %q, mau no-cache", got)
	}
	resp, body = do(t, c, "GET", e.srv.URL+"/", nil)
	i := strings.Index(body, "/static/app.css?v=")
	if i < 0 {
		t.Fatalf("beranda tanpa app.css ber-penanda versi")
	}
	versi := body[i+len("/static/app.css?v="):]
	versi = versi[:strings.Index(versi, `"`)]
	resp, _ = do(t, c, "GET", e.srv.URL+"/static/app.css?v="+versi, nil)
	if got := resp.Header.Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Errorf("app.css ber-versi Cache-Control = %q, mau immutable", got)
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

// Bookmark lama segmented File Media/Koleksi tetap mengarah menu
// yang benar.
func TestRedirectViewLama(t *testing.T) {
	e := newBerandaEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	for path, mau := range map[string]string{
		"/aset?view=koleksi":   "/playlist",
		"/playlist?view=file":  "/aset",
		"/playlist?view=media": "/aset",
	} {
		resp, _ := do(t, c, "GET", e.srv.URL+path, nil)
		if resp.StatusCode != http.StatusSeeOther {
			t.Errorf("GET %s = %d, mau 303", path, resp.StatusCode)
		}
		if loc := resp.Header.Get("Location"); loc != mau {
			t.Errorf("GET %s Location %q, mau %q", path, loc, mau)
		}
	}
}

// H1 tiap menu cocok nama menu sidebar (Playlist bukan Aset),
// termasuk route lama /jadwal dan /riwayat yang masuk menu Live.
func TestH1SemuaMenuCocokSidebar(t *testing.T) {
	e := newBerandaEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	for path, h1 := range map[string]string{
		"/":            "Beranda",
		"/aset":        "Aset",
		"/playlist":    "Playlist",
		"/live":        "Live",
		"/jadwal":      "Live",
		"/riwayat":     "Live",
		"/youtube-api": "YouTube API",
		"/pengaturan":  "Pengaturan",
	} {
		resp, body := do(t, c, "GET", e.srv.URL+path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d", path, resp.StatusCode)
		}
		if !strings.Contains(body, "</span>"+h1+"</h1>") {
			t.Errorf("GET %s H1 bukan %q", path, h1)
		}
		if !strings.Contains(body, "<title>"+h1+" — GoWanStream</title>") {
			t.Errorf("GET %s title bukan %q", path, h1)
		}
	}
}
