package web

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Regresi minor QA v0.1 (docs/qa-v0.1.md): favicon, step detik
// jadwal sekali, tombol Restart saat berhenti, toggle jadwal sekali
// terminal, pesan ulangi password.

func TestQAFaviconTersediaDanDitautkan(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	// Halaman auth (sebelum setup) menautkan favicon.
	_, body := do(t, c, "GET", e.srv.URL+"/setup", nil)
	if !strings.Contains(body, `rel="icon"`) || !strings.Contains(body, "/favicon.svg") {
		t.Errorf("halaman setup tidak menautkan favicon:\n%s", body)
	}
	e.setupAdmin(t, c)
	// Halaman panel (layout) juga.
	_, body = do(t, c, "GET", e.srv.URL+"/", nil)
	if !strings.Contains(body, `rel="icon"`) || !strings.Contains(body, "/favicon.svg") {
		t.Errorf("layout panel tidak menautkan favicon")
	}
	for _, path := range []string{"/favicon.svg", "/favicon.ico"} {
		resp, body := do(t, c, "GET", e.srv.URL+path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s = %d, mau 200", path, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "image/svg+xml") {
			t.Errorf("GET %s Content-Type %q, mau image/svg+xml", path, ct)
		}
		if !strings.Contains(body, "<svg") {
			t.Errorf("GET %s body bukan SVG: %q", path, body)
		}
	}
}

func TestQAPesanUlangiPassword(t *testing.T) {
	if got := validatePassword("password-kuat", "password-lain"); got != "Password yang diulangi tidak sama. Periksa lagi." {
		t.Errorf("validatePassword tidak sama = %q", got)
	}
}

func TestQARestartNonaktifSaatBerhenti(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	vid := insertWebAsset(t, e, "video", "ambient.mp4", 25, "ready", "")
	dest := buatTujuan(t, e, "YouTube", "rtmp://127.0.0.1/live", "key-12345678")
	if _, err := e.panel.streams.Create("Ambient", vid, 0, dest, true); err != nil {
		t.Fatal(err)
	}
	_, body := do(t, c, "GET", e.srv.URL+"/live", nil)
	if !strings.Contains(body, `data-action="restart" disabled`) {
		t.Errorf("Restart stream berhenti tidak disabled")
	}
	if strings.Contains(body, `data-action="start" disabled`) {
		t.Errorf("Start stream berhenti ikut disabled")
	}
	if !strings.Contains(body, `data-action="stop" disabled`) {
		t.Errorf("Stop stream berhenti tidak disabled")
	}
}

func TestQAJadwalSekaliStepDetikDanToggleTerminal(t *testing.T) {
	e := stopSchedulerEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	vid := insertWebAsset(t, e, "video", "ambient.mp4", 25, "ready", "")
	dest := buatTujuan(t, e, "YouTube", "rtmp://127.0.0.1/live", "key-12345678")
	st, err := e.panel.streams.Create("Ambient", vid, 0, dest, true)
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Asia/Jakarta")
	// Sekali masa depan berdetik 30: nilai form edit harus
	// mempertahankan detiknya (step=1 menerima detik).
	future := time.Now().In(loc).Add(48 * time.Hour).Truncate(time.Minute).Add(30 * time.Second)
	past := time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	rows := []struct {
		kind, start, next, window string
		enabled                   int
	}{
		// Terminal sekali: tidak boleh ada toggle.
		{"sekali", past, "", "selesai", 1},
		{"sekali", past, "", "dihentikan-manual", 0},
		// Sekali masa depan: toggle tetap ada.
		{"sekali", future.UTC().Format(time.RFC3339), future.UTC().Format(time.RFC3339), "", 1},
		{"sekali", future.Add(time.Hour).UTC().Format(time.RFC3339), "", "", 0},
		// Harian walau jendela terakhir selesai: toggle tetap ada.
		{"harian", "19:00", future.UTC().Format(time.RFC3339), "selesai", 1},
		// Regresi ronde 2: sekali terminal yang diedit ke masa
		// depan (window_state lama tidak direset scheduler.Update)
		// bukan terminal lagi. Aktif + next_run_at masa depan
		// punya Nonaktifkan; nonaktif + start masa depan (next
		// kosong) punya Aktifkan.
		{"sekali", future.Add(2 * time.Hour).UTC().Format(time.RFC3339), future.Add(2 * time.Hour).UTC().Format(time.RFC3339), "selesai", 1},
		{"sekali", future.Add(3 * time.Hour).UTC().Format(time.RFC3339), "", "gagal", 0},
	}
	for _, r := range rows {
		var next any
		if r.next != "" {
			next = r.next
		}
		if _, err := e.db.Exec(`INSERT INTO schedules
			(stream_id, kind, start_time, duration_minutes, days, enabled,
			 next_run_at, window_state)
			VALUES (?, ?, ?, 60, 127, ?, ?, ?)`,
			st.ID, r.kind, r.start, r.enabled, next, r.window); err != nil {
			t.Fatal(err)
		}
	}
	_, body := do(t, c, "GET", e.srv.URL+"/jadwal", nil)
	// Input datetime-local menerima detik.
	if !strings.Contains(body, `type="datetime-local"`) ||
		!strings.Contains(body, `step="1"`) {
		t.Errorf("input datetime-local tanpa step=1")
	}
	wantValue := fmt.Sprintf(`value="%s"`, future.Format("2006-01-02T15:04:05"))
	if !strings.Contains(body, wantValue) {
		t.Errorf("nilai form edit kehilangan detik, mau %s", wantValue)
	}
	// Fase streaming: toggle jadwal berlabel Jeda/Lanjutkan
	// (perilaku sama Nonaktifkan/Aktifkan lama).
	// Jeda: sekali masa depan aktif + harian + terminal
	// yang diedit ke masa depan aktif = 3.
	// Lanjutkan: sekali masa depan nonaktif + terminal yang
	// diedit ke masa depan nonaktif = 2.
	// Terminal murni sekali (2) tidak menyumbang toggle, Hapus 7.
	if n := strings.Count(body, ">Jeda<"); n != 3 {
		t.Errorf("tombol Jeda = %d, mau 3", n)
	}
	if n := strings.Count(body, ">Lanjutkan<"); n != 2 {
		t.Errorf("tombol Lanjutkan = %d, mau 2", n)
	}
	if n := strings.Count(body, ">Hapus<"); n != 7 {
		t.Errorf("tombol Hapus jadwal = %d, mau 7", n)
	}
}
