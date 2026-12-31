package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// insertWebAsset baris aset langsung untuk tes playlist.
func insertWebAsset(t *testing.T, e *testEnv, kind, name string, fps float64, readiness, reason string) int64 {
	t.Helper()
	var fpsVal any = fps
	if fps == 0 {
		fpsVal = nil
	}
	res, err := e.db.Exec(`INSERT INTO assets
		(kind, name, path, size_bytes, duration_seconds, video_codec,
		 audio_codec, width, height, fps, probe_status, readiness,
		 readiness_reason, thumbnail_path)
		VALUES (?, ?, ?, 1000, 60, 'h264', 'aac', 1920, 1080, ?,
		 'selesai', ?, ?, '')`,
		kind, name, "assets/"+kind+"/"+name, fpsVal, readiness, reason)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestPlaylistLiveAuthCSRF(t *testing.T) {
	e := newTestEnv(t)
	anon := newClient(t)
	for _, path := range []string{"/playlist", "/live"} {
		resp, _ := do(t, anon, "GET", e.srv.URL+path, nil)
		if resp.StatusCode != http.StatusSeeOther {
			t.Errorf("GET %s anon = %d, mau 303 login", path, resp.StatusCode)
		}
	}
	c := newClient(t)
	e.setupAdmin(t, c)
	// POST tanpa CSRF ditolak 403 di semua route baru.
	for _, path := range []string{
		"/playlist", "/playlist/1/ubah", "/playlist/1/hapus",
		"/playlist/1/item", "/playlist/1/item/1/hapus",
		"/playlist/1/item/1/naik", "/playlist/1/item/1/turun",
		"/playlist/1/urutan", "/playlist/buat",
		"/playlist/1/judul", "/playlist/1/judul/1/ubah",
		"/playlist/1/judul/1/hapus",
		"/playlist/1/thumbnail/folder", "/playlist/1/thumbnail/file",
		"/playlist/1/thumbnail/hapus",
		"/live/tujuan", "/live/tujuan/1/ubah", "/live/tujuan/1/hapus",
	} {
		resp, _ := do(t, c, "POST", e.srv.URL+path, url.Values{"nama": {"X"}})
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("POST %s tanpa CSRF = %d, mau 403", path, resp.StatusCode)
		}
	}
}

func TestPlaylistAlurWebPeringatanDanInjeksi(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	vidA := insertWebAsset(t, e, "video", "ambient-a.mp4", 29.97, "ready", "")
	vidB := insertWebAsset(t, e, "video", "ambient-b.mp4", 25, "not_ready",
		"Keyframe terlalu jarang.")
	audio := insertWebAsset(t, e, "audio", "lagu.mp3", 0, "ready", "")

	_, body := do(t, c, "GET", e.srv.URL+"/playlist", nil)
	csrf := csrfFrom(t, body)
	for _, mau := range []string{"Video Playlist", "Muxing Playlist",
		"Judul Playlist", "Thumbnail Playlist", "Urutan Video Terpilih",
		"BUAT PLAYLIST", "Cari nama playlist..."} {
		if !strings.Contains(body, mau) {
			t.Errorf("halaman Koleksi tidak memuat %q", mau)
		}
	}
	// Nama berisi HTML harus ter-escape (injeksi template aman).
	resp, _ := do(t, c, "POST", e.srv.URL+"/playlist", url.Values{
		"csrf_token": {csrf}, "nama": {`<script>alert(1)</script>`},
		"mode": {"acak"}, "loop": {"1"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("buat playlist = %d", resp.StatusCode)
	}
	_, body = do(t, c, "GET", e.srv.URL+"/playlist", nil)
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatal("nama playlist tidak ter-escape")
	}
	var plID int64
	if err := e.db.QueryRow(`SELECT id FROM playlists`).Scan(&plID); err != nil {
		t.Fatal(err)
	}
	add := func(assetID int64) *http.Response {
		resp, _ := do(t, c, "POST",
			fmt.Sprintf("%s/playlist/%d/item", e.srv.URL, plID),
			url.Values{"csrf_token": {csrf}, "aset_id": {fmt.Sprint(assetID)}})
		return resp
	}
	add(vidA)
	// Audio ditolak jelas lewat redirect galat.
	resp = add(audio)
	loc := resp.Header.Get("Location")
	if !strings.Contains(loc, "galat=") {
		t.Errorf("tambah audio Location = %q, mau galat", loc)
	}
	_, body = do(t, c, "GET", e.srv.URL+loc, nil)
	if !strings.Contains(body, "hanya bisa diisi video") {
		t.Error("pesan penolakan audio tidak tampil")
	}
	add(vidB)
	add(vidA) // dobel boleh
	_, body = do(t, c, "GET", e.srv.URL+"/playlist", nil)
	// Peringatan fps beda (29.97 vs 25) + BELUM READY tampil.
	for _, mau := range []string{"Peringatan isi playlist", "FPS antar item beda",
		"BELUM READY", "3 video", "3:00 total"} {
		if !strings.Contains(body, mau) {
			t.Errorf("halaman playlist tidak memuat %q", mau)
		}
	}
	// Pencarian toolbar menyaring koleksi; pemilih modal memuat
	// video + badge SEDANG DIPAKAI untuk yang sudah masuk playlist.
	_, body = do(t, c, "GET", e.srv.URL+"/playlist?cari=tidak-ada-koleksi-ini", nil)
	if !strings.Contains(body, "Tidak ada koleksi yang cocok") {
		t.Error("pencarian toolbar tidak menyaring koleksi")
	}
	_, body = do(t, c, "GET", e.srv.URL+"/playlist", nil)
	if !strings.Contains(body, "ambient-b.mp4") || !strings.Contains(body, "SEDANG DIPAKAI") {
		t.Error("pemilih modal tidak memuat video/badge SEDANG DIPAKAI")
	}
	// Reorder JSON (drag) + naik/turun form.
	var itemIDs []int64
	rows, _ := e.db.Query(`SELECT id FROM playlist_items ORDER BY position`)
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		itemIDs = append(itemIDs, id)
	}
	rows.Close()
	form := url.Values{"csrf_token": {csrf}}
	for i := len(itemIDs) - 1; i >= 0; i-- {
		form.Add("item_id", fmt.Sprint(itemIDs[i]))
	}
	resp, body = do(t, c, "POST",
		fmt.Sprintf("%s/playlist/%d/urutan", e.srv.URL, plID), form)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"ok":true`) {
		t.Errorf("reorder = %d %s", resp.StatusCode, body)
	}
	resp, _ = do(t, c, "POST",
		fmt.Sprintf("%s/playlist/%d/item/%d/naik", e.srv.URL, plID, itemIDs[0]),
		url.Values{"csrf_token": {csrf}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("naik = %d", resp.StatusCode)
	}
}

func TestTujuanWebKeyTidakTampilUtuh(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	key := "rahasia-stream-key-9876"
	_, body := do(t, c, "GET", e.srv.URL+"/live", nil)
	csrf := csrfFrom(t, body)
	if !strings.Contains(body, "Buat stream") || !strings.Contains(body, "Belum ada stream") {
		t.Error("halaman Live harus menampilkan bagian stream (Task 7)")
	}
	resp, _ := do(t, c, "POST", e.srv.URL+"/live/tujuan", url.Values{
		"csrf_token": {csrf}, "nama": {"YouTube Utama"},
		"url": {"rtmp://a.rtmp.youtube.com/live2"}, "stream_key": {key},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("buat tujuan = %d", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); strings.Contains(loc, key) {
		t.Fatal("stream key bocor di URL redirect")
	}
	_, body = do(t, c, "GET", e.srv.URL+"/live", nil)
	if strings.Contains(body, key) {
		t.Fatal("stream key tampil utuh di halaman Live")
	}
	if !strings.Contains(body, "••••9876") {
		t.Error("mask ••••+4 terakhir tidak tampil")
	}
	var destID int64
	e.db.QueryRow(`SELECT id FROM destinations`).Scan(&destID)

	// URL berkredensial/query ditolak, key ketikan tidak dipantulkan.
	resp, _ = do(t, c, "POST", e.srv.URL+"/live/tujuan", url.Values{
		"csrf_token": {csrf}, "nama": {"Jahat"},
		"url": {"rtmp://user:pass@h/live?key=" + key}, "stream_key": {key},
	})
	loc := resp.Header.Get("Location")
	if !strings.Contains(loc, "galat=") || strings.Contains(loc, key) {
		t.Errorf("URL jahat Location = %q", loc)
	}
	_, body = do(t, c, "GET", e.srv.URL+loc, nil)
	if strings.Contains(body, key) {
		t.Fatal("key tampil di halaman sesudah penolakan")
	}

	// Edit key kosong = tidak berubah; ganti eksplisit berubah.
	resp, _ = do(t, c, "POST",
		fmt.Sprintf("%s/live/tujuan/%d/ubah", e.srv.URL, destID), url.Values{
			"csrf_token": {csrf}, "nama": {"YouTube Utama"},
			"url": {"rtmp://a.rtmp.youtube.com/live2"}, "stream_key_baru": {""},
		})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("ubah tujuan = %d", resp.StatusCode)
	}
	if got, err := e.panel.destinations.DecryptKey(destID); err != nil || got != key {
		t.Errorf("key berubah padahal form kosong: %q %v", got, err)
	}
	newKey := "key-baru-5555"
	do(t, c, "POST", fmt.Sprintf("%s/live/tujuan/%d/ubah", e.srv.URL, destID),
		url.Values{
			"csrf_token": {csrf}, "nama": {"YouTube Utama"},
			"url":             {"rtmp://a.rtmp.youtube.com/live2"},
			"stream_key_baru": {newKey},
		})
	if got, _ := e.panel.destinations.DecryptKey(destID); got != newKey {
		t.Errorf("ganti key eksplisit gagal: %q", got)
	}
	_, body = do(t, c, "GET", e.srv.URL+"/live", nil)
	if strings.Contains(body, newKey) || !strings.Contains(body, "••••5555") {
		t.Error("key baru tampil utuh / mask salah")
	}
}

func TestGuardHapusWebMenyebutStream(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	_, body := do(t, c, "GET", e.srv.URL+"/playlist", nil)
	csrf := csrfFrom(t, body)
	do(t, c, "POST", e.srv.URL+"/playlist", url.Values{
		"csrf_token": {csrf}, "nama": {"P"}, "mode": {"urut"}, "loop": {"1"},
	})
	do(t, c, "POST", e.srv.URL+"/live/tujuan", url.Values{
		"csrf_token": {csrf}, "nama": {"YT"},
		"url": {"rtmp://a.rtmp.youtube.com/live2"}, "stream_key": {"key-12345678"},
	})
	// Baris stream langsung di DB (fitur stream Task 6-7).
	if _, err := e.db.Exec(`INSERT INTO streams
		(name, playlist_id, destination_id) VALUES ('Live Ambient', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/playlist/1/hapus", "/live/tujuan/1/hapus"} {
		resp, _ := do(t, c, "POST", e.srv.URL+path,
			url.Values{"csrf_token": {csrf}})
		loc := resp.Header.Get("Location")
		_, body = do(t, c, "GET", e.srv.URL+loc, nil)
		if !strings.Contains(body, "Live Ambient") {
			t.Errorf("guard %s tidak menyebut nama stream:\n%s", path, body)
		}
	}
	var n int
	e.db.QueryRow(`SELECT (SELECT COUNT(*) FROM playlists) +
		(SELECT COUNT(*) FROM destinations)`).Scan(&n)
	if n != 2 {
		t.Errorf("playlist/tujuan terhapus padahal dipakai stream: sisa %d", n)
	}
}

// Modal Video/Muxing Playlist wizard ber-tab: nama tetap di atas,
// tab Pilih [Video] -> Lanjut -> Urutan ber-count -> Simpan
// (muxing tab Pilih dua kolom Video|Audio), Simpan hanya tampil
// di tab Urutan dan mengirim field semua tab (termasuk panel
// tersembunyi), edit terisi dari data-*-ids kartu.
func TestModalPlaylistWizard(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	vidA := insertWebAsset(t, e, "video", "tab-a.mp4", 30, "ready", "")
	vidB := insertWebAsset(t, e, "video", "tab-b.mp4", 30, "ready", "")
	audA := insertWebAsset(t, e, "audio", "tab-a.mp3", 0, "ready", "")
	audB := insertWebAsset(t, e, "audio", "tab-b.mp3", 0, "ready", "")

	_, body := do(t, c, "GET", e.srv.URL+"/playlist?jenis=video", nil)
	csrf := csrfFrom(t, body)
	// Struktur wizard video: 2 tab (Pilih Video | Urutan), nama
	// sebelum tab, urutan hidden, kaki awal Batal + Lanjut dengan
	// Simpan tersembunyi, tanpa tab/kolom audio.
	for _, mau := range []string{
		`data-tab-awal="pilih"`,
		`data-tab-btn="pilih">Pilih Video</button>`,
		`data-tab-btn="urutan">Urutan <span class="pill-count" data-urutan-count>0</span>`,
		`data-picker="video" data-tab-panel="pilih"`,
		`data-tab-panel="urutan" hidden`,
		`Urutan Video Terpilih (<span data-order-count="video">0</span>)`,
		`data-order-list="video"`, `data-order-empty="video"`,
		`data-filter-folder`, `data-filter-search`, `data-pilih-semua`,
		`data-modal-error`, `data-wizard-lanjut>Lanjut</button>`,
		`id="modal-koleksi-submit" hidden`,
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("modal video tidak memuat %q", mau)
		}
	}
	if strings.Contains(body, `data-picker="audio"`) ||
		strings.Contains(body, `data-order-list="audio"`) ||
		strings.Contains(body, `picker-grid`) {
		t.Error("modal video tidak boleh punya kolom/daftar audio")
	}
	if iNama, iTab := strings.Index(body, `id="koleksi-nama"`),
		strings.Index(body, `data-tab-btn="pilih"`); iNama < 0 || iTab < 0 || iNama > iTab {
		t.Error("nama playlist harus tetap di atas tab")
	}
	iPanelUrutan := strings.Index(body, `data-tab-panel="urutan"`)
	iLanjut := strings.Index(body, `data-wizard-lanjut`)
	iSimpan := strings.Index(body, `id="modal-koleksi-submit"`)
	if !(0 <= iPanelUrutan && iPanelUrutan < iLanjut && iLanjut < iSimpan) {
		t.Error("kaki wizard harus sesudah panel: Batal + Lanjut lalu Simpan")
	}

	// Validasi kosong server tetap jelas (JS menahan submit lebih
	// dulu, server jaring pengaman terakhir).
	resp, _ := do(t, c, "POST", e.srv.URL+"/playlist/buat", url.Values{
		"csrf_token": {csrf}, "jenis": {"video"}, "nama": {"Kosong"},
	})
	_, body = do(t, c, "GET", e.srv.URL+resp.Header.Get("Location"), nil)
	if !strings.Contains(body, "Pilih minimal satu video dulu.") {
		t.Error("simpan video kosong harus ditolak pesan jelas")
	}
	resp, _ = do(t, c, "POST", e.srv.URL+"/playlist/buat", url.Values{
		"csrf_token": {csrf}, "jenis": {"muxing"}, "nama": {"Kosong"},
		"video_id": {fmt.Sprint(vidA)},
	})
	_, body = do(t, c, "GET", e.srv.URL+resp.Header.Get("Location"), nil)
	if !strings.Contains(body, "Pilih minimal satu audio untuk sisi audio muxing.") {
		t.Error("simpan muxing tanpa audio harus ditolak pesan jelas")
	}

	// Buat muxing: field tab video + tab audio terkirim sekaligus
	// walau salah satu panel tersembunyi saat Simpan ditekan.
	resp, _ = do(t, c, "POST", e.srv.URL+"/playlist/buat", url.Values{
		"csrf_token": {csrf}, "jenis": {"muxing"}, "nama": {"Mux Tab"},
		"video_id": {fmt.Sprint(vidB), fmt.Sprint(vidA)},
		"audio_id": {fmt.Sprint(audA), fmt.Sprint(audB)},
	})
	if loc := resp.Header.Get("Location"); strings.Contains(loc, "galat=") {
		t.Fatalf("buat muxing gagal: %s", loc)
	}
	var muxID int64
	if err := e.db.QueryRow(
		`SELECT id FROM playlists WHERE kind = 'muxing'`).Scan(&muxID); err != nil {
		t.Fatal(err)
	}
	isi := func(side string) []int64 {
		rows, err := e.db.Query(`SELECT asset_id FROM playlist_items
			WHERE playlist_id = ? AND side = ? ORDER BY position`, muxID, side)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []int64
		for rows.Next() {
			var id int64
			rows.Scan(&id)
			out = append(out, id)
		}
		return out
	}
	if got := isi("video"); len(got) != 2 || got[0] != vidB || got[1] != vidA {
		t.Errorf("isi video muxing = %v, mau [%d %d]", got, vidB, vidA)
	}
	if got := isi("audio"); len(got) != 2 || got[0] != audA || got[1] != audB {
		t.Errorf("isi audio muxing = %v, mau [%d %d]", got, audA, audB)
	}

	// Struktur wizard muxing: 2 tab (Pilih | Urutan ber-count
	// gabungan), tab Pilih dua kolom berjudul Video kiri Audio
	// kanan (picker-grid), tab Urutan dua daftar berdampingan
	// (order-grid), kaki awal Lanjut + Simpan tersembunyi, kartu
	// edit terisi ids kedua sisi sesuai urutan tersimpan.
	_, body = do(t, c, "GET", e.srv.URL+"/playlist?jenis=muxing", nil)
	for _, mau := range []string{
		`class="modal modal-wide modal-muxing"`,
		`data-tab-btn="pilih">Pilih</button>`,
		`data-tab-btn="urutan">Urutan <span class="pill-count" data-urutan-count>0 video • 0 audio</span>`,
		`data-tab-panel="pilih"><div class="picker-grid">`,
		`<h4 class="picker-title">Video</h4>`,
		`<h4 class="picker-title">Audio</h4>`,
		`data-picker="video"`, `data-picker="audio"`,
		`class="order-grid"`,
		`Urutan Audio Terpilih (<span data-order-count="audio">0</span>)`,
		`data-order-list="audio"`,
		`data-wizard-lanjut>Lanjut</button>`,
		`id="modal-koleksi-submit" hidden`,
		fmt.Sprintf(`data-video-ids="%d,%d"`, vidB, vidA),
		fmt.Sprintf(`data-audio-ids="%d,%d"`, audA, audB),
	} {
		if !strings.Contains(body, mau) {
			t.Errorf("modal muxing tidak memuat %q", mau)
		}
	}
	if strings.Contains(body, `>Pilih Video</button>`) ||
		strings.Contains(body, `>Pilih Audio</button>`) {
		t.Error("muxing tidak boleh punya tab Pilih Video/Pilih Audio terpisah")
	}
	iPilih := strings.Index(body, `data-tab-btn="pilih"`)
	iUrutan := strings.Index(body, `data-tab-btn="urutan"`)
	if !(0 <= iPilih && iPilih < iUrutan) {
		t.Error("urutan tab muxing harus Pilih | Urutan")
	}
	iKolomVideo := strings.Index(body, `data-picker="video"`)
	iKolomAudio := strings.Index(body, `data-picker="audio"`)
	iPanelUrutan = strings.Index(body, `data-tab-panel="urutan"`)
	if !(0 <= iKolomVideo && iKolomVideo < iKolomAudio &&
		iKolomAudio < iPanelUrutan) {
		t.Error("kolom tab Pilih harus Video kiri, Audio kanan, sebelum panel Urutan")
	}

	// Edit muxing: urutan baru kedua sisi terkirim + tersimpan.
	resp, _ = do(t, c, "POST",
		fmt.Sprintf("%s/playlist/%d/ubah", e.srv.URL, muxID), url.Values{
			"csrf_token": {csrf}, "jenis": {"muxing"}, "nama": {"Mux Tab 2"},
			"video_id": {fmt.Sprint(vidA)},
			"audio_id": {fmt.Sprint(audB), fmt.Sprint(audA)},
		})
	if loc := resp.Header.Get("Location"); strings.Contains(loc, "galat=") {
		t.Fatalf("edit muxing gagal: %s", loc)
	}
	if got := isi("video"); len(got) != 1 || got[0] != vidA {
		t.Errorf("edit isi video = %v, mau [%d]", got, vidA)
	}
	if got := isi("audio"); len(got) != 2 || got[0] != audB || got[1] != audA {
		t.Errorf("edit isi audio = %v, mau [%d %d]", got, audB, audA)
	}

	// Halaman judul tidak merender modal playlist mati; modal nama
	// tetap ada berpenanda data-open untuk ?modal=baru/edit-.
	_, body = do(t, c, "GET", e.srv.URL+"/playlist?jenis=judul", nil)
	if strings.Contains(body, `id="modal-koleksi"`) {
		t.Error("halaman judul tidak boleh merender modal playlist")
	}
	if !strings.Contains(body, `id="modal-nama"`) {
		t.Error("halaman judul harus tetap punya modal nama grup")
	}

	// JS wizard: count live, Lanjut/klik tab Urutan tervalidasi
	// sama, kaki per tab, kolom kosong ditandai + difokuskan.
	_, js := do(t, c, "GET", e.srv.URL+"/static/playlist.js", nil)
	for _, mau := range []string{
		"data-urutan-count", "urutanLabel", "validateSelection",
		"wizardFoot", "syncWizardFoot", "lanjutKeUrutan",
		"data-wizard-lanjut", "data-modal-error",
		// Klik tab Urutan manual setara Lanjut (capture mendahului
		// handler tab generik, aktivasi tanpa validasi dicegah).
		`tabRoot.addEventListener("click"`, "e.stopPropagation()",
		// Enter/submit implisit di tab Pilih setara Lanjut.
		`getAttribute("data-tab-aktif") !== "urutan"`,
		// Validasi kosong menandai + memfokuskan kolom yang kosong.
		"tandaiKolomKosong(hasil.side)", "fokusKolomKosong(hasil.side)",
		"picker-kosong",
		`data-order-list="' + side + '"`,
	} {
		if !strings.Contains(js, mau) {
			t.Errorf("playlist.js tidak memuat %q", mau)
		}
	}
}
