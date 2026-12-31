package web

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Pondasi UI/UX: spacing + type scale memakai token :root, bukan
// angka lepas, dan micro-interaction menghormati reduced-motion.
func TestPondasiUITokenDanMicroInteraction(t *testing.T) {
	b, err := assetsFS.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	for _, mau := range []string{
		"--space-1: 4px", "--space-1-5: 6px", "--space-2: 8px",
		"--space-2-5: 10px", "--space-3: 12px", "--space-3-5: 14px",
		"--space-4: 16px", "--space-5: 20px", "--space-6: 24px",
		"--space-8: 32px",
		"--text-2xs: 11px", "--text-xs: 12px", "--text-sm: 13px",
		"--text-base: 15px", "--text-md: 16px", "--text-lg: 18px",
		"--text-xl: 20px", "--text-2xl: 24px", "--text-3xl: 28px",
		"--text-4xl: 32px",
		"font-size: var(--text-base)",
		// Nav publik HP: padding kecil supaya satu baris di 390px.
		".publik-nav a { padding: 0 var(--space-2); }",
		"@media (prefers-reduced-motion: reduce)",
		".modal[open]", ":focus-visible",
	} {
		if !strings.Contains(css, mau) {
			t.Errorf("app.css tidak memuat %q", mau)
		}
	}
	// Semua font-size lewat tangga token, tidak ada px lepas.
	if re := regexp.MustCompile(`font-size:\s*[0-9]`); re.MatchString(css) {
		t.Error("app.css masih punya font-size px lepas di luar token")
	}
	// Spacing kelipatan 4/setengah langkah di padding/margin/gap
	// lewat token; yang boleh tersisa hanya ganjil kecil optik.
	decl := regexp.MustCompile(`(?:padding|margin|gap)(?:-[a-z]+)?:\s*([^;}]+)`)
	px := regexp.MustCompile(`(?:^|[\s(])(\d+)px`)
	for _, m := range decl.FindAllStringSubmatch(css, -1) {
		for _, v := range px.FindAllStringSubmatch(m[1], -1) {
			switch v[1] {
			case "1", "2", "3", "5", "7", "9", "104":
				// optik kecil / clearance bottom-nav
			default:
				t.Errorf("spacing %spx lepas di %q, mau var(--space-*)", v[1], m[0])
			}
		}
	}
}

// Warna semantic: semua nilai warna hanya token di blok :root
// app.css. Di luar :root tidak boleh ada hex/rgba lepas (tint dan
// alpha lewat color-mix dari token), template tidak boleh memuat
// hex (logo SVG memakai kelas .mark-*), dan favicon mandiri hanya
// boleh memakai nilai yang sama persis dengan token :root.
func TestWarnaSemanticTokenSaja(t *testing.T) {
	b, err := assetsFS.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	awal := strings.Index(css, ":root {")
	if awal < 0 {
		t.Fatal("app.css tidak punya blok :root")
	}
	akhirRel := strings.Index(css[awal:], "\n}\n")
	if akhirRel < 0 {
		t.Fatal("blok :root app.css tidak tertutup")
	}
	akhir := awal + akhirRel + len("\n}\n")
	root, luar := css[awal:akhir], css[:awal]+css[akhir:]
	hexRe := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	if m := hexRe.FindAllString(luar, -1); len(m) > 0 {
		t.Errorf("hex lepas di luar :root app.css: %v", m)
	}
	if m := regexp.MustCompile(`rgba?\(`).FindAllString(luar, -1); len(m) > 0 {
		t.Errorf("rgb/rgba lepas di luar :root app.css: %d", len(m))
	}
	for _, mau := range []string{
		"--surface-2:", "--modal:", "--deep:", "--black:", "--scrim:",
		"--white:", "--on-accent:", "--text-2:", "--coral-soft:",
		"--orange-soft:", "--blue-deep:",
		".mark-bg { fill: var(--deep); stroke: var(--border); }",
		".mark-play { fill: var(--accent); }",
		// Alert login: tint gelap semantic, bukan latar terang.
		".auth-card .alert { background: color-mix(in srgb, var(--coral) 16%, var(--card)); margin-bottom: var(--space-4); }",
		".auth-card .alert-ok { background: color-mix(in srgb, var(--green) 16%, var(--card)); }",
		// Target sentuh tautan kepala seksi + item notifikasi >=40px
		// (tautan inline di dalam paragraf tidak diubah).
		".section-head a {\n  font-weight: 600;",
		"min-height: var(--control-h-sm);\n}\n.sec-icon {",
		".notif-item {\n  display: block; padding: 7px var(--space-2);\n  min-height: var(--control-h-sm);",
		// Ikon literal lama kini token tangga, termasuk yang tadinya
		// hanya atribut inline template.
		".head-icon svg { width: var(--icon-2xl); height: var(--icon-2xl); }",
		".head-icon svg { width: var(--icon-xl); height: var(--icon-xl); }",
		".folder-card .folder-icon svg {\n  width: var(--icon-3xl);",
		".sec-icon svg { width: var(--icon-md); height: var(--icon-md); }",
		".empty-icon svg { width: var(--icon-xl); height: var(--icon-xl); }",
		".notif-btn svg, .profil-chevron, .profil-keluar svg {",
		"width: var(--logo); height: var(--logo);",
		"width: var(--logo-sm); height: var(--logo-sm);",
		// Input login padding-x token yang sama dengan input panel;
		// hover tombol login digelapkan (kontras naik), bukan
		// brightness yang menurunkannya di bawah AA.
		"height: var(--control-h); padding: 0 var(--input-pad-x); color-scheme: dark;",
		".btn-auth:hover {\n  filter: none;\n  background: color-mix(in srgb, var(--blue-deep) 88%, var(--black));",
	} {
		if !strings.Contains(css, mau) {
			t.Errorf("app.css tidak memuat %q", mau)
		}
	}
	// Template: nol hex, logo lewat kelas token.
	entri, err := assetsFS.ReadDir("templates")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entri {
		tb, err := assetsFS.ReadFile("templates/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		if m := hexRe.FindAllString(string(tb), -1); len(m) > 0 {
			t.Errorf("template %s memuat hex lepas: %v", e.Name(), m)
		}
	}
	// Favicon mandiri: hex-nya wajib nilai token :root persis.
	tokenHex := map[string]bool{}
	for _, h := range hexRe.FindAllString(root, -1) {
		tokenHex[strings.ToUpper(h)] = true
	}
	fb, err := assetsFS.ReadFile("static/favicon.svg")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hexRe.FindAllString(string(fb), -1) {
		if !tokenHex[strings.ToUpper(h)] {
			t.Errorf("favicon.svg hex %s bukan nilai token :root", h)
		}
	}
}

// Ukuran komponen satu tangga token + login/setup dark theme
// token panel yang sama (bukan kartu putih/gradasi terang).
func TestUkuranKomponenTokenDanLoginDark(t *testing.T) {
	b, err := assetsFS.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	for _, mau := range []string{
		// Tangga ukuran di :root.
		"--control-h: 48px", "--control-h-sm: 40px", "--tab-h: 44px",
		"--badge-h: 26px", "--count-h: 20px", "--icon: 18px",
		"--icon-md: 20px", "--icon-lg: 22px", "--icon-xl: 26px",
		"--icon-2xl: 30px", "--icon-3xl: 34px",
		"--icon-display: 40px", "--logo: 44px", "--logo-sm: 36px",
		"--radius-xs: 6px", "--radius-sm: 8px",
		"--radius-md: 12px", "--radius-lg: 16px",
		"--radius-pill: 999px", "--card-pad: var(--space-6)",
		// Toolbar satu baris sama tinggi: tombol, input, search,
		// dan grup view-toggle semua --control-h; isi toggle
		// tetap target sentuh >=40px.
		"min-height: var(--control-h); padding: 0 var(--btn-pad-x);",
		"height: var(--control-h);",
		".view-toggle {\n  display: inline-flex; align-items: center; gap: var(--space-1);\n  height: var(--control-h);",
		"width: var(--tab-h); height: var(--control-h-sm);",
		// Kontrol kecil/pagination/ikon >=40px, tab/chip 44px.
		".btn-sm { min-height: var(--control-h-sm);",
		"min-height: var(--tab-h); padding: 0 var(--space-5);",
		"min-height: var(--badge-h);",
		"width: var(--control-h-sm); height: var(--control-h-sm);",
		"width: var(--tab-h); height: var(--tab-h); padding: 0;",
		// Login dark: latar/kartu/input token panel, tombol
		// blue-deep (putih di atasnya kontras AA), alert tint gelap.
		"background: var(--bg);\n}\n.auth-card {",
		"background: var(--card); color: var(--text);",
		"background: var(--input); color: var(--text);",
		"background: var(--blue-deep); color: var(--on-accent);",
		".auth-card .alert { background: color-mix(in srgb, var(--coral) 16%, var(--card));",
		".auth-card .alert-ok { background: color-mix(in srgb, var(--green) 16%, var(--card)); }",
		// Target sentuh tautan kepala seksi + item notifikasi >=40px
		// (tautan inline di dalam paragraf tidak diubah).
		".section-head a {\n  font-weight: 600;",
		"min-height: var(--control-h-sm);\n}\n.sec-icon {",
		".notif-item {\n  display: block; padding: 7px var(--space-2);\n  min-height: var(--control-h-sm);",
		// Ikon literal lama kini token tangga, termasuk yang tadinya
		// hanya atribut inline template.
		".head-icon svg { width: var(--icon-2xl); height: var(--icon-2xl); }",
		".head-icon svg { width: var(--icon-xl); height: var(--icon-xl); }",
		".folder-card .folder-icon svg {\n  width: var(--icon-3xl);",
		".sec-icon svg { width: var(--icon-md); height: var(--icon-md); }",
		".empty-icon svg { width: var(--icon-xl); height: var(--icon-xl); }",
		".notif-btn svg, .profil-chevron, .profil-keluar svg {",
		"width: var(--logo); height: var(--logo);",
		"width: var(--logo-sm); height: var(--logo-sm);",
		// Input login padding-x token yang sama dengan input panel;
		// hover tombol login digelapkan (kontras naik), bukan
		// brightness yang menurunkannya di bawah AA.
		"height: var(--control-h); padding: 0 var(--input-pad-x); color-scheme: dark;",
		".btn-auth:hover {\n  filter: none;\n  background: color-mix(in srgb, var(--blue-deep) 88%, var(--black));",
	} {
		if !strings.Contains(css, mau) {
			t.Errorf("app.css tidak memuat %q", mau)
		}
	}
	// Token/aturan login terang lama hilang bersih.
	for _, terlarang := range []string{
		"--auth-blue", "--auth-muted", "--auth-border",
		"linear-gradient(135deg, var(--blue-deep)",
		"min-height: 46px", "min-height: 38px", "min-height: 60px",
		"width: 34px; height: 34px", "width: 40px; height: 38px",
		"min-height: 32px",
		".head-icon svg { width: 30px", ".head-icon svg { width: 25px",
		".folder-icon svg { width: 26px",
	} {
		if strings.Contains(css, terlarang) {
			t.Errorf("app.css masih memuat ukuran/login lama %q", terlarang)
		}
	}
	// Radius di luar :root wajib token, bukan px lepas.
	awal := strings.Index(css, ":root {")
	akhir := awal + strings.Index(css[awal:], "\n}\n") + len("\n}\n")
	luar := css[:awal] + css[akhir:]
	if m := regexp.MustCompile(`border-radius:[^;}]*\d+px`).FindAllString(luar, -1); len(m) > 0 {
		t.Errorf("border-radius px lepas di luar :root: %v", m)
	}
	// Hitungan radius yang dicatat di progress/CHANGELOG: 83
	// deklarasi token (termasuk tombol input file) + 8 lingkaran
	// 50% (dot-red dan override badge LIVE lama dihapus saat
	// rupa LIVE disatukan).
	if n := len(regexp.MustCompile(`border-radius:[^;}]*var\(--radius-`).FindAllString(css, -1)); n != 83 {
		t.Errorf("deklarasi border-radius token = %d, mau 83", n)
	}
	if n := strings.Count(css, "border-radius: 50%"); n != 8 {
		t.Errorf("deklarasi border-radius 50%% = %d, mau 8", n)
	}
	// Atribut width svg inline template wajib di tangga ikon
	// 18/20/22/26/34/40 (+ logo 44); ukuran render ditimpa token CSS.
	tangga := map[string]bool{
		"18": true, "20": true, "22": true, "26": true,
		"34": true, "40": true, "44": true,
	}
	entri, err := assetsFS.ReadDir("templates")
	if err != nil {
		t.Fatal(err)
	}
	reSVG := regexp.MustCompile(`<svg[^>]*width="(\d+)" height="(\d+)"`)
	for _, e := range entri {
		tb, err := assetsFS.ReadFile("templates/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range reSVG.FindAllStringSubmatch(string(tb), -1) {
			if m[1] != m[2] || !tangga[m[1]] {
				t.Errorf("%s: svg %sx%s di luar tangga ikon", e.Name(), m[1], m[2])
			}
		}
	}
}

// Satu aksen biru: --accent terang untuk teks/ikon/tautan/fokus/
// logo di latar gelap, --blue-deep isian tombol utama/tab aktif
// (putih di atasnya AA), --blue-soft teks aksen di slate-btn;
// hijau/merah/oranye hanya semantic status per peran (jalan/
// sukses/ready, stop/LIVE/error, peringatan/paused/proses/
// dipakai-terkunci); badge jenis/platform/tag netral slate.
// Token/kelas pelangi lama, kelas mati menu-/kind-/info-, warna
// hsl/named lepas dilarang kembali; kontras token utama dihitung.
func TestSatuAksenBiru(t *testing.T) {
	b, err := assetsFS.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	for _, mau := range []string{
		"--accent: var(--blue);",
		"--green:", "--coral:", "--orange:", // semantic tetap
		"--blue-deep:", "--blue-soft:", "--green-deep:", "--coral-deep:",
		"a { color: var(--accent);",
		".mark-play { fill: var(--accent); }",
		".name-a { color: var(--accent); }",
		".name-b { color: var(--white); }",
		".tz-label { color: var(--muted); }",
		// Menu aktif/hover + bottom-nav + view-btn: teks blue-soft
		// di slate-btn (AA), indikator kiri tetap accent terang.
		"color: var(--blue-soft); border-left-color: var(--accent);",
		".bottom-nav a.active { background: var(--slate-btn); color: var(--blue-soft); }",
		".view-btn.active { background: var(--slate-btn); color: var(--blue-soft); }",
		".tabs-underline .tab.active { color: var(--accent); border-bottom-color: var(--accent); }",
		// Isian tombol utama + tab aktif blue-deep, hover digelapkan
		// (kontras naik), bukan brightness.
		"background: var(--blue-deep); color: var(--on-accent);\n  border: 1px solid transparent;",
		".pill-tab.active { background: var(--blue-deep); color: var(--on-accent); border-color: var(--blue-deep); }",
		".pill-tab.active:hover { color: var(--on-accent); background: color-mix(in srgb, var(--blue-deep) 88%, var(--black)); }",
		"background: color-mix(in srgb, var(--blue-deep) 88%, var(--black));\n}\n.btn-ghost:hover",
		".btn-start:hover { background: color-mix(in srgb, var(--green-deep) 88%, var(--black)); }",
		".btn-stop:hover { background: color-mix(in srgb, var(--coral-deep) 88%, var(--black)); }",
		// Start/Stop solid warna lebih dalam, tetap hijau/merah.
		".btn-start { background: var(--green-deep);",
		".btn-stop { background: var(--coral-deep);",
		"background: var(--blue-deep); color: var(--on-accent); font-weight: 700;",
		".folder-icon { color: color-mix(in srgb, var(--accent) 45%, var(--muted));",
		".badge-platform { color: var(--text-2); border-color: var(--border-2); background: var(--inner); }",
		".badge-yt { color: var(--text-2); border-color: var(--border-2); background: var(--inner); }",
		".tag-badge { color: var(--text-2); border-color: var(--border-2); background: var(--inner); }",
		".aset-check input:checked { background: var(--blue-deep); border-color: var(--blue-deep); }",
		".publik-nav a.active {\n  color: var(--accent);",
		// Semantic per peran: peringatan/proses/dipakai oranye,
		// error sungguhan coral-soft, sukses hijau, LIVE hitam+titik.
		".warn-box {\n  border: 1px solid color-mix(in srgb, var(--orange) 45%, transparent);",
		"background: color-mix(in srgb, var(--orange) 8%, transparent); padding: var(--space-3-5)",
		".warn-box .warn-title { color: var(--orange-soft);",
		".confirm-check { color: var(--orange);",
		".confirm-check input { accent-color: var(--orange); }",
		".asset-reason { color: var(--orange);",
		".asset-reason-error { color: var(--coral-soft); }",
		".badge-used { color: var(--orange);",
		".aset-card.is-used { border-color: color-mix(in srgb, var(--orange) 55%, transparent); }",
		"background: color-mix(in srgb, var(--orange) 14%, var(--card)); color: var(--orange);",
		".badge-belum { color: var(--coral-soft);",
		".badge-proses { color: var(--orange);",
		".badge-ready { color: var(--green);",
		".badge-normal {\n  background: color-mix(in srgb, var(--green) 14%, transparent); color: var(--green);",
		".badge-live { background: var(--black); color: var(--on-accent); border-color: var(--black); }",
		".badge-live::before {\n  content: \"\"; width: 8px; height: 8px; border-radius: 50%; background: var(--coral);",
		"background: var(--coral-deep); color: var(--on-accent); font-weight: 800;",
	} {
		if !strings.Contains(css, mau) {
			t.Errorf("app.css tidak memuat %q", mau)
		}
	}
	terlarang := []string{
		// Token pelangi lama hilang bersih dari :root.
		"--indigo", "--purple", "--yellow", "--pink", "--red", "--teal",
		"var(--kind",
		// Aksen per menu/jenis/koleksi + kelas mati di CSS.
		"body.accent-", ".menu-", ".kind-",
		".info-muxing", ".info-judul", ".info-thumbnail", ".info-video",
		".tab-video", ".tab-audio", ".tab-gambar",
		".pill-muxing", ".pill-judul", ".pill-thumbnail", ".pill-video",
		// Kelas tombol/tint pelangi.
		".btn-indigo", ".btn-pink", ".btn-yellow", ".btn-coral",
		".btn-gdrive", ".btn-upload", ".btn-tint-amber", ".btn-tint-green",
		".tint-green", ".tint-indigo", ".tint-orange", ".tint-purple",
		".tint-pink", ".tint-yellow",
		// Isian accent terang berteks putih (2,90:1, gagal AA) dan
		// hover brightness pada tombol utama.
		"background: var(--accent); color: var(--on-accent)",
		".btn:hover { filter: brightness",
		// Peringatan/proses/dipakai tidak boleh coral lagi.
		".warn-box {\n  border: 1px solid color-mix(in srgb, var(--coral)",
		".confirm-check { color: var(--coral);",
		".asset-reason { color: var(--coral);",
		".badge-locked {\n  position: absolute; left: var(--space-2); bottom: var(--space-2);\n  background: var(--coral);",
		".dot-red",
		// Garis aksen kiri kartu/baris (anti-slop): yang tersisa
		// hanya indikator menu aktif sidebar.
		"border-left: 3px solid var(--green)",
		"border-left: 3px solid var(--coral)",
		"border-left: 3px solid var(--orange)",
		"border-left: 3px solid var(--accent)",
		"border-left-color: var(--green)",
		"border-left-color: var(--orange)",
	}
	for _, s := range terlarang {
		if strings.Contains(css, s) {
			t.Errorf("app.css masih memuat warna/kelas terlarang %q", s)
		}
	}
	if n := strings.Count(css, "border-left"); n != 3 {
		// nav transparan + nav aktif accent + rename-ext none.
		t.Errorf("deklarasi border-left = %d, mau 3 (nav + rename-ext)", n)
	}
	// Warna lepas di luar token: hsl/hsla/rgb/rgba dilarang di
	// CSS/template/JS; named color dekoratif dilarang di nilai
	// deklarasi warna CSS (transparent/currentColor bukan warna
	// dekoratif, tetap boleh; var(--token) dibuang dulu supaya
	// nama token tidak ikut terhitung).
	if m := regexp.MustCompile(`(?i)\b(?:hsl|hsla|rgb|rgba)\(`).FindAllString(css, -1); len(m) > 0 {
		t.Errorf("app.css memuat fungsi warna lepas %v, mau token :root", m)
	}
	tanpaKomentar := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(css, "")
	declWarna := regexp.MustCompile(`(?i)\b(color|background|background-color|border|border-[a-z]+|outline|outline-color|fill|stroke|accent-color|box-shadow|text-decoration-color)\s*:\s*([^;{}]+)`)
	namedRe := regexp.MustCompile(`(?i)\b(red|blue|green|orange|purple|pink|yellow|teal|indigo|coral|white|black|gray|grey|silver|maroon|olive|lime|aqua|cyan|magenta|fuchsia|navy|gold|brown|violet|salmon|khaki|beige|ivory|turquoise|crimson|lavender)\b`)
	varRe := regexp.MustCompile(`var\(--[a-z0-9-]+\)`)
	for _, m := range declWarna.FindAllStringSubmatch(tanpaKomentar, -1) {
		nilai := varRe.ReplaceAllString(m[2], "")
		if nama := namedRe.FindString(nilai); nama != "" {
			t.Errorf("app.css deklarasi %s: %s memuat named color %q, mau token", m[1], strings.TrimSpace(m[2]), nama)
		}
	}
	// Template + JS: kelas pelangi/mati hilang, hsl dilarang,
	// semantic per peran terkunci di pemakaiannya.
	entri, err := assetsFS.ReadDir("templates")
	if err != nil {
		t.Fatal(err)
	}
	semuaTemplate := ""
	for _, e := range entri {
		tb, err := assetsFS.ReadFile("templates/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		semuaTemplate += string(tb)
		for _, s := range []string{
			"accent-{{", "menu-{{", "kind-{{", "info-{{", "pill-{{", "tab-{{",
			"btn-indigo", "btn-pink", "btn-yellow",
			"btn-coral", "btn-gdrive", "btn-upload",
			"tint-green", "tint-indigo", "tint-orange",
			"tint-purple", "tint-pink", "tint-yellow",
			"title-video", "title-audio", "hsl(", "hsla(",
		} {
			if strings.Contains(string(tb), s) {
				t.Errorf("template %s masih memuat kelas/warna terlarang %q", e.Name(), s)
			}
		}
	}
	for _, cek := range []struct {
		mau string
		n   int
	}{
		{`<span class="badge badge-used">DIGUNAKAN</span>`, 2},
		{`<span class="badge badge-used">SEDANG DIPAKAI</span>`, 2},
		{`<span class="badge badge-proses">Belum disimpan</span>`, 1},
		{`<span class="badge {{.Beranda.DiskClass}}">{{.Beranda.DiskStatus}}</span>`, 1},
		{`class="asset-reason asset-reason-error"`, 2},
	} {
		if n := strings.Count(semuaTemplate, cek.mau); n != cek.n {
			t.Errorf("template memuat %q %d kali, mau %d", cek.mau, n, cek.n)
		}
	}
	aset, err := assetsFS.ReadFile("templates/aset.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, mau := range []string{
		`class="btn btn-slate" data-open-import>GDRIVE`,
		`class="btn btn-slate" data-open-folder-baru>Folder Baru`,
		`class="btn" data-open-upload>UPLOAD`,
	} {
		if !strings.Contains(string(aset), mau) {
			t.Errorf("aset.html tidak memuat hierarki tombol %q", mau)
		}
	}
	// Pemetaan semantic di Go/JS: badge disk ikut status, BELUM
	// READY oranye, LIVE satu kelas badge-live di sesi/jadwal/SSE.
	for berkas, mauDaftar := range map[string][]string{
		"beranda.go": {
			`page.DiskStatus, page.DiskClass = "NORMAL", "badge-normal"`,
			`page.DiskStatus, page.DiskClass = "WASPADA", "badge-proses"`,
			`page.DiskStatus, page.DiskClass = "PENUH", "badge-belum"`,
		},
		"aset.go":   {`row.Badge, row.BadgeClass = "BELUM READY", "badge-proses"`},
		"live.go":   {`return "LIVE", "badge-live"`},
		"jadwal.go": {`view.StatusLabel = "LIVE"`, `view.StatusClass = "badge-live"`},
	} {
		gb, err := os.ReadFile(berkas)
		if err != nil {
			t.Fatal(err)
		}
		for _, mau := range mauDaftar {
			if !strings.Contains(string(gb), mau) {
				t.Errorf("%s tidak memuat pemetaan semantic %q", berkas, mau)
			}
		}
	}
	jb, err := assetsFS.ReadFile("static/live.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(jb), `live: "badge-live",`) ||
		strings.Contains(string(jb), "hsl(") {
		t.Error("live.js badge LIVE bukan badge-live / memuat hsl lepas")
	}
	// Kontras token utama terhitung (WCAG AA teks normal >= 4,5:1),
	// termasuk hover isian solid yang digelapkan 88% + hitam.
	token := map[string]string{}
	for _, m := range regexp.MustCompile(`(--[a-z0-9-]+):\s*(#[0-9A-Fa-f]{6})`).FindAllStringSubmatch(css, -1) {
		token[m[1]] = m[2]
	}
	token["--accent"] = token["--blue"] // alias satu aksen
	luminansi := func(hex string) float64 {
		kanal := func(i int) float64 {
			v, _ := strconv.ParseUint(hex[i:i+2], 16, 8)
			c := float64(v) / 255
			if c <= 0.03928 {
				return c / 12.92
			}
			return math.Pow((c+0.055)/1.055, 2.4)
		}
		return 0.2126*kanal(1) + 0.7152*kanal(3) + 0.0722*kanal(5)
	}
	rasio := func(fg, bg string) float64 {
		lf, lb := luminansi(fg), luminansi(bg)
		if lf < lb {
			lf, lb = lb, lf
		}
		return (lf + 0.05) / (lb + 0.05)
	}
	campur := func(a, b string, persenA int) string {
		hasil := "#"
		for i := 1; i < 7; i += 2 {
			va, _ := strconv.ParseUint(a[i:i+2], 16, 8)
			vb, _ := strconv.ParseUint(b[i:i+2], 16, 8)
			hasil += fmt.Sprintf("%02X", int64(math.Round(
				(float64(va)*float64(persenA)+float64(vb)*float64(100-persenA))/100)))
		}
		return hasil
	}
	for _, pasangan := range [][2]string{
		{"--on-accent", "--blue-deep"},  // tombol utama/tab aktif
		{"--on-accent", "--green-deep"}, // Start
		{"--on-accent", "--coral-deep"}, // Stop/badge LIVE overlay
		{"--blue-soft", "--slate-btn"},  // menu aktif
		{"--accent", "--card"}, {"--accent", "--bg"}, {"--accent", "--inner"},
		{"--orange", "--card"}, {"--orange-soft", "--card"},
		{"--coral-soft", "--card"}, {"--green", "--card"},
		{"--text", "--slate-btn"}, {"--text-2", "--slate-btn"},
		{"--muted", "--card"}, {"--white", "--black"}, // badge LIVE
		{"--card", "--orange"}, // badge DIJEDA
	} {
		fg, bg := token[pasangan[0]], token[pasangan[1]]
		if fg == "" || bg == "" {
			t.Errorf("token kontras %s/%s tidak ditemukan", pasangan[0], pasangan[1])
			continue
		}
		if r := rasio(fg, bg); r < 4.5 {
			t.Errorf("kontras %s di %s = %.2f:1, mau >= 4,5:1 (AA)", pasangan[0], pasangan[1], r)
		}
	}
	for _, isian := range []string{"--blue-deep", "--green-deep", "--coral-deep"} {
		dasar := rasio(token["--on-accent"], token[isian])
		hover := rasio(token["--on-accent"], campur(token[isian], token["--black"], 88))
		if hover < 4.5 || hover <= dasar {
			t.Errorf("hover %s kontras %.2f:1 (dasar %.2f:1), mau naik dan >= 4,5:1", isian, hover, dasar)
		}
	}
	// Favicon logo satu aksen biru token.
	fb, err := assetsFS.ReadFile("static/favicon.svg")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(fb), "#2E9BFF") || strings.Contains(string(fb), "#22C55E") {
		t.Errorf("favicon.svg bukan aksen biru: %s", fb)
	}
}
