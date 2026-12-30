package web

import (
	"net/http"
	"strings"
	"testing"
)

// Halaman publik /about /privacy /terms terbuka tanpa login dan
// tanpa setup admin (Branding Google Auth Platform memeriksa URL
// ini dari luar), saling bertaut, dan tidak mengikat domain
// tertentu.
func TestHalamanPublikTanpaLogin(t *testing.T) {
	env := newTestEnv(t)
	c := newClient(t)
	cases := []struct {
		path  string
		wajib []string
	}{
		{"/about", []string{"Tentang GoWanStream", "self-hosted", "RTMP", "YouTube API"}},
		{"/privacy", []string{"Kebijakan Privasi", "youtube.force-ssl", "youtube.readonly",
			"AES-256-GCM", "tidak dijual", "myaccount.google.com/permissions"}},
		{"/terms", []string{"Ketentuan Layanan", "hak cipta", "Ketentuan Layanan YouTube"}},
	}
	for _, tc := range cases {
		resp, body := do(t, c, http.MethodGet, env.srv.URL+tc.path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s tanpa login = %d, mau 200", tc.path, resp.StatusCode)
		}
		for _, want := range tc.wajib {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s tidak memuat %q", tc.path, want)
			}
		}
		for _, link := range []string{`href="/about"`, `href="/privacy"`, `href="/terms"`, `href="/login"`} {
			if !strings.Contains(body, link) {
				t.Errorf("GET %s tidak memuat tautan %s", tc.path, link)
			}
		}
		if strings.Contains(body, "awandesa") {
			t.Errorf("GET %s mengikat domain pribadi", tc.path)
		}
	}
	// Metode selain GET tetap 404, bukan halaman publik.
	resp, _ := do(t, c, http.MethodPost, env.srv.URL+"/privacy", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("POST /privacy = %d, mau 404", resp.StatusCode)
	}
}

// Login menautkan tiga halaman publik.
func TestLoginTautanPublik(t *testing.T) {
	env := newTestEnv(t)
	c := newClient(t)
	env.setupAdmin(t, c)
	env.logout(t, c)
	resp, body := do(t, c, http.MethodGet, env.srv.URL+"/login", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /login = %d, mau 200", resp.StatusCode)
	}
	for _, link := range []string{`href="/about"`, `href="/privacy"`, `href="/terms"`} {
		if !strings.Contains(body, link) {
			t.Errorf("login tidak memuat tautan %s", link)
		}
	}
}
