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
