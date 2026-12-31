package web

import (
	"regexp"
	"strings"
	"testing"
)

// tanpaBantuan membuang isi popover bantuan (?) dari HTML, menyisakan
// yang benar-benar tampil di halaman utama.
func tanpaBantuan(body string) string {
	re := regexp.MustCompile(`(?s)<div class="alert help-body">.*?</details>`)
	return re.ReplaceAllString(body, "")
}

// Keterangan panjang menu/modal disembunyikan di balik ikon bantuan
// (?) yang tertutup default; isinya tidak dibuang, judul/status/
// form tetap tampil, keterangan pendek sebaris tetap tampil.
func TestBantuanKeteranganPanjang(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)

	_, body := do(t, c, "GET", e.srv.URL+"/youtube-api", nil)
	if n := strings.Count(body, `<details class="help">`); n < 4 {
		t.Errorf("bantuan YouTube API = %d, mau >= 4 (deskripsi, kredensial, redirect, kuota)", n)
	}
	if strings.Contains(body, `<details class="help" open`) {
		t.Error("bantuan harus tertutup default")
	}
	// Judul, status, redirect URI + Salin, form tetap tampil.
	tampil := tanpaBantuan(body)
	for _, mau := range []string{
		"Kredensial Google", "Belum disimpan", "Redirect URI panel ini",
		"Salin", "Input manual", "Upload JSON client_secret",
		"Tautkan channel untuk siaran YouTube otomatis.",
		// Keterangan pendek sebaris tetap tampil.
		"Kosong hanya boleh bila client ID tidak berubah.",
	} {
		if !strings.Contains(tampil, mau) {
			t.Errorf("halaman YouTube API tidak menampilkan %q", mau)
		}
	}
	// Keterangan panjang hanya di dalam bantuan, isinya utuh.
	for _, panjang := range []string{
		"Panel memakai OAuth client milikmu sendiri",
		"redirect_uri_mismatch",
		"YouTube Data API v3",
		"10.000 unit/hari",
		"siaran dibuat otomatis dari modal Live Manual/Jadwal",
	} {
		if !strings.Contains(body, panjang) {
			t.Errorf("isi bantuan hilang: %q", panjang)
		}
		if strings.Contains(tampil, panjang) {
			t.Errorf("keterangan panjang masih tampil di luar bantuan: %q", panjang)
		}
	}

	// Menu lain pola sama: bantuan ada, tertutup, isi utuh di dalam.
	for _, tc := range []struct{ path, panjang string }{
		{"/pengaturan", "Jadwal harian mengikuti jam dinding zona baru"},
		{"/aset?jenis=video", "kuota unduh harian per file"},
		{"/playlist?jenis=muxing", "Mode putar (Loop/Urut, Loop/Acak, Tanpa Loop)"},
		{"/live?sub=tujuan", "Tujuan lama tetap bisa dipakai di modal Mulai Live Manual"},
		{"/live", "Panel membuat siaran di channel tertaut lewat YouTube API"},
	} {
		_, b := do(t, c, "GET", e.srv.URL+tc.path, nil)
		if !strings.Contains(b, `<details class="help">`) {
			t.Errorf("%s tidak punya ikon bantuan", tc.path)
		}
		if strings.Contains(b, `<details class="help" open`) {
			t.Errorf("%s bantuan harus tertutup default", tc.path)
		}
		if !strings.Contains(b, tc.panjang) {
			t.Errorf("%s isi bantuan hilang: %q", tc.path, tc.panjang)
		}
		if strings.Contains(tanpaBantuan(b), tc.panjang) {
			t.Errorf("%s keterangan panjang masih tampil di luar bantuan: %q", tc.path, tc.panjang)
		}
	}

	// Perilaku bantuan: satu terbuka, Escape, klik luar (shell.js);
	// target sentuh >= 40px + aksen biru saat terbuka (app.css).
	_, js := do(t, c, "GET", e.srv.URL+"/static/shell.js", nil)
	for _, mau := range []string{
		`details.help`, `"Escape"`, "other.open = false",
		// Escape saat bantuan terbuka tidak menutup dialog.
		"ev.preventDefault()",
		// Posisi popover di-clamp/flip, bukan left:0 membabi buta.
		"positionHelp", `closest("dialog")`, "s.right - width",
		"body.style.maxHeight",
	} {
		if !strings.Contains(js, mau) {
			t.Errorf("shell.js tidak memuat %q", mau)
		}
	}
	cssB, err := assetsFS.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(cssB)
	for _, mau := range []string{
		".help > summary", "width: var(--control-h-sm)",
		".help[open] > summary", "background: var(--blue-deep)",
		".help-body", "width: min(380px, calc(100vw - 48px))",
		// Isi panjang scroll di popover, tidak terpotong layar.
		"max-height: calc(100dvh - 32px); overflow-y: auto",
	} {
		if !strings.Contains(css, mau) {
			t.Errorf("app.css bantuan tidak memuat %q", mau)
		}
	}
}

// Sidebar ramping: token lebar penuh/tablet/collapsed, item nav
// 44px, ikon nav 20px, profil-menu collapsed ikut lebar sempit.
func TestSidebarRamping(t *testing.T) {
	b, err := assetsFS.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	for _, mau := range []string{
		"--sidebar-w: 240px", "--sidebar-tablet-w: 208px",
		"--sidebar-collapsed-w: 72px", "--nav-h: 44px",
		"width: var(--sidebar-w); flex: 0 0 var(--sidebar-w)",
		"width: var(--sidebar-tablet-w); flex-basis: var(--sidebar-tablet-w)",
		"width: var(--sidebar-collapsed-w); flex-basis: var(--sidebar-collapsed-w)",
		"height: var(--nav-h)",
		"left: calc(var(--sidebar-collapsed-w) + var(--space-2))",
		".nav-label { min-width: 0; overflow: hidden; text-overflow: ellipsis; }",
	} {
		if !strings.Contains(css, mau) {
			t.Errorf("app.css sidebar tidak memuat %q", mau)
		}
	}
	// Ikon nav sidebar 20px (token --icon-md), bottom-nav HP tetap 22px.
	if !regexp.MustCompile(`(?s)\.nav a svg, \.nav-collapse svg \{\s*width: var\(--icon-md\)`).MatchString(css) {
		t.Error("ikon nav sidebar harus var(--icon-md) 20px")
	}
	for _, lama := range []string{
		"width: 320px", "width: 260px", "width: 88px", "--nav-h: 52px",
	} {
		if strings.Contains(css, lama) {
			t.Errorf("app.css masih memuat ukuran sidebar lama %q", lama)
		}
	}
}

// Pengaturan tidak dobel: tidak ada di sidebar/bottom nav, hanya di
// menu profil (bawah sidebar / avatar topbar HP) bareng Keluar.
// Route /pengaturan tetap jalan dan profil tampil aktif di sana.
func TestNavTanpaPengaturanProfilSaja(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	for _, path := range []string{"/", "/aset", "/playlist", "/live", "/youtube-api"} {
		_, body := do(t, c, "GET", e.srv.URL+path, nil)
		if strings.Contains(body, `title="Pengaturan"`) ||
			strings.Contains(body, `>Atur</span>`) {
			t.Errorf("%s sidebar/bottom nav masih memuat Pengaturan", path)
		}
		// Profil (sidebar + topbar HP) memuat Pengaturan + Keluar.
		if n := strings.Count(body, `<a href="/pengaturan">`); n != 2 {
			t.Errorf("%s tautan Pengaturan di profil = %d, mau 2 (sidebar+HP)", path, n)
		}
		if !strings.Contains(body, "Keluar") {
			t.Errorf("%s menu profil tidak memuat Keluar", path)
		}
	}
	// Route tetap jalan, profil aktif, tidak ada menu nav aktif.
	resp, body := do(t, c, "GET", e.srv.URL+"/pengaturan", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET /pengaturan = %d, mau 200", resp.StatusCode)
	}
	for _, mau := range []string{
		`class="profil-btn active"`,
		`<a href="/pengaturan" class="active" aria-current="page">`,
		"Zona waktu",
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("/pengaturan tidak memuat %q", mau)
		}
	}
	if strings.Contains(body, `title="Pengaturan"`) {
		t.Error("/pengaturan sidebar masih memuat Pengaturan")
	}
}
