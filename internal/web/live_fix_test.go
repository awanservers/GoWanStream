package web

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// Tes regresi fixer Task 7 (reviewer 2026-12-22): konfirmasi
// peringatan terikat hash alasan yang ditampilkan, edit stream
// terserialisasi dengan gerbang start, SSE klien macet tidak
// memblokir shutdown, SSE tutup sesudah logout/sesi dicabut.

var peringatanHashRe = regexp.MustCompile(`name="peringatan_hash" value="([0-9a-f]+)"`)

func hashPeringatanDariHalaman(t *testing.T, body string) string {
	t.Helper()
	m := peringatanHashRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("hidden peringatan_hash tidak ada di halaman Live")
	}
	return m[1]
}

// Halaman menampilkan alasan A; sumber berubah jadi alasan B sebelum
// submit: konfirmasi hash A harus ditolak menyebut B dan tidak jalan.
// Hash B (muat ulang) diterima. Sama untuk restart. Ready tanpa
// peringatan tetap start langsung tanpa konfirmasi/hash.
func TestKonfirmasiPeringatanTerikatHash(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	vid := makeWebVideo(t, e, "berisiko.mp4", 6)
	setReason := func(reason string) {
		t.Helper()
		if _, err := e.db.Exec(`UPDATE assets SET readiness = 'not_ready',
			readiness_reason = ? WHERE id = ?`, reason, vid); err != nil {
			t.Fatal(err)
		}
	}
	setReason("Alasan A: keyframe terlalu jarang.")
	// Tujuan mati: start yang diterima masuk starting/retrying,
	// cukup untuk membuktikan gerbangnya, tanpa listener RTMP.
	dest := buatTujuan(t, e, "Mati", "rtmp://127.0.0.1:1/live", "key-hash-1111")
	csrf := liveCSRF(t, e, c)
	id := buatStreamHTTP(t, e, c, csrf, "Live Hash", vid, 0, dest)

	_, body := do(t, c, "GET", e.srv.URL+"/live", nil)
	hashA := hashPeringatanDariHalaman(t, body)
	if n := len(peringatanHashRe.FindAllString(body, -1)); n < 2 {
		t.Errorf("peringatan_hash muncul %d kali, mau di form Start dan Restart", n)
	}
	if !strings.Contains(body, "Alasan A") {
		t.Fatal("halaman tidak menampilkan alasan A")
	}

	// Sumber berubah sesudah halaman dibuka.
	setReason("Alasan B: codec tidak didukung platform.")
	loc, body := postLive(t, e, c, fmt.Sprintf("/live/stream/%d/start", id),
		url.Values{"csrf_token": {csrf}, "konfirmasi": {"1"}, "peringatan_hash": {hashA}})
	if !strings.Contains(loc, "galat=") || !strings.Contains(body, "Alasan B") ||
		!strings.Contains(strings.ToLower(body), "muat ulang") {
		t.Errorf("start konfirmasi basi A->B: loc=%s body memuat B=%v muat ulang=%v",
			loc, strings.Contains(body, "Alasan B"),
			strings.Contains(strings.ToLower(body), "muat ulang"))
	}
	if snap, _ := e.panel.engine.Snapshot(id); snap.Status.Active() {
		t.Fatalf("stream jalan dengan konfirmasi basi: %s", snap.Status)
	}
	var runs int
	e.db.QueryRow(`SELECT COUNT(*) FROM runs`).Scan(&runs)
	if runs != 0 {
		t.Errorf("runs = %d padahal start ditolak", runs)
	}
	// Konfirmasi tanpa hash sama sekali juga ditolak menyebut alasan kini.
	loc, body = postLive(t, e, c, fmt.Sprintf("/live/stream/%d/start", id),
		url.Values{"csrf_token": {csrf}, "konfirmasi": {"1"}})
	if !strings.Contains(loc, "galat=") || !strings.Contains(body, "Alasan B") {
		t.Errorf("start konfirmasi tanpa hash: loc=%s", loc)
	}

	// Muat ulang: hash B beda dari hash A dan diterima.
	_, body = do(t, c, "GET", e.srv.URL+"/live", nil)
	hashB := hashPeringatanDariHalaman(t, body)
	if hashB == hashA {
		t.Fatal("hash alasan B sama dengan hash alasan A")
	}
	loc, _ = postLive(t, e, c, fmt.Sprintf("/live/stream/%d/start", id),
		url.Values{"csrf_token": {csrf}, "konfirmasi": {"1"}, "peringatan_hash": {hashB}})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("start hash B ditolak: %s", loc)
	}
	if snap, _ := e.panel.engine.Snapshot(id); !snap.Status.Active() {
		t.Fatalf("start hash B tidak jalan: %s", snap.Status)
	}
	postLive(t, e, c, fmt.Sprintf("/live/stream/%d/stop", id),
		url.Values{"csrf_token": {csrf}})
	waitSnapshot(t, e, id, "stopped", 15*time.Second)

	// Restart konfirmasi basi juga ditolak menyebut alasan baru.
	setReason("Alasan C: resolusi tidak standar.")
	loc, body = postLive(t, e, c, fmt.Sprintf("/live/stream/%d/restart", id),
		url.Values{"csrf_token": {csrf}, "konfirmasi": {"1"}, "peringatan_hash": {hashB}})
	if !strings.Contains(loc, "galat=") || !strings.Contains(body, "Alasan C") {
		t.Errorf("restart konfirmasi basi B->C: loc=%s", loc)
	}
	if snap, _ := e.panel.engine.Snapshot(id); snap.Status.Active() {
		t.Fatalf("restart basi jalan: %s", snap.Status)
	}
	_, body = do(t, c, "GET", e.srv.URL+"/live", nil)
	hashC := hashPeringatanDariHalaman(t, body)
	loc, _ = postLive(t, e, c, fmt.Sprintf("/live/stream/%d/restart", id),
		url.Values{"csrf_token": {csrf}, "konfirmasi": {"1"}, "peringatan_hash": {hashC}})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("restart hash C ditolak: %s", loc)
	}
	postLive(t, e, c, fmt.Sprintf("/live/stream/%d/stop", id),
		url.Values{"csrf_token": {csrf}})
	waitSnapshot(t, e, id, "stopped", 15*time.Second)

	// Sumber jadi READY: start langsung tanpa konfirmasi/hash.
	if _, err := e.db.Exec(`UPDATE assets SET readiness = 'ready',
		readiness_reason = '' WHERE id = ?`, vid); err != nil {
		t.Fatal(err)
	}
	loc, _ = postLive(t, e, c, fmt.Sprintf("/live/stream/%d/start", id),
		url.Values{"csrf_token": {csrf}})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("start ready tanpa konfirmasi ditolak: %s", loc)
	}
	postLive(t, e, c, fmt.Sprintf("/live/stream/%d/stop", id),
		url.Values{"csrf_token": {csrf}})
	waitSnapshot(t, e, id, "stopped", 15*time.Second)
}

// Edit stream harus ikut kunci per stream yang sama dengan
// start/stop/restart/hapus: selagi kunci dipegang gerbang start,
// edit menunggu dan belum mengubah apa pun.
func TestEditStreamIkutKunciGerbangStart(t *testing.T) {
	e := newTestEnv(t)
	c1 := newClient(t)
	e.setupAdmin(t, c1)
	c2 := newClient(t)
	if resp, _ := e.login(t, c2, "admin", "password-kuat"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login client kedua = %d", resp.StatusCode)
	}
	vid := insertWebAsset(t, e, "video", "a.mp4", 30, "ready", "")
	dest := buatTujuan(t, e, "Mati", "rtmp://127.0.0.1:1/live", "key-edit-2222")
	csrf1 := liveCSRF(t, e, c1)
	csrf2 := liveCSRF(t, e, c2)
	id := buatStreamHTTP(t, e, c1, csrf1, "Nama Lama", vid, 0, dest)

	unlock := e.panel.streamLock(id)
	done := make(chan string, 1)
	go func() {
		resp, _ := do(t, c2, "POST",
			fmt.Sprintf("%s/live/stream/%d/ubah", e.srv.URL, id), url.Values{
				"csrf_token": {csrf2}, "nama": {"Nama Baru"},
				"aset_id": {fmt.Sprint(vid)}, "tujuan_id": {fmt.Sprint(dest)},
				"loop": {"1"},
			})
		done <- resp.Header.Get("Location")
	}()
	select {
	case loc := <-done:
		unlock()
		t.Fatalf("edit selesai selagi kunci gerbang start dipegang: %s", loc)
	case <-time.After(400 * time.Millisecond):
	}
	var name string
	e.db.QueryRow(`SELECT name FROM streams WHERE id = ?`, id).Scan(&name)
	if name != "Nama Lama" {
		unlock()
		t.Fatalf("edit mengubah DB selagi kunci dipegang: %q", name)
	}
	unlock()
	select {
	case loc := <-done:
		if strings.Contains(loc, "galat=") {
			t.Fatalf("edit sesudah kunci lepas ditolak: %s", loc)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("edit tidak selesai sesudah kunci lepas")
	}
	e.db.QueryRow(`SELECT name FROM streams WHERE id = ?`, id).Scan(&name)
	if name != "Nama Baru" {
		t.Errorf("nama sesudah edit = %q", name)
	}
}

// Balapan edit sumber vs start berkonfirmasi hash lama harus selalu
// konsisten: edit menang -> start ditolak menyebut alasan baru dan
// tidak jalan; start menang -> yang jalan snapshot sumber lama yang
// sudah dikonfirmasi, edit berlaku sesudahnya. Tidak pernah jalan
// dengan sumber baru yang belum dikonfirmasi.
func TestBalapanEditVsStartKonfirmasiKonsisten(t *testing.T) {
	e := newTestEnv(t)
	c1 := newClient(t)
	e.setupAdmin(t, c1)
	c2 := newClient(t)
	if resp, _ := e.login(t, c2, "admin", "password-kuat"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login client kedua = %d", resp.StatusCode)
	}
	vidB := makeWebVideo(t, e, "sumber-b.mp4", 6)
	vidC := makeWebVideo(t, e, "sumber-c.mp4", 6)
	for id, reason := range map[int64]string{
		vidB: "Alasan B: GOP jarang.",
		vidC: "Alasan C: codec asing.",
	} {
		if _, err := e.db.Exec(`UPDATE assets SET readiness = 'not_ready',
			readiness_reason = ? WHERE id = ?`, reason, id); err != nil {
			t.Fatal(err)
		}
	}
	dest := buatTujuan(t, e, "Mati", "rtmp://127.0.0.1:1/live", "key-balap-edit-3333")
	csrf1 := liveCSRF(t, e, c1)
	csrf2 := liveCSRF(t, e, c2)

	for ronde := 0; ronde < 5; ronde++ {
		name := fmt.Sprintf("Balap Edit %d", ronde)
		id := buatStreamHTTP(t, e, c1, csrf1, name, vidB, 0, dest)
		_, body := do(t, c1, "GET", e.srv.URL+"/live", nil)
		// Hash stream ronde ini: ambil dari form-nya sendiri lewat
		// urutan kemunculan tidak aman; pakai warnings langsung.
		warnings, err := e.panel.streams.Warnings(id)
		if err != nil {
			t.Fatal(err)
		}
		hashB := warningsHash(warnings)
		if !strings.Contains(body, hashB) {
			t.Fatalf("ronde %d: hash warnings tidak tampil di halaman", ronde)
		}

		var wg sync.WaitGroup
		locs := make([]string, 2)
		jobs := []struct {
			c    *http.Client
			path string
			form url.Values
		}{
			{c1, fmt.Sprintf("/live/stream/%d/start", id), url.Values{
				"csrf_token": {csrf1}, "konfirmasi": {"1"}, "peringatan_hash": {hashB}}},
			{c2, fmt.Sprintf("/live/stream/%d/ubah", id), url.Values{
				"csrf_token": {csrf2}, "nama": {name},
				"aset_id": {fmt.Sprint(vidC)}, "tujuan_id": {fmt.Sprint(dest)},
				"loop": {"1"}}},
		}
		for i, job := range jobs {
			wg.Add(1)
			go func(i int, job struct {
				c    *http.Client
				path string
				form url.Values
			}) {
				defer wg.Done()
				resp, _ := do(t, job.c, "POST", e.srv.URL+job.path, job.form)
				locs[i] = resp.Header.Get("Location")
			}(i, job)
		}
		wg.Wait()

		startOK := !strings.Contains(locs[0], "galat=")
		editOK := !strings.Contains(locs[1], "galat=")
		if !editOK {
			t.Fatalf("ronde %d: edit ditolak: %s", ronde, locs[1])
		}
		snap, _ := e.panel.engine.Snapshot(id)
		var assetID int64
		e.db.QueryRow(`SELECT asset_id FROM streams WHERE id = ?`, id).Scan(&assetID)
		if assetID != vidC {
			t.Fatalf("ronde %d: edit tidak tersimpan, asset_id=%d", ronde, assetID)
		}
		if startOK {
			// Start menang: snapshot yang jalan wajib sumber B yang
			// dikonfirmasi, bukan C.
			if !snap.Status.Active() {
				t.Fatalf("ronde %d: start diterima tapi tidak aktif: %s", ronde, snap.Status)
			}
			joined := strings.Join(snap.PlayOrder, " ")
			if !strings.Contains(joined, "sumber-b.mp4") ||
				strings.Contains(joined, "sumber-c.mp4") {
				t.Fatalf("ronde %d: jalan dengan sumber tak terkonfirmasi: PlayOrder=%v",
					ronde, snap.PlayOrder)
			}
			postLive(t, e, c1, fmt.Sprintf("/live/stream/%d/stop", id),
				url.Values{"csrf_token": {csrf1}})
			waitSnapshot(t, e, id, "stopped", 15*time.Second)
		} else {
			// Edit menang: start ditolak dan tidak jalan.
			if snap.Status.Active() {
				t.Fatalf("ronde %d: start ditolak tapi aktif: %s", ronde, snap.Status)
			}
		}
		// Bersihkan stream ronde ini supaya halaman/hash ronde
		// berikutnya tidak tercampur.
		postLive(t, e, c1, fmt.Sprintf("/live/stream/%d/hapus", id),
			url.Values{"csrf_token": {csrf1}})
	}
}

// SSE harus berhenti sesudah logout dan sesudah sesi dicabut,
// bukan terus mengirim status/log ke koneksi lama.
func TestSSETutupSesudahLogoutDanSesiDicabut(t *testing.T) {
	e := newTestEnvMutate(t, func(s *Server) {
		s.sseTick = 50 * time.Millisecond
		s.sseHeartbeat = 50 * time.Millisecond
	})
	c := newClient(t)
	e.setupAdmin(t, c)

	sc := bukaSSE(t, e, c, e.srv.URL)
	sc.tungguBaris(t, "event awal", 5*time.Second, func(l string) bool {
		return strings.HasPrefix(l, "data:")
	})
	e.logout(t, c)
	select {
	case <-sc.done:
	case <-time.After(3 * time.Second):
		t.Fatal("SSE tetap terbuka sesudah logout")
	}

	// Login lagi, lalu sesi dicabut langsung di DB (mis. ganti
	// password dari perangkat lain).
	if resp, _ := e.login(t, c, "admin", "password-kuat"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login ulang = %d", resp.StatusCode)
	}
	sc2 := bukaSSE(t, e, c, e.srv.URL)
	sc2.tungguBaris(t, "event awal kedua", 5*time.Second, func(l string) bool {
		return strings.HasPrefix(l, "data:")
	})
	if _, err := e.db.Exec(`DELETE FROM sessions`); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sc2.done:
	case <-time.After(3 * time.Second):
		t.Fatal("SSE tetap terbuka sesudah sesi dicabut")
	}
}

// Klien SSE yang berhenti membaca tidak boleh memblokir shutdown
// atau membocorkan goroutine/subscriber: handler kena deadline
// tulis pendek lalu selesai sendiri.
func TestSSEKlienMacetTidakMemblokirShutdown(t *testing.T) {
	e := newTestEnvMutate(t, func(s *Server) {
		s.sseTick = 2 * time.Millisecond
		s.sseHeartbeat = 50 * time.Millisecond
		s.sseWriteTimeout = 500 * time.Millisecond
	})
	c := newClient(t)
	e.setupAdmin(t, c)
	vid := insertWebAsset(t, e, "video", "a.mp4", 30, "ready", "")
	dest := buatTujuan(t, e, "Mati", "rtmp://127.0.0.1:1/live", "key-macet-4444")
	// Payload status besar: 250 stream, dikirim tiap tick.
	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 250; i++ {
		if _, err := tx.Exec(`INSERT INTO streams (name, asset_id, destination_id)
			VALUES (?, ?, ?)`, fmt.Sprintf("Stream Macet %03d", i), vid, dest); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	// Server kedua meniru main: panel.Close() lalu srv.Shutdown.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: e.panel.Handler()}
	go srv.Serve(ln)
	defer srv.Close()

	runtime.GC()
	time.Sleep(100 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	// Klien mentah: kirim request SSE ber-cookie sesi, lalu tidak
	// pernah membaca. Receive buffer kecil supaya jendela TCP cepat
	// penuh dan handler benar-benar nyangkut di Write.
	u, _ := url.Parse(e.srv.URL)
	var cookie string
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == sessionCookie {
			cookie = ck.Value
		}
	}
	if cookie == "" {
		t.Fatal("cookie sesi tidak ditemukan")
	}
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(4096)
	}
	if _, err := fmt.Fprintf(conn,
		"GET /live/events HTTP/1.1\r\nHost: %s\r\nCookie: %s=%s\r\n\r\n",
		ln.Addr().String(), sessionCookie, cookie); err != nil {
		t.Fatal(err)
	}
	// Beri waktu buffer kernel penuh + handler nyangkut di Write.
	time.Sleep(2 * time.Second)

	mulai := time.Now()
	e.panel.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown dengan klien SSE macet: %v (sesudah %s)", err, time.Since(mulai))
	}
	if dur := time.Since(mulai); dur > 2500*time.Millisecond {
		t.Fatalf("shutdown makan %s, mau cepat jauh di bawah deadline", dur)
	}
	// Goroutine handler + subscriber kembali ke baseline.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= baseline+3 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("goroutine tidak kembali ke baseline: awal %d sekarang %d",
		baseline, runtime.NumGoroutine())
}
