package web

// Tes regresi temuan reviewer Task 3: rate limit login (burst paralel,
// jeda progresif), route tak dikenal 404, dan rotasi token sesi saat
// ganti password.

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// postLoginRaw POST /login tanpa t.Fatalf (aman dari goroutine).
func postLoginRaw(c *http.Client, base, csrf, username, password string) (int, error) {
	form := url.Values{
		"csrf_token": {csrf}, "username": {username}, "password": {password},
	}
	req, err := http.NewRequest("POST", base+"/login", strings.NewReader(form.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}

// Burst 24 login salah paralel tidak boleh semuanya diverifikasi
// argon2: mayoritas harus ditolak 429 sebelum verify, yang sampai
// verify (401) paling banyak ambang jeda (5).
func TestLoginBurstParalelTerbatas(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin(t, newClient(t))

	const burst = 24
	clients := make([]*http.Client, burst)
	csrfs := make([]string, burst)
	for i := range clients {
		clients[i] = newClient(t)
		_, body := do(t, clients[i], "GET", e.srv.URL+"/login", nil)
		csrfs[i] = csrfFrom(t, body)
	}
	statuses := make([]int, burst)
	errs := make([]error, burst)
	var wg sync.WaitGroup
	for i := range clients {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			statuses[i], errs[i] = postLoginRaw(clients[i], e.srv.URL, csrfs[i], "admin", "password-salah")
		}(i)
	}
	wg.Wait()

	var n401, n429, lain int
	for i, st := range statuses {
		if errs[i] != nil {
			t.Fatalf("login burst ke-%d error: %v", i, errs[i])
		}
		switch st {
		case http.StatusUnauthorized:
			n401++
		case http.StatusTooManyRequests:
			n429++
		default:
			lain++
		}
	}
	if lain != 0 {
		t.Errorf("burst: %d status selain 401/429 (statuses %v)", lain, statuses)
	}
	if n401 > 5 {
		t.Errorf("burst: %d login sampai verify (401), mau <= 5 (statuses %v)", n401, statuses)
	}
	if n429 <= burst/2 {
		t.Errorf("burst: hanya %d ditolak 429 dari %d, mau mayoritas (statuses %v)", n429, burst, statuses)
	}
}

// Sesudah 5 gagal terverifikasi, percobaan berikutnya wajib menunggu
// jeda (5 detik pada tingkat pertama): password benar pun ditolak 429
// selama jeda, percobaan yang ditolak tidak memperpanjang jeda, dan
// password benar sesudah jeda lewat langsung lolos (tidak terkunci
// permanen, walau semua berbagi satu IP di belakang proxy).
func TestLoginBenarSesudahJedaProgresif(t *testing.T) {
	var nowNano atomic.Int64
	nowNano.Store(time.Now().UnixNano())
	e := newTestEnvMutate(t, func(s *Server) {
		s.limiter.now = func() time.Time { return time.Unix(0, nowNano.Load()) }
	})
	e.setupAdmin(t, newClient(t))
	c := newClient(t)

	for i := 0; i < 5; i++ {
		resp, _ := e.login(t, c, "admin", "password-salah")
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("gagal ke-%d = %d, mau 401", i+1, resp.StatusCode)
		}
	}
	// Password benar selama jeda: 429 + Retry-After + pesan tunggu.
	resp, body := e.login(t, c, "admin", "password-kuat")
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("login benar selama jeda = %d, mau 429", resp.StatusCode)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Error("429 jeda tanpa header Retry-After")
	}
	if !strings.Contains(body, "Tunggu") {
		t.Errorf("pesan jeda tidak menyebut tunggu: %s", body)
	}
	// 4 detik kemudian masih jeda; percobaan tertolak ini tidak boleh
	// memperpanjang jeda.
	nowNano.Add(int64(4 * time.Second))
	resp, _ = e.login(t, c, "admin", "password-kuat")
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("login benar di detik ke-4 jeda = %d, mau 429", resp.StatusCode)
	}
	// Lewat 5 detik dari gagal terakhir: password benar lolos.
	nowNano.Add(int64(2 * time.Second))
	resp, _ = e.login(t, c, "admin", "password-kuat")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("login benar sesudah jeda = %d -> %q, mau 303 -> /",
			resp.StatusCode, resp.Header.Get("Location"))
	}
	// Sukses mereset hitungan: satu gagal sesudahnya 401 biasa.
	e.logout(t, c)
	resp, _ = e.login(t, c, "admin", "password-salah")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("gagal sesudah sukses = %d, mau 401 (hitungan tereset)", resp.StatusCode)
	}
}

// Alamat tak dikenal: 404 bahasa Indonesia, bukan Beranda dan bukan
// 405 Inggris bawaan mux. GET /logout tidak mengakhiri sesi.
func TestRouteTidakDikenal404(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)

	for _, path := range []string{"/tidak-ada", "/logout", "/aset/"} {
		resp, body := do(t, c, "GET", e.srv.URL+path, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s = %d, mau 404", path, resp.StatusCode)
		}
		if !strings.Contains(body, "Halaman tidak ditemukan") {
			t.Errorf("GET %s: body bukan 404 Indonesia:\n%s", path, body)
		}
	}
	for _, path := range []string{"/tidak-ada", "/aset", "/"} {
		resp, body := do(t, c, "POST", e.srv.URL+path, url.Values{})
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("POST %s = %d, mau 404", path, resp.StatusCode)
		}
		if !strings.Contains(body, "Halaman tidak ditemukan") {
			t.Errorf("POST %s: body bukan 404 Indonesia:\n%s", path, body)
		}
	}
	// Sesi tidak berubah oleh GET /logout maupun 404 lain.
	resp, _ := do(t, c, "GET", e.srv.URL+"/", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET / sesudah 404 = %d, mau 200 (sesi utuh)", resp.StatusCode)
	}
	// Tanpa login pun 404 yang sama, bukan redirect.
	anon := newClient(t)
	resp, body := do(t, anon, "GET", e.srv.URL+"/tidak-ada", nil)
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(body, "Halaman tidak ditemukan") {
		t.Errorf("GET /tidak-ada tanpa login = %d, mau 404 Indonesia", resp.StatusCode)
	}
}

func sessionCookieValue(t *testing.T, c *http.Client, base string) string {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, cookie := range c.Jar.Cookies(u) {
		if cookie.Name == sessionCookie {
			return cookie.Value
		}
	}
	t.Fatal("cookie sesi tidak ada di jar")
	return ""
}

// Ganti password merotasi token sesi ini juga: cookie baru, token lama
// ditolak, sesi lain tetap dicabut, CSRF baru.
func TestGantiPasswordMerotasiTokenSesi(t *testing.T) {
	e := newTestEnv(t)
	satu := newClient(t)
	e.setupAdmin(t, satu)
	dua := newClient(t)
	if resp, _ := e.login(t, dua, "admin", "password-kuat"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login sesi kedua = %d", resp.StatusCode)
	}
	tokenLama := sessionCookieValue(t, satu, e.srv.URL)

	_, body := do(t, satu, "GET", e.srv.URL+"/pengaturan", nil)
	csrfLama := csrfFrom(t, body)
	resp, _ := do(t, satu, "POST", e.srv.URL+"/pengaturan/password", url.Values{
		"csrf_token": {csrfLama}, "current_password": {"password-kuat"},
		"new_password": {"password-baru"}, "confirm_password": {"password-baru"},
	})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/pengaturan?ok=password" {
		t.Fatalf("ganti password = %d -> %q, mau 303 -> /pengaturan?ok=password",
			resp.StatusCode, resp.Header.Get("Location"))
	}
	setCookie := strings.Join(resp.Header.Values("Set-Cookie"), "\n")
	if !strings.Contains(setCookie, sessionCookie+"=") {
		t.Fatalf("ganti password tanpa Set-Cookie sesi baru:\n%s", setCookie)
	}
	tokenBaru := sessionCookieValue(t, satu, e.srv.URL)
	if tokenBaru == tokenLama {
		t.Fatal("token sesi tidak terotasi sesudah ganti password")
	}

	// Token lama ditolak: GET / redirect login.
	manual := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	req, err := http.NewRequest("GET", e.srv.URL+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: tokenLama})
	respLama, err := manual.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	respLama.Body.Close()
	if respLama.StatusCode != http.StatusSeeOther || respLama.Header.Get("Location") != "/login" {
		t.Errorf("token lama GET / = %d -> %q, mau 303 -> /login",
			respLama.StatusCode, respLama.Header.Get("Location"))
	}

	// Token baru (jar sesi ini) masuk, sesi lain tercabut, CSRF baru.
	resp, body = do(t, satu, "GET", e.srv.URL+"/", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("token baru GET / = %d, mau 200", resp.StatusCode)
	}
	if csrfFrom(t, body) == csrfLama {
		t.Error("token CSRF tidak terotasi sesudah ganti password")
	}
	resp, _ = do(t, dua, "GET", e.srv.URL+"/", nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Errorf("sesi lain sesudah ganti password = %d -> %q, mau 303 -> /login",
			resp.StatusCode, resp.Header.Get("Location"))
	}
}

// Konkurensi verify argon2 tidak pernah melebihi semaphore global:
// stub verify memblokir, 12 login salah paralel — tepat
// argonMaxConcurrent yang masuk verify bersamaan, sisanya 429.
func TestKonkurensiArgon2Terbatas(t *testing.T) {
	var current, maxSeen, calls atomic.Int32
	release := make(chan struct{})
	e := newTestEnvMutate(t, func(s *Server) {
		s.verifyPassword = func(password, hash string) (bool, error) {
			calls.Add(1)
			n := current.Add(1)
			for {
				m := maxSeen.Load()
				if n <= m || maxSeen.CompareAndSwap(m, n) {
					break
				}
			}
			<-release
			current.Add(-1)
			return false, nil
		}
	})
	e.setupAdmin(t, newClient(t))

	const burst = 12
	clients := make([]*http.Client, burst)
	csrfs := make([]string, burst)
	for i := range clients {
		clients[i] = newClient(t)
		_, body := do(t, clients[i], "GET", e.srv.URL+"/login", nil)
		csrfs[i] = csrfFrom(t, body)
	}
	results := make(chan int, burst)
	for i := range clients {
		go func(i int) {
			st, err := postLoginRaw(clients[i], e.srv.URL, csrfs[i], "admin", "password-salah")
			if err != nil {
				st = -1
			}
			results <- st
		}(i)
	}
	// Selama verify terblokir, semua selain pemegang slot semaphore
	// harus sudah ditolak 429.
	want429 := burst - argonMaxConcurrent
	for i := 0; i < want429; i++ {
		select {
		case st := <-results:
			if st != http.StatusTooManyRequests {
				close(release)
				t.Fatalf("respons ke-%d selama verify terblokir = %d, mau 429", i+1, st)
			}
		case <-time.After(10 * time.Second):
			close(release)
			t.Fatalf("hanya %d respons 429 dalam 10 detik, mau %d", i, want429)
		}
	}
	if got := calls.Load(); got != argonMaxConcurrent {
		t.Errorf("verify terpanggil %d kali bersamaan, mau tepat %d", got, argonMaxConcurrent)
	}
	if got := maxSeen.Load(); got > argonMaxConcurrent {
		t.Errorf("konkurensi verify maksimum %d, mau <= %d", got, argonMaxConcurrent)
	}
	close(release)
	for i := 0; i < argonMaxConcurrent; i++ {
		select {
		case st := <-results:
			if st != http.StatusUnauthorized {
				t.Errorf("login pemegang slot = %d, mau 401", st)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("login pemegang slot tidak selesai sesudah release")
		}
	}
}

// Unit limiter: jadwal jeda bertingkat, reservasi paralel terhitung
// sebelum hasil, refund/sukses me-refund, penolakan tidak
// memperpanjang jeda, entri kedaluwarsa dilupakan.
func TestLoginLimiterJedaBertingkat(t *testing.T) {
	if loginDelay(0) != 0 || loginDelay(loginDelayAfterFails-1) != 0 {
		t.Error("di bawah ambang tidak boleh ada jeda")
	}
	tingkat := []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second, 60 * time.Second}
	for i, want := range tingkat {
		if got := loginDelay(loginDelayAfterFails + i); got != want {
			t.Errorf("loginDelay(%d) = %v, mau %v", loginDelayAfterFails+i, got, want)
		}
	}

	now := time.Unix(1_700_000_000, 0)
	l := newLoginLimiter()
	l.now = func() time.Time { return now }

	// Reservasi paralel: tepat ambang yang diterima sebelum ada hasil.
	var reservations []*loginReservation
	for i := 0; i < loginDelayAfterFails; i++ {
		r, _, outcome := l.reserve("admin")
		if outcome != reserveOK {
			t.Fatalf("reservasi ke-%d outcome %v, mau OK", i+1, outcome)
		}
		reservations = append(reservations, r)
	}
	if _, _, outcome := l.reserve("admin"); outcome != reserveBusy {
		t.Fatalf("reservasi melebihi ambang outcome %v, mau busy", outcome)
	}
	// Refund membebaskan slot; sukses menghapus hitungan.
	reservations[0].refund()
	r, _, outcome := l.reserve("admin")
	if outcome != reserveOK {
		t.Fatalf("reservasi sesudah refund outcome %v, mau OK", outcome)
	}
	reservations[0] = r
	for _, r := range reservations[1:] {
		r.fail()
	}
	reservations[0].success()
	if entry := l.entries["admin"]; entry != nil && entry.fails != 0 {
		t.Errorf("sukses tidak mereset gagal: %+v", entry)
	}

	// Gagal sampai ambang -> jeda; ditolak selama jeda tanpa
	// memperpanjang; sesudah jeda tepat satu yang boleh masuk.
	for i := 0; i < loginDelayAfterFails; i++ {
		r, _, outcome := l.reserve("admin")
		if outcome != reserveOK {
			t.Fatalf("gagal ke-%d outcome %v, mau OK", i+1, outcome)
		}
		r.fail()
	}
	if _, retry, outcome := l.reserve("admin"); outcome != reserveDelay || retry != 5*time.Second {
		t.Fatalf("selama jeda outcome %v retry %v, mau delay 5s", outcome, retry)
	}
	now = now.Add(4 * time.Second)
	if _, _, outcome := l.reserve("admin"); outcome != reserveDelay {
		t.Fatalf("detik ke-4 jeda outcome %v, mau delay", outcome)
	}
	now = now.Add(2 * time.Second) // 6 detik dari gagal terakhir
	r, _, outcome = l.reserve("admin")
	if outcome != reserveOK {
		t.Fatalf("sesudah jeda outcome %v, mau OK (penolakan tidak memperpanjang)", outcome)
	}
	if _, _, outcome := l.reserve("admin"); outcome != reserveBusy {
		t.Fatalf("paralel sesudah jeda outcome %v, mau busy (tepat satu)", outcome)
	}
	r.fail() // gagal ke-6: jeda naik 15 detik
	if _, retry, outcome := l.reserve("admin"); outcome != reserveDelay || retry != 15*time.Second {
		t.Fatalf("jeda tingkat dua outcome %v retry %v, mau delay 15s", outcome, retry)
	}

	// Username lain tidak ikut terjeda; entri kedaluwarsa dilupakan.
	if _, _, outcome := l.reserve("lain"); outcome != reserveOK {
		t.Errorf("username lain outcome %v, mau OK", outcome)
	}
	now = now.Add(loginFailWindow + time.Minute)
	r, _, outcome = l.reserve("admin")
	if outcome != reserveOK {
		t.Fatalf("sesudah kedaluwarsa outcome %v, mau OK", outcome)
	}
	r.fail()
	if _, _, outcome := l.reserve("admin"); outcome != reserveOK {
		t.Error("hitungan lama tidak dilupakan sesudah kedaluwarsa")
	}
}
