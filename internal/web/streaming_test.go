package web

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/awanservers/GoWanStream/internal/engine"
	"github.com/awanservers/GoWanStream/internal/scheduler"
)

// Tes fase Streaming tahap 1: modal manual (Manual Video +
// playlist, RTMP lokal asli), Jadwalkan multi-slot anti tumpang
// tindih satu tujuan, folder live, platform preset, Reaktivasi
// wajib konfirmasi, Ubah Stop, Jeda/Lanjutkan.

func TestStreamingManualVideoRTMP(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	csrf := liveCSRF(t, e, c)
	v1 := makeWebVideo(t, e, "manual-a.mp4", 3)
	v2 := makeWebVideo(t, e, "manual-b.mp4", 3)
	rtmp := newRTMPTes(t)
	rtmp.start()
	loc, body := postLive(t, e, c, "/live/manual", url.Values{
		"csrf_token": {csrf}, "nama": {"Manual Dua Video"},
		"sumber": {"manual"}, "video_id": {fmt.Sprint(v2), fmt.Sprint(v1)},
		"mode_putar": {"loop-urut"}, "platform": {"custom"},
		"url": {rtmp.url()}, "stream_key": {"key-manual-9876"},
	})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("manual gagal: %s", loc)
	}
	if strings.Contains(body, "key-manual-9876") {
		t.Fatal("stream key tampil utuh")
	}
	if !strings.Contains(body, "••••9876") || !strings.Contains(body, "Custom RTMP") {
		t.Error("kartu manual tidak memuat platform/key masked")
	}
	var streamID int64
	if err := e.db.QueryRow(`SELECT id FROM streams WHERE name = 'Manual Dua Video'`).
		Scan(&streamID); err != nil {
		t.Fatal(err)
	}
	rows, err := e.db.Query(`SELECT asset_id FROM stream_videos
		WHERE stream_id = ? ORDER BY position`, streamID)
	if err != nil {
		t.Fatal(err)
	}
	var order []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		order = append(order, id)
	}
	rows.Close()
	if len(order) != 2 || order[0] != v2 || order[1] != v1 {
		t.Fatalf("urutan manual tersimpan = %v, mau [%d %d]", order, v2, v1)
	}
	waitSnapshot(t, e, streamID, engine.StatusLive, 15*time.Second)
	// STOP lewat endpoint modal konfirmasi.
	postLive(t, e, c, fmt.Sprintf("/live/stream/%d/stop", streamID),
		url.Values{"csrf_token": {csrf}})
	waitSnapshot(t, e, streamID, engine.StatusStopped, 15*time.Second)
	var platform, source string
	if err := e.db.QueryRow(`SELECT platform, source_label FROM runs
		WHERE stream_id = ? ORDER BY id DESC LIMIT 1`, streamID).
		Scan(&platform, &source); err != nil {
		t.Fatal(err)
	}
	if platform != "custom" || !strings.Contains(source, "Manual Video") {
		t.Errorf("snapshot riwayat = %q/%q", platform, source)
	}
}

func TestStreamingManualPlaylistTujuanLamaRTMP(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	csrf := liveCSRF(t, e, c)
	vid := makeWebVideo(t, e, "playlist-a.mp4", 3)
	pl, err := e.panel.playlists.CreateWithItems("Ambient Playlist", "video",
		[]int64{vid}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rtmp := newRTMPTes(t)
	rtmp.start()
	// Tujuan lama (dibuat jalur lama) tetap terpakai di modal.
	dest := buatTujuan(t, e, "Tujuan Lama", rtmp.url(), "key-lama-4321")
	loc, body := postLive(t, e, c, "/live/manual", url.Values{
		"csrf_token": {csrf}, "sumber": {"playlist"},
		"playlist_id": {fmt.Sprint(pl.ID)}, "mode_putar": {"loop-acak"},
		"tujuan_id": {fmt.Sprint(dest)},
	})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("manual playlist gagal: %s", loc)
	}
	if !strings.Contains(body, "Tujuan Lama") || strings.Contains(body, "key-lama-4321") {
		t.Error("tujuan lama tidak tampil aman")
	}
	var streamID int64
	if err := e.db.QueryRow(`SELECT id FROM streams WHERE playlist_id = ?`, pl.ID).
		Scan(&streamID); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, e, streamID, engine.StatusLive, 15*time.Second)
	postLive(t, e, c, fmt.Sprintf("/live/stream/%d/stop", streamID),
		url.Values{"csrf_token": {csrf}})
	waitSnapshot(t, e, streamID, engine.StatusStopped, 15*time.Second)
}

func TestStreamingJadwalkanMultiSlotSebagianGagal(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	csrf := liveCSRF(t, e, c)
	vid := makeWebVideo(t, e, "slot-a.mp4", 3)
	pl, err := e.panel.playlists.CreateWithItems("Slot Playlist", "video",
		[]int64{vid}, nil)
	if err != nil {
		t.Fatal(err)
	}
	dest := buatTujuan(t, e, "Slot Tujuan", "rtmp://127.0.0.1:1935/live", "key-slot-1111")
	// Jadwal lain di tujuan sama 20:00-21:00 menabrak slot 2 saja.
	lain, err := e.panel.streams.CreateMode("Sesi Lain", 0, pl.ID, dest, "loop-urut")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.panel.scheduler.Create(scheduler.Input{
		StreamID: lain.ID, Kind: scheduler.KindHarian, Clock: "20:00",
		DurationMinutes: 60, Days: 127, Enabled: true, FolderID: -1,
	}); err != nil {
		t.Fatal(err)
	}
	loc, body := postLive(t, e, c, "/live/jadwalkan", url.Values{
		"csrf_token": {csrf}, "nama": {"Slot Harian"},
		"playlist_id": {fmt.Sprint(pl.ID)}, "mode_putar": {"loop"},
		"tujuan_id": {fmt.Sprint(dest)}, "tipe": {"setiap-hari"},
		"jam": {"19:00"}, "durasi_chip": {"60"},
		"multi_slot": {"1"}, "jumlah_sesi": {"3"}, "jeda_menit": {"0"},
	})
	_ = loc
	if !strings.Contains(body, "2 dari 3 slot") || !strings.Contains(body, "slot 2") {
		t.Fatalf("laporan gagal sebagian tidak jujur: %s", loc)
	}
	var nSched, nStream int
	e.db.QueryRow(`SELECT COUNT(*) FROM schedules`).Scan(&nSched)
	e.db.QueryRow(`SELECT COUNT(*) FROM streams WHERE name LIKE 'Slot Harian%'`).Scan(&nStream)
	if nSched != 3 || nStream != 2 {
		t.Fatalf("jadwal=%d stream slot=%d, mau 3/2 (slot gagal tanpa yatim)",
			nSched, nStream)
	}
}

func TestStreamingFolderCRUDDanPindah(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	csrf := liveCSRF(t, e, c)
	vid := makeWebVideo(t, e, "folder-a.mp4", 3)
	dest := buatTujuan(t, e, "Folder Tujuan", "rtmp://127.0.0.1:1935/live", "key-folder-2222")
	streamID := buatStreamHTTP(t, e, c, csrf, "Sesi Folder", vid, 0, dest)
	sch, err := e.panel.scheduler.Create(scheduler.Input{
		StreamID: streamID, Kind: scheduler.KindHarian, Clock: "19:00",
		DurationMinutes: 60, Days: 127, Enabled: true, FolderID: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.db.Exec(`INSERT INTO runs
		(stream_id, stream_name, owner, started_at, finished_at, result)
		VALUES (?, 'Sesi Folder', 'manual', '2026-12-26T12:00:00Z',
		 '2026-12-26T13:00:00Z', 'selesai')`, streamID)
	if err != nil {
		t.Fatal(err)
	}
	runID, _ := res.LastInsertId()

	loc, _ := postLive(t, e, c, "/live/folder", url.Values{
		"csrf_token": {csrf}, "nama": {"Channel Utama"}, "tab": {"aktif"},
	})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("buat folder gagal: %s", loc)
	}
	var folderID int64
	if err := e.db.QueryRow(`SELECT id FROM live_folders WHERE name = 'Channel Utama'`).
		Scan(&folderID); err != nil {
		t.Fatal(err)
	}
	// Nama dobel ditolak.
	loc, _ = postLive(t, e, c, "/live/folder", url.Values{
		"csrf_token": {csrf}, "nama": {"channel utama"}, "tab": {"aktif"},
	})
	if !strings.Contains(loc, "galat=") {
		t.Fatal("folder nama dobel harus ditolak")
	}
	for _, mv := range []struct {
		jenis string
		id    int64
	}{{"sesi", streamID}, {"jadwal", sch.ID}, {"riwayat", runID}} {
		loc, _ = postLive(t, e, c, "/live/folder/pindah", url.Values{
			"csrf_token": {csrf}, "jenis": {mv.jenis},
			"id": {fmt.Sprint(mv.id)}, "folder_id": {fmt.Sprint(folderID)},
			"tab": {"aktif"},
		})
		if strings.Contains(loc, "galat=") {
			t.Fatalf("pindah %s gagal: %s", mv.jenis, loc)
		}
	}
	// Hapus folder berisi ditolak.
	loc, body := postLive(t, e, c, fmt.Sprintf("/live/folder/%d/hapus", folderID),
		url.Values{"csrf_token": {csrf}, "tab": {"aktif"}})
	if !strings.Contains(loc, "galat=") || !strings.Contains(body, "3 entri (1 sesi, 1 jadwal, 1 riwayat)") {
		t.Fatalf("hapus folder berisi harus ditolak + hitungan tampil: %s", loc)
	}
	// Rename lalu keluarkan semua, hapus berhasil.
	postLive(t, e, c, fmt.Sprintf("/live/folder/%d/rename", folderID),
		url.Values{"csrf_token": {csrf}, "nama": {"Utama Baru"}, "tab": {"aktif"}})
	for _, mv := range []struct {
		jenis string
		id    int64
	}{{"sesi", streamID}, {"jadwal", sch.ID}, {"riwayat", runID}} {
		postLive(t, e, c, "/live/folder/pindah", url.Values{
			"csrf_token": {csrf}, "jenis": {mv.jenis},
			"id": {fmt.Sprint(mv.id)}, "folder_id": {"0"}, "tab": {"aktif"},
		})
	}
	loc, _ = postLive(t, e, c, fmt.Sprintf("/live/folder/%d/hapus", folderID),
		url.Values{"csrf_token": {csrf}, "tab": {"aktif"}})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("hapus folder kosong gagal: %s", loc)
	}
}

func TestStreamingPlatformPresetTujuan(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	csrf := liveCSRF(t, e, c)
	// URL kiriman form diabaikan untuk preset YouTube/Facebook.
	postLive(t, e, c, "/live/tujuan", url.Values{
		"csrf_token": {csrf}, "nama": {"YT Preset"}, "platform": {"youtube"},
		"url": {"rtmp://jahat.example/live"}, "stream_key": {"key-yt-3333"},
	})
	postLive(t, e, c, "/live/tujuan", url.Values{
		"csrf_token": {csrf}, "nama": {"FB Preset"}, "platform": {"facebook"},
		"url": {"rtmp://jahat.example/live"}, "stream_key": {"key-fb-4444"},
	})
	var ytURL, fbURL string
	e.db.QueryRow(`SELECT rtmp_url FROM destinations WHERE name = 'YT Preset'`).Scan(&ytURL)
	e.db.QueryRow(`SELECT rtmp_url FROM destinations WHERE name = 'FB Preset'`).Scan(&fbURL)
	if ytURL != "rtmp://a.rtmp.youtube.com/live2" {
		t.Errorf("URL youtube = %q", ytURL)
	}
	if fbURL != "rtmps://live-api-s.facebook.com:443/rtmp/" {
		t.Errorf("URL facebook = %q", fbURL)
	}
}

func TestStreamingReaktivasiWajibKonfirmasi(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	csrf := liveCSRF(t, e, c)
	vid := makeWebVideo(t, e, "reaktivasi-a.mp4", 3)
	rtmp := newRTMPTes(t)
	rtmp.start()
	dest := buatTujuan(t, e, "Reaktivasi Tujuan", rtmp.url(), "key-reak-5555")
	streamID := buatStreamHTTP(t, e, c, csrf, "Sesi Reaktivasi", vid, 0, dest)
	res, err := e.db.Exec(`INSERT INTO runs
		(stream_id, stream_name, owner, started_at, finished_at, result, platform)
		VALUES (?, 'Sesi Reaktivasi', 'manual', '2026-12-26T12:00:00Z',
		 '2026-12-26T13:00:00Z', 'selesai', 'custom')`, streamID)
	if err != nil {
		t.Fatal(err)
	}
	runID, _ := res.LastInsertId()
	// Tanpa konfirmasi modal: tidak jalan.
	loc, _ := postLive(t, e, c, fmt.Sprintf("/live/riwayat/%d/reaktivasi", runID),
		url.Values{"csrf_token": {csrf}})
	if !strings.Contains(loc, "galat=") {
		t.Fatal("reaktivasi tanpa konfirmasi harus ditolak")
	}
	if snap, _ := e.panel.engine.Snapshot(streamID); snap.Status.Active() {
		t.Fatal("reaktivasi tanpa konfirmasi tidak boleh live")
	}
	// Tab riwayat memuat modal konfirmasi.
	_, body := do(t, c, "GET", e.srv.URL+"/live?tab=riwayat", nil)
	if !strings.Contains(body, fmt.Sprintf("modal-reaktivasi-%d", runID)) ||
		!strings.Contains(body, "live sekarang juga") {
		t.Error("modal konfirmasi reaktivasi tidak tampil")
	}
	// Dengan konfirmasi: live.
	loc, _ = postLive(t, e, c, fmt.Sprintf("/live/riwayat/%d/reaktivasi", runID),
		url.Values{"csrf_token": {csrf}, "konfirmasi": {"1"}})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("reaktivasi berkonfirmasi gagal: %s", loc)
	}
	waitSnapshot(t, e, streamID, engine.StatusLive, 15*time.Second)
	postLive(t, e, c, fmt.Sprintf("/live/stream/%d/stop", streamID),
		url.Values{"csrf_token": {csrf}})
	waitSnapshot(t, e, streamID, engine.StatusStopped, 15*time.Second)
}

func TestStreamingUbahStopDanJeda(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	csrf := liveCSRF(t, e, c)
	vid := makeWebVideo(t, e, "ubahstop-a.mp4", 3)
	rtmp := newRTMPTes(t)
	rtmp.start()
	dest := buatTujuan(t, e, "Ubah Stop Tujuan", rtmp.url(), "key-stop-6666")
	streamID := buatStreamHTTP(t, e, c, csrf, "Sesi Ubah Stop", vid, 0, dest)
	postLive(t, e, c, fmt.Sprintf("/live/stream/%d/start", streamID),
		url.Values{"csrf_token": {csrf}})
	waitSnapshot(t, e, streamID, engine.StatusLive, 15*time.Second)
	jakarta, _ := time.LoadLocation("Asia/Jakarta")
	loc, _ := postLive(t, e, c, fmt.Sprintf("/live/stream/%d/ubah-stop", streamID),
		url.Values{"csrf_token": {csrf},
			"stop_pada": {time.Now().In(jakarta).Add(2 * time.Hour).Format("2006-01-02T15:04")}})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("ubah stop gagal: %s", loc)
	}
	// Majukan waktu stop ke masa lalu lalu tick scheduler.
	if _, err := e.db.Exec(`UPDATE streams SET stop_at = ? WHERE id = ?`,
		time.Now().Add(-time.Minute).UTC().Format(time.RFC3339), streamID); err != nil {
		t.Fatal(err)
	}
	e.panel.scheduler.Tick()
	waitSnapshot(t, e, streamID, engine.StatusStopped, 15*time.Second)
	var reason string
	if err := e.db.QueryRow(`SELECT error_message FROM runs WHERE stream_id = ?
		ORDER BY id DESC LIMIT 1`, streamID).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reason, scheduler.StopAtReason) {
		t.Errorf("alasan berhenti = %q, mau memuat %q", reason, scheduler.StopAtReason)
	}

	// Jeda/Lanjutkan badge DIJEDA.
	sch, err := e.panel.scheduler.Create(scheduler.Input{
		StreamID: streamID, Kind: scheduler.KindHarian, Clock: "19:00",
		DurationMinutes: 60, Days: 127, Enabled: true, FolderID: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	postLive(t, e, c, fmt.Sprintf("/jadwal/%d/aktif", sch.ID),
		url.Values{"csrf_token": {csrf}, "aktif": {"0"}})
	_, body := do(t, c, "GET", e.srv.URL+"/live?tab=terjadwal", nil)
	if !strings.Contains(body, "DIJEDA") || !strings.Contains(body, ">Lanjutkan<") {
		t.Error("jadwal dijeda tidak berlabel DIJEDA/Lanjutkan")
	}
	postLive(t, e, c, fmt.Sprintf("/jadwal/%d/aktif", sch.ID),
		url.Values{"csrf_token": {csrf}, "aktif": {"1"}})
	_, body = do(t, c, "GET", e.srv.URL+"/live?tab=terjadwal", nil)
	if strings.Contains(body, "DIJEDA") || !strings.Contains(body, ">Jeda<") {
		t.Error("jadwal dilanjutkan masih DIJEDA")
	}
}
