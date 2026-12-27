package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Audit visual 2026-12-27: tab tampilan (Beranda/Pengaturan/
// YouTube API/modal) dan pagination daftar panjang (Koleksi,
// detail grup, Live aktif/terjadwal) 12 per halaman. Item halaman
// 2 harus terjangkau, tab aktif ter-render, submit lama tetap jalan.
func TestAuditVisualTabDanPagination(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)

	// 30 grup judul, grup pertama berisi 30 judul.
	var grupID int64
	for i := 1; i <= 30; i++ {
		res, err := e.db.Exec(`INSERT INTO playlists (name, kind) VALUES (?, 'judul')`,
			fmt.Sprintf("Grup Judul %02d", i))
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			grupID, _ = res.LastInsertId()
		}
	}
	for i := 1; i <= 30; i++ {
		if _, err := e.db.Exec(`INSERT INTO title_items
			(playlist_id, position, title) VALUES (?, ?, ?)`,
			grupID, i, fmt.Sprintf("Judul Item %02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	// Tujuan + playlist video untuk sesi.
	res, err := e.db.Exec(`INSERT INTO destinations (name, rtmp_url, platform)
		VALUES ('Tujuan Audit', 'rtmp://a.rtmp.youtube.com/live2', 'youtube')`)
	if err != nil {
		t.Fatal(err)
	}
	destID, _ := res.LastInsertId()
	res, err = e.db.Exec(`INSERT INTO playlists (name, kind) VALUES ('Playlist Audit', 'video')`)
	if err != nil {
		t.Fatal(err)
	}
	plID, _ := res.LastInsertId()
	// 30 sesi manual (tab Aktif) + 30 sesi terjadwal.
	for i := 1; i <= 30; i++ {
		created := fmt.Sprintf("2026-12-%02dT00:00:00Z", i)
		if _, err := e.db.Exec(`INSERT INTO streams
			(name, playlist_id, destination_id, status, owner, created_at)
			VALUES (?, ?, ?, 'stopped', 'manual', ?)`,
			fmt.Sprintf("Sesi Manual %02d", i), plID, destID, created); err != nil {
			t.Fatal(err)
		}
		res, err := e.db.Exec(`INSERT INTO streams
			(name, playlist_id, destination_id, status, owner, created_at)
			VALUES (?, ?, ?, 'stopped', 'jadwal', ?)`,
			fmt.Sprintf("Sesi Jadwal %02d", i), plID, destID, created)
		if err != nil {
			t.Fatal(err)
		}
		sid, _ := res.LastInsertId()
		if _, err := e.db.Exec(`INSERT INTO schedules
			(stream_id, kind, start_time, duration_minutes, days, enabled, next_run_at)
			VALUES (?, 'harian', '19:00', 120, 127, 1, '2027-01-05T12:00:00Z')`,
			sid); err != nil {
			t.Fatal(err)
		}
	}

	get := func(path string) string {
		t.Helper()
		resp, body := do(t, c, "GET", e.srv.URL+path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d", path, resp.StatusCode)
		}
		return body
	}
	harus := func(body, path string, mau ...string) {
		t.Helper()
		for _, m := range mau {
			if !strings.Contains(body, m) {
				t.Errorf("GET %s tidak memuat %q", path, m)
			}
		}
	}
	tidak := func(body, path string, mau ...string) {
		t.Helper()
		for _, m := range mau {
			if strings.Contains(body, m) {
				t.Errorf("GET %s memuat %q, mau tidak", path, m)
			}
		}
	}

	// Koleksi: 12 halaman 1, sisanya halaman 2-3.
	body := get("/playlist?jenis=judul")
	harus(body, "/playlist?jenis=judul", "Grup Judul 01", "Grup Judul 12",
		"Halaman 1 dari 3", "30 koleksi", "data-auto-search")
	tidak(body, "/playlist?jenis=judul", "Grup Judul 13", ">Terapkan<")
	body = get("/playlist?jenis=judul&halaman=2")
	harus(body, "halaman=2", "Grup Judul 13", "Grup Judul 24", "Halaman 2 dari 3")
	tidak(body, "halaman=2", "Grup Judul 01", "Grup Judul 25")
	// Halaman kelewat jatuh ke halaman terakhir.
	body = get("/playlist?jenis=judul&halaman=99")
	harus(body, "halaman=99", "Halaman 3 dari 3", "Grup Judul 30")

	// Detail grup judul ber-pagination, search tetap jalan.
	detail := fmt.Sprintf("/playlist?jenis=judul&detail=%d", grupID)
	body = get(detail)
	harus(body, detail, "Judul Item 01", "Judul Item 12", "Halaman 1 dari 3")
	tidak(body, detail, "Judul Item 13", ">Cari<")
	body = get(detail + "&halaman=2")
	harus(body, detail+" halaman=2", "Judul Item 13", "Judul Item 24")
	body = get(detail + "&halaman=3")
	harus(body, detail+" halaman=3", "Judul Item 25", "Judul Item 30")
	body = get(detail + "&cari=Item+07")
	harus(body, detail+" cari", "Judul Item 07")
	tidak(body, detail+" cari", "Judul Item 08")

	// Live aktif + terjadwal ber-pagination.
	body = get("/live?tab=aktif")
	harus(body, "/live?tab=aktif", "Sesi Manual 30", "Halaman 1 dari 3",
		`data-tab-btn="tujuan"`, `data-tab-btn="youtube"`, "data-auto-search")
	tidak(body, "/live?tab=aktif", "Sesi Manual 01<", ">Cari<")
	body = get("/live?tab=aktif&halaman=3")
	harus(body, "aktif halaman=3", "Sesi Manual 01", "Halaman 3 dari 3")
	body = get("/live?tab=terjadwal")
	harus(body, "/live?tab=terjadwal", "Sesi Jadwal 01", "Halaman 1 dari 3",
		`data-tab-btn="jadwal"`)
	tidak(body, "/live?tab=terjadwal", "Sesi Jadwal 30<")
	body = get("/live?tab=terjadwal&halaman=3")
	harus(body, "terjadwal halaman=3", "Sesi Jadwal 30", "Halaman 3 dari 3")

	// Beranda ber-tab, semua bagian tetap ter-render.
	body = get("/")
	harus(body, "/", `data-tab-btn="ringkasan"`, `data-tab-btn="jadwal"`,
		`data-tab-btn="aset"`, `data-tab-btn="riwayat"`, "Status Stream",
		"Riwayat terakhir")

	// Pengaturan: tab dari query, panel nonaktif tersembunyi,
	// form kedua tab tetap ada (submit per tab).
	body = get("/pengaturan?tab=password")
	harus(body, "/pengaturan?tab=password",
		`data-tab-awal="password"`,
		`data-tab-panel="password">`,
		`action="/pengaturan/password"`, `action="/pengaturan/aplikasi"`)
	tidak(body, "/pengaturan?tab=password", `data-tab-panel="password" hidden`)
	body = get("/pengaturan")
	harus(body, "/pengaturan", `data-tab-awal="aplikasi"`,
		`data-tab-panel="password" hidden`)
	// Galat ganti password membuka tab Password lagi.
	_, body = do(t, c, "POST", e.srv.URL+"/pengaturan/password", url.Values{
		"csrf_token":       {csrfFrom(t, body)},
		"current_password": {"salah"},
		"new_password":     {"password-baru-kuat"},
		"confirm_password": {"password-baru-kuat"},
	})
	harus(body, "POST password salah", `data-tab-awal="password"`,
		"Password lama salah")

	// YouTube API ber-tab Kredensial/Channel.
	body = get("/youtube-api?tab=channel")
	harus(body, "/youtube-api?tab=channel", `data-tab-awal="channel"`,
		`data-tab-panel="channel">`, `data-tab-panel="kredensial" hidden`,
		"Channel tertaut", "Kredensial Google")
	body = get("/youtube-api")
	harus(body, "/youtube-api", `data-tab-awal="kredensial"`,
		`data-tab-panel="channel" hidden`)

	// shell.js membawa logika tab + auto-search.
	body = get("/static/shell.js")
	harus(body, "/static/shell.js", "data-tab-root", "data-auto-search",
		"data-tab-btn")
}
