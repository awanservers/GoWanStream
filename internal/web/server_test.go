package web

import (
	"database/sql"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/awanservers/GoWanStream/internal/db"
)

type testEnv struct {
	srv     *httptest.Server
	db      *sql.DB
	panel   *Server
	dataDir string
}

func newTestEnv(t *testing.T) *testEnv {
	return newTestEnvMutate(t, nil)
}

// newTestEnvMutate seperti newTestEnv, tapi mutate (bila ada) dipanggil
// pada Server sebelum HTTP server jalan — tempat tes memasang clock
// palsu / stub verifikasi tanpa balapan dengan goroutine handler.
func newTestEnvMutate(t *testing.T, mutate func(*Server)) *testEnv {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	database, err := db.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(database); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}
	if err := db.NewSettings(database).SeedTimezone("Asia/Jakarta"); err != nil {
		t.Fatalf("SeedTimezone: %v", err)
	}
	panel, err := New(database, dataDir, "0.2.0-dev", "abc1234", "")
	t.Cleanup(panel.Close)
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}
	if mutate != nil {
		mutate(panel)
	}
	srv := httptest.NewServer(panel.Handler())
	t.Cleanup(srv.Close)
	return &testEnv{srv: srv, db: database, panel: panel, dataDir: dataDir}
}

// client dengan cookie jar, redirect TIDAK diikuti supaya status dan
// tujuan redirect bisa diperiksa persis.
func newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{
		Jar: jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func do(t *testing.T, c *http.Client, method, path string, form url.Values) (*http.Response, string) {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, path, body)
	if err != nil {
		t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

var csrfRe = regexp.MustCompile(`name="csrf_token" value="([^"]+)"`)

func csrfFrom(t *testing.T, html string) string {
	t.Helper()
	m := csrfRe.FindStringSubmatch(html)
	if m == nil {
		t.Fatalf("csrf_token tidak ditemukan di HTML:\n%s", html)
	}
	return m[1]
}

// setupAdmin menjalankan alur setup penuh dan memastikan client masuk panel.
func (e *testEnv) setupAdmin(t *testing.T, c *http.Client) {
	t.Helper()
	resp, body := do(t, c, "GET", e.srv.URL+"/setup", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /setup = %d, mau 200", resp.StatusCode)
	}
	resp, _ = do(t, c, "POST", e.srv.URL+"/setup", url.Values{
		"csrf_token":       {csrfFrom(t, body)},
		"username":         {"admin"},
		"password":         {"password-kuat"},
		"confirm_password": {"password-kuat"},
	})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("POST /setup = %d -> %q, mau 303 -> /", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// login menjalankan alur login penuh (ambil CSRF pra-sesi dulu).
func (e *testEnv) login(t *testing.T, c *http.Client, username, password string) (*http.Response, string) {
	t.Helper()
	_, body := do(t, c, "GET", e.srv.URL+"/login", nil)
	return do(t, c, "POST", e.srv.URL+"/login", url.Values{
		"csrf_token": {csrfFrom(t, body)},
		"username":   {username},
		"password":   {password},
	})
}

func (e *testEnv) logout(t *testing.T, c *http.Client) {
	t.Helper()
	_, body := do(t, c, "GET", e.srv.URL+"/", nil)
	resp, _ := do(t, c, "POST", e.srv.URL+"/logout", url.Values{
		"csrf_token": {csrfFrom(t, body)},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /logout = %d, mau 303", resp.StatusCode)
	}
}

func TestSetupHanyaSekali(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)

	// Belum setup: panel mengarah ke /setup, healthz tetap publik.
	resp, _ := do(t, c, "GET", e.srv.URL+"/", nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/setup" {
		t.Fatalf("GET / sebelum setup = %d -> %q, mau 303 -> /setup", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, body := do(t, c, "GET", e.srv.URL+"/healthz", nil)
	if resp.StatusCode != http.StatusOK || body != "ok" {
		t.Fatalf("GET /healthz = %d %q, mau 200 ok", resp.StatusCode, body)
	}

	// POST setup tanpa CSRF ditolak 403, user tidak tercipta.
	resp, _ = do(t, c, "POST", e.srv.URL+"/setup", url.Values{
		"username": {"admin"}, "password": {"password-kuat"}, "confirm_password": {"password-kuat"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST /setup tanpa CSRF = %d, mau 403", resp.StatusCode)
	}

	// Password pendek ditolak dengan pesan Indonesia.
	_, body = do(t, c, "GET", e.srv.URL+"/setup", nil)
	resp, body = do(t, c, "POST", e.srv.URL+"/setup", url.Values{
		"csrf_token": {csrfFrom(t, body)}, "username": {"admin"},
		"password": {"pendek"}, "confirm_password": {"pendek"},
	})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "minimal 8") {
		t.Fatalf("setup password pendek = %d, body tidak memuat pesan: %s", resp.StatusCode, body)
	}

	e.setupAdmin(t, c)

	// Cookie sesi HttpOnly + SameSite=Lax (diperiksa dari Set-Cookie
	// respons setup ulang tidak bisa; cek cookie di jar + atribut via
	// login baru di TestLogin).
	resp, body = do(t, c, "GET", e.srv.URL+"/", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Beranda") || !strings.Contains(body, "admin") {
		t.Fatalf("GET / sesudah setup = %d, body tidak memuat panel", resp.StatusCode)
	}

	// Setup kedua: GET dan POST sama-sama ditolak ke /login, user tetap satu.
	resp, _ = do(t, c, "GET", e.srv.URL+"/setup", nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Fatalf("GET /setup kedua = %d -> %q, mau 303 -> /login", resp.StatusCode, resp.Header.Get("Location"))
	}
	penyusup := newClient(t)
	_, body = do(t, penyusup, "GET", e.srv.URL+"/login", nil)
	resp, _ = do(t, penyusup, "POST", e.srv.URL+"/setup", url.Values{
		"csrf_token": {csrfFrom(t, body)}, "username": {"penyusup"},
		"password": {"password-penyusup"}, "confirm_password": {"password-penyusup"},
	})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Fatalf("POST /setup kedua = %d -> %q, mau 303 -> /login", resp.StatusCode, resp.Header.Get("Location"))
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil || n != 1 {
		t.Errorf("jumlah user = %d, %v; mau tepat 1", n, err)
	}
}

func TestSetupRaceDuaBersamaan(t *testing.T) {
	e := newTestEnv(t)
	clients := []*http.Client{newClient(t), newClient(t)}
	names := []string{"admin-satu", "admin-dua"}
	csrfs := make([]string, 2)
	for i, c := range clients {
		_, body := do(t, c, "GET", e.srv.URL+"/setup", nil)
		csrfs[i] = csrfFrom(t, body)
	}
	var wg sync.WaitGroup
	locations := make([]string, 2)
	for i := range clients {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			resp, _ := do(t, clients[i], "POST", e.srv.URL+"/setup", url.Values{
				"csrf_token": {csrfs[i]}, "username": {names[i]},
				"password": {"password-kuat"}, "confirm_password": {"password-kuat"},
			})
			locations[i] = resp.Header.Get("Location")
		}(i)
	}
	wg.Wait()
	menang := 0
	for _, loc := range locations {
		if loc == "/" {
			menang++
		} else if loc != "/login" {
			t.Errorf("hasil setup race tidak terduga: -> %q", loc)
		}
	}
	if menang != 1 {
		t.Errorf("setup race: %d pemenang, mau tepat 1 (locations %v)", menang, locations)
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil || n != 1 {
		t.Errorf("jumlah user sesudah race = %d, %v; mau 1", n, err)
	}
}

func TestLoginSalahGenerikDanBenar(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin(t, newClient(t))
	c := newClient(t)

	// Tanpa login, panel redirect ke /login.
	resp, _ := do(t, c, "GET", e.srv.URL+"/aset", nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Fatalf("GET /aset tanpa login = %d -> %q, mau 303 -> /login", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Password salah dan username tak ada: status + pesan sama persis.
	respSalah, bodySalah := e.login(t, c, "admin", "password-salah")
	respTakAda, bodyTakAda := e.login(t, c, "tidak-ada", "password-salah")
	if respSalah.StatusCode != http.StatusUnauthorized || respTakAda.StatusCode != http.StatusUnauthorized {
		t.Fatalf("login gagal = %d/%d, mau 401/401", respSalah.StatusCode, respTakAda.StatusCode)
	}
	for _, body := range []string{bodySalah, bodyTakAda} {
		if !strings.Contains(body, "Username atau password salah.") {
			t.Errorf("pesan login gagal tidak generik: %s", body)
		}
	}

	// Login benar: cookie sesi HttpOnly SameSite=Lax, panel terbuka.
	resp, _ = e.login(t, c, "admin", "password-kuat")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("login benar = %d -> %q, mau 303 -> /", resp.StatusCode, resp.Header.Get("Location"))
	}
	setCookie := strings.Join(resp.Header.Values("Set-Cookie"), "\n")
	if !strings.Contains(setCookie, "gowan_session=") ||
		!strings.Contains(setCookie, "HttpOnly") ||
		!strings.Contains(setCookie, "SameSite=Lax") {
		t.Errorf("cookie sesi tidak HttpOnly/SameSite=Lax:\n%s", setCookie)
	}
	if strings.Contains(setCookie, "Secure") {
		t.Errorf("cookie sesi Secure padahal HTTP biasa:\n%s", setCookie)
	}
	for _, path := range []string{"/", "/aset", "/playlist", "/live", "/jadwal", "/riwayat", "/pengaturan"} {
		resp, body := do(t, c, "GET", e.srv.URL+path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s sesudah login = %d, mau 200", path, resp.StatusCode)
		}
		if !strings.Contains(body, "GoWanStream") || !strings.Contains(body, "bottom-nav") {
			t.Errorf("GET %s tidak memuat layout panel", path)
		}
	}
	// Pengaturan menampilkan timezone aplikasi.
	_, body := do(t, c, "GET", e.srv.URL+"/pengaturan", nil)
	if !strings.Contains(body, "Asia/Jakarta") {
		t.Errorf("pengaturan tidak menampilkan timezone:\n%s", body)
	}
}

func TestCookieSecureBilaHTTPS(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin(t, newClient(t))
	c := newClient(t)
	_, body := do(t, c, "GET", e.srv.URL+"/login", nil)
	form := url.Values{
		"csrf_token": {csrfFrom(t, body)}, "username": {"admin"}, "password": {"password-kuat"},
	}
	req, err := http.NewRequest("POST", e.srv.URL+"/login", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-Proto", "https")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if sc := strings.Join(resp.Header.Values("Set-Cookie"), "\n"); !strings.Contains(sc, "Secure") {
		t.Errorf("X-Forwarded-Proto https tapi cookie tidak Secure:\n%s", sc)
	}
}

func TestPostTanpaCSRF403(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)

	resp, _ := do(t, c, "POST", e.srv.URL+"/logout", url.Values{})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST /logout tanpa CSRF = %d, mau 403", resp.StatusCode)
	}
	resp, _ = do(t, c, "POST", e.srv.URL+"/logout", url.Values{"csrf_token": {"salah"}})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST /logout CSRF salah = %d, mau 403", resp.StatusCode)
	}
	// Sesi tidak ikut tercabut oleh POST yang ditolak.
	resp, _ = do(t, c, "GET", e.srv.URL+"/", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sesi mati sesudah POST CSRF ditolak: GET / = %d", resp.StatusCode)
	}

	resp, _ = do(t, c, "POST", e.srv.URL+"/pengaturan/password", url.Values{
		"current_password": {"password-kuat"}, "new_password": {"password-baru"},
		"confirm_password": {"password-baru"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST ganti password tanpa CSRF = %d, mau 403", resp.StatusCode)
	}
}

func TestGantiPasswordMencabutSesiLain(t *testing.T) {
	e := newTestEnv(t)
	satu := newClient(t)
	e.setupAdmin(t, satu)
	dua := newClient(t)
	if resp, _ := e.login(t, dua, "admin", "password-kuat"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login sesi kedua = %d", resp.StatusCode)
	}

	// Password lama salah ditolak, password tidak berubah.
	_, body := do(t, satu, "GET", e.srv.URL+"/pengaturan", nil)
	csrfLama := csrfFrom(t, body)
	resp, body := do(t, satu, "POST", e.srv.URL+"/pengaturan/password", url.Values{
		"csrf_token": {csrfLama}, "current_password": {"bukan-password"},
		"new_password": {"password-baru"}, "confirm_password": {"password-baru"},
	})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Password lama salah") {
		t.Fatalf("ganti password lama salah = %d, mau 400 + pesan", resp.StatusCode)
	}

	// Ganti benar.
	resp, _ = do(t, satu, "POST", e.srv.URL+"/pengaturan/password", url.Values{
		"csrf_token": {csrfLama}, "current_password": {"password-kuat"},
		"new_password": {"password-baru"}, "confirm_password": {"password-baru"},
	})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/pengaturan?ok=password" {
		t.Fatalf("ganti password = %d -> %q, mau 303 -> /pengaturan?ok=password",
			resp.StatusCode, resp.Header.Get("Location"))
	}

	// Sesi lain tercabut, sesi ini tetap masuk.
	resp, _ = do(t, dua, "GET", e.srv.URL+"/", nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Errorf("sesi lain sesudah ganti password = %d -> %q, mau 303 -> /login",
			resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, body = do(t, satu, "GET", e.srv.URL+"/pengaturan", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sesi ini ikut tercabut: GET /pengaturan = %d", resp.StatusCode)
	}
	// Token CSRF terotasi: token lama ditolak.
	if csrfFrom(t, body) == csrfLama {
		t.Error("token CSRF tidak terotasi sesudah ganti password")
	}
	resp, _ = do(t, satu, "POST", e.srv.URL+"/logout", url.Values{"csrf_token": {csrfLama}})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("logout dengan CSRF lama = %d, mau 403", resp.StatusCode)
	}

	// Password lama tidak bisa login, password baru bisa.
	tiga := newClient(t)
	if resp, _ := e.login(t, tiga, "admin", "password-kuat"); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("login password lama = %d, mau 401", resp.StatusCode)
	}
	if resp, _ := e.login(t, tiga, "admin", "password-baru"); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("login password baru = %d, mau 303", resp.StatusCode)
	}
}

func TestLogoutMencabutSesi(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	e.logout(t, c)
	resp, _ := do(t, c, "GET", e.srv.URL+"/", nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Fatalf("GET / sesudah logout = %d -> %q, mau 303 -> /login",
			resp.StatusCode, resp.Header.Get("Location"))
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil || n != 0 {
		t.Errorf("sesi tersisa sesudah logout = %d, %v; mau 0", n, err)
	}
}

func TestSesiKedaluwarsaDitolak(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	if _, err := e.db.Exec(`UPDATE sessions SET expires_at = '2000-01-01T00:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	resp, _ := do(t, c, "GET", e.srv.URL+"/", nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Fatalf("sesi kedaluwarsa = %d -> %q, mau 303 -> /login",
			resp.StatusCode, resp.Header.Get("Location"))
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil || n != 0 {
		t.Errorf("sesi kedaluwarsa tidak dibersihkan: count=%d err=%v", n, err)
	}
}

func TestHeaderKeamanan(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	for _, path := range []string{"/", "/pengaturan", "/healthz"} {
		resp, _ := do(t, c, "GET", e.srv.URL+path, nil)
		h := resp.Header
		if h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q", path, h.Get("X-Content-Type-Options"))
		}
		if h.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: X-Frame-Options = %q", path, h.Get("X-Frame-Options"))
		}
		if h.Get("Referrer-Policy") == "" {
			t.Errorf("%s: Referrer-Policy kosong", path)
		}
		csp := h.Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'self'") || strings.Contains(csp, "unsafe-inline") ||
			strings.Contains(csp, "http") {
			t.Errorf("%s: CSP tidak ketat/self: %q", path, csp)
		}
		if h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control = %q, mau no-store", path, h.Get("Cache-Control"))
		}
	}
	// CSS sesuai panel acuan (audit 2026-12-26): token persis, kartu
	// flat tanpa shadow — satu-satunya shadow lembut kartu login
	// putih di atas gradasi, sesuai audit.
	resp, body := do(t, c, "GET", e.srv.URL+"/static/app.css", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /static/app.css = %d", resp.StatusCode)
	}
	for _, warna := range []string{
		"#0E1622", "#141E2C", "#1A2637", "#2A3A52", "#2B3A4F",
		"#2E9BFF", "#F43F3F", "#22C55E", "#5B5BD6", "#F05252",
		"#F59E0B", "#8B5CF6", "#FFC531", "#EC1C6B", "#8CA0B8",
	} {
		if !strings.Contains(body, warna) {
			t.Errorf("CSS tidak memuat warna panel acuan %s", warna)
		}
	}
	if n := strings.Count(body, "box-shadow"); n != 1 {
		t.Errorf("box-shadow muncul %d kali, mau 1 (kartu login saja)", n)
	}
	if strings.Contains(body, "text-shadow") {
		t.Error("CSS memuat text-shadow/glow, dilarang anti-slop")
	}
}

func TestRateLimitLogin(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin(t, newClient(t))
	c := newClient(t)
	for i := 0; i < loginDelayAfterFails; i++ {
		resp, _ := e.login(t, c, "admin", "password-salah")
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("gagal ke-%d = %d, mau 401", i+1, resp.StatusCode)
		}
	}
	// Percobaan berikutnya masuk jeda progresif: ditolak 429 bahkan
	// dengan password benar, tapi hanya selama jeda (lihat
	// TestLoginBenarSesudahJedaProgresif) — bukan kunci permanen.
	resp, body := e.login(t, c, "admin", "password-kuat")
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("login sesudah %d gagal = %d, mau 429", loginDelayAfterFails, resp.StatusCode)
	}
	if !strings.Contains(body, "Terlalu banyak percobaan") {
		t.Errorf("pesan rate limit tidak jelas: %s", body)
	}
}
