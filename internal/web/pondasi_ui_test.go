package web

import (
	"regexp"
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
		".publik-nav a { padding: 7px var(--space-2); }",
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
		"--orange-soft:", "--indigo-soft:", "--teal:", "--blue-deep:",
		"--auth-blue:", "--auth-muted:", "--auth-border:",
		".mark-bg { fill: var(--deep); stroke: var(--border); }",
		".mark-play { fill: var(--red); }",
		// Alert login: tint gelap semantic, bukan latar terang.
		".auth-card .alert { background: color-mix(in srgb, var(--coral) 16%, var(--card)); }",
		".auth-card .alert-ok { background: color-mix(in srgb, var(--green) 16%, var(--card)); }",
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
