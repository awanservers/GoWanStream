package web

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/awanservers/GoWanStream/internal/scheduler"
	"github.com/awanservers/GoWanStream/internal/streams"
)

// M1+M4: edit jadwal durasi custom non-chip (90 menit) sumber
// Manual Video mode Loop/Acak. Chip Custom ter-centang + nilai
// lama tampil, submit tanpa menyentuh durasi/sumber/mode
// tersimpan apa adanya: stream_videos utuh, tidak dipaksa
// playlist, mode acak dipertahankan.
func TestEditJadwalDurasiCustomSumberManualAcak(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	csrf := liveCSRF(t, e, c)
	v1 := makeWebVideo(t, e, "edit-manual-a.mp4", 2)
	v2 := makeWebVideo(t, e, "edit-manual-b.mp4", 2)
	dest := buatTujuan(t, e, "Edit Tujuan", "rtmp://127.0.0.1:1935/live", "key-edit-1111")
	st, err := e.panel.streams.CreateManual("Manual Terjadwal",
		[]int64{v2, v1}, dest, streams.PlayLoopAcak)
	if err != nil {
		t.Fatal(err)
	}
	sch, err := e.panel.scheduler.Create(scheduler.Input{
		StreamID: st.ID, Kind: scheduler.KindHarian, Clock: "19:00",
		DurationMinutes: 90, Days: 127, Enabled: true,
		PlayMode: streams.PlayLoopAcak, FolderID: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, body := do(t, c, "GET", e.srv.URL+"/live?tab=terjadwal", nil)
	for _, want := range []string{
		`value="custom" checked`,
		`name="durasi_custom" min="1" max="10080" step="1" value="90"`,
		"Manual Video · 2 video",
		`value="loop-acak" checked`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("modal edit tidak memuat %q", want)
		}
	}
	if !strings.Contains(body, "data-durasi-custom>") {
		t.Error("field durasi custom modal edit masih tersembunyi untuk durasi 90")
	}

	edit := url.Values{
		"csrf_token": {csrf}, "nama": {"Manual Terjadwal"},
		"playlist_id": {""}, "mode_putar": {"loop-acak"},
		"platform": {"custom"}, "url": {"rtmp://127.0.0.1:1935/live"},
		"stream_key": {""}, "tipe": {"setiap-hari"}, "jam": {"19:00"},
		"durasi_chip": {"custom"}, "durasi_custom": {"90"},
	}
	loc, _ := postLive(t, e, c, fmt.Sprintf("/live/jadwal/%d/ubah", sch.ID), edit)
	if strings.Contains(loc, "galat=") {
		t.Fatalf("edit tanpa sentuh gagal: %s", loc)
	}
	// Submit dari halaman lama tanpa chip sama sekali: nilai
	// custom yang terkirim tetap dipakai apa adanya.
	edit.Del("durasi_chip")
	loc, _ = postLive(t, e, c, fmt.Sprintf("/live/jadwal/%d/ubah", sch.ID), edit)
	if strings.Contains(loc, "galat=") {
		t.Fatalf("edit tanpa chip gagal: %s", loc)
	}
	gotSch, err := e.panel.scheduler.Get(sch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotSch.DurationMinutes != 90 || gotSch.PlayMode != streams.PlayLoopAcak {
		t.Errorf("jadwal sesudah edit = durasi %d mode %q, mau 90/loop-acak",
			gotSch.DurationMinutes, gotSch.PlayMode)
	}
	got, err := e.panel.streams.Get(st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.PlaylistID != nil || len(got.ManualVideoIDs) != 2 ||
		got.ManualVideoIDs[0] != v2 || got.ManualVideoIDs[1] != v1 ||
		got.PlayMode != streams.PlayLoopAcak {
		t.Errorf("sumber manual berubah: %+v", got)
	}

	// Video tunggal juga tidak dipaksa playlist.
	dest2 := buatTujuan(t, e, "Edit Tujuan 2", "rtmp://127.0.0.1:1936/live", "key-edit-2222")
	single, err := e.panel.streams.CreateMode("Tunggal Terjadwal",
		v1, 0, dest2, streams.PlayLoopAcak)
	if err != nil {
		t.Fatal(err)
	}
	sch2, err := e.panel.scheduler.Create(scheduler.Input{
		StreamID: single.ID, Kind: scheduler.KindHarian, Clock: "19:00",
		DurationMinutes: 45, Days: 127, Enabled: true,
		PlayMode: streams.PlayLoopAcak, FolderID: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, body = do(t, c, "GET", e.srv.URL+"/live?tab=terjadwal", nil)
	if !strings.Contains(body, "edit-manual-a.mp4") {
		t.Error("modal edit video tunggal tidak menampilkan sumber sekarang")
	}
	edit2 := url.Values{
		"csrf_token": {csrf}, "nama": {"Tunggal Terjadwal"},
		"playlist_id": {""}, "mode_putar": {"loop-acak"},
		"platform": {"custom"}, "url": {"rtmp://127.0.0.1:1936/live"},
		"stream_key": {""}, "tipe": {"setiap-hari"}, "jam": {"19:00"},
		"durasi_chip": {"custom"}, "durasi_custom": {"45"},
	}
	loc, _ = postLive(t, e, c, fmt.Sprintf("/live/jadwal/%d/ubah", sch2.ID), edit2)
	if strings.Contains(loc, "galat=") {
		t.Fatalf("edit video tunggal gagal: %s", loc)
	}
	got2, err := e.panel.streams.Get(single.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got2.PlaylistID != nil || got2.AssetID == nil || *got2.AssetID != v1 ||
		len(got2.ManualVideoIDs) != 0 || got2.PlayMode != streams.PlayLoopAcak {
		t.Errorf("sumber tunggal berubah: %+v", got2)
	}
}

// M2: anti-overlap satu tujuan ditegakkan di Edit jadwal,
// Lanjutkan hasil Duplikat jam sama, dan Jadwal Ulang; pesan
// menyebut jadwal lawan dan tidak ada perubahan sebagian.
func TestOverlapSatuTujuanEditLanjutkanJadwalUlang(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	csrf := liveCSRF(t, e, c)
	vid := makeWebVideo(t, e, "overlap-a.mp4", 2)
	pl, err := e.panel.playlists.CreateWithItems("Overlap Playlist", "video",
		[]int64{vid}, nil)
	if err != nil {
		t.Fatal(err)
	}
	dest := buatTujuan(t, e, "Overlap Tujuan", "rtmp://127.0.0.1:1935/live", "key-over-1111")
	buat := func(nama, jam string) (streams.Stream, scheduler.Schedule) {
		st, err := e.panel.streams.CreateMode(nama, 0, pl.ID, dest, streams.PlayLoopUrut)
		if err != nil {
			t.Fatal(err)
		}
		sch, err := e.panel.scheduler.Create(scheduler.Input{
			StreamID: st.ID, Kind: scheduler.KindHarian, Clock: jam,
			DurationMinutes: 60, Days: 127, Enabled: true, FolderID: -1,
		})
		if err != nil {
			t.Fatal(err)
		}
		return st, sch
	}
	_, schA := buat("Sesi Lawan", "19:00")
	stB, schB := buat("Sesi Kedua", "21:00")

	// Edit B menabrak A: ditolak menyebut A, nama/jam B utuh.
	loc, body := postLive(t, e, c, fmt.Sprintf("/live/jadwal/%d/ubah", schB.ID),
		url.Values{
			"csrf_token": {csrf}, "nama": {"Nama Baru B"},
			"playlist_id": {fmt.Sprint(pl.ID)}, "mode_putar": {"loop"},
			"platform": {"custom"}, "url": {"rtmp://127.0.0.1:1935/live"},
			"tipe": {"setiap-hari"}, "jam": {"19:30"},
			"durasi_chip": {"60"},
		})
	if !strings.Contains(loc, "galat=") || !strings.Contains(body, "Sesi Lawan") {
		t.Fatalf("edit menabrak harus ditolak menyebut lawan: %s", loc)
	}
	if got, _ := e.panel.scheduler.Get(schB.ID); got.StartTime != "21:00" {
		t.Errorf("jadwal B berubah padahal ditolak: %q", got.StartTime)
	}
	if got, _ := e.panel.streams.Get(stB.ID); got.Name != "Sesi Kedua" {
		t.Errorf("nama B berubah padahal edit ditolak: %q", got.Name)
	}

	// Duplikat A (DIJEDA jam sama) lalu Lanjutkan: ditolak
	// menyebut A dan tetap DIJEDA.
	loc, _ = postLive(t, e, c, fmt.Sprintf("/live/jadwal/%d/duplikat", schA.ID),
		url.Values{"csrf_token": {csrf}})
	if strings.Contains(loc, "galat=") {
		t.Fatalf("duplikat gagal: %s", loc)
	}
	var cloneID int64
	if err := e.db.QueryRow(`SELECT s.id FROM schedules s
		JOIN streams st ON st.id = s.stream_id
		WHERE st.name LIKE '%salinan%'`).Scan(&cloneID); err != nil {
		t.Fatal(err)
	}
	loc, body = postLive(t, e, c, fmt.Sprintf("/jadwal/%d/aktif", cloneID),
		url.Values{"csrf_token": {csrf}, "aktif": {"1"}})
	if !strings.Contains(loc, "galat=") || !strings.Contains(body, "Sesi Lawan") {
		t.Fatalf("lanjutkan duplikat jam sama harus ditolak menyebut lawan: %s", loc)
	}
	if got, _ := e.panel.scheduler.Get(cloneID); got.Enabled {
		t.Error("duplikat jadi aktif padahal ditolak")
	}

	// Jadwal Ulang B ke jam A: ditolak menyebut A, tanpa jadwal baru.
	res, err := e.db.Exec(`INSERT INTO runs
		(stream_id, stream_name, owner, started_at, finished_at, result)
		VALUES (?, 'Sesi Kedua', 'manual', '2026-12-26T12:00:00Z',
		 '2026-12-26T13:00:00Z', 'selesai')`, stB.ID)
	if err != nil {
		t.Fatal(err)
	}
	runID, _ := res.LastInsertId()
	var before int
	e.db.QueryRow(`SELECT COUNT(*) FROM schedules`).Scan(&before)
	loc, body = postLive(t, e, c, fmt.Sprintf("/live/riwayat/%d/jadwal-ulang", runID),
		url.Values{
			"csrf_token": {csrf}, "mode_putar": {"loop"},
			"tipe": {"setiap-hari"}, "jam": {"19:30"},
			"durasi_chip": {"60"},
		})
	if !strings.Contains(loc, "galat=") || !strings.Contains(body, "Sesi Lawan") {
		t.Fatalf("jadwal ulang menabrak harus ditolak menyebut lawan: %s", loc)
	}
	var after int
	e.db.QueryRow(`SELECT COUNT(*) FROM schedules`).Scan(&after)
	if after != before {
		t.Errorf("jadwal ulang ditolak tapi jumlah jadwal %d -> %d", before, after)
	}
}

// Minor: filter tidak hilang saat ganti tab/view/folder dan
// hitungan folder menjelaskan jumlah campurannya.
func TestFilterLiveTidakHilangDanLabelFolder(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	liveCSRF(t, e, c)
	folder, err := e.panel.streams.CreateLiveFolder("Utama")
	if err != nil {
		t.Fatal(err)
	}
	q := fmt.Sprintf("/live?tab=terjadwal&cari=abc&mode=loop-acak&urut=nama-az&tampilan=list&folder=%d", folder.ID)
	_, body := do(t, c, "GET", e.srv.URL+q, nil)
	for _, want := range []string{
		// Tab lain membawa filter + view + folder yang sama.
		fmt.Sprintf(`href="/live?cari=abc&amp;folder=%d&amp;mode=loop-acak&amp;tab=aktif&amp;tampilan=list&amp;urut=nama-az"`, folder.ID),
		// Ganti view membawa filter.
		fmt.Sprintf(`href="/live?cari=abc&amp;folder=%d&amp;mode=loop-acak&amp;tab=terjadwal&amp;tampilan=grid&amp;urut=nama-az"`, folder.ID),
		// Folder jadi dropdown toolbar: Semua Sesi + folder
		// terpilih, hitungan campuran dijelaskan label opsinya.
		`<select name="folder" aria-label="Filter folder live" data-auto-submit>`,
		`<option value="0">Semua Sesi (0 entri)</option>`,
		fmt.Sprintf(`<option value="%d" selected>Utama (0 entri (0 sesi, 0 jadwal, 0 riwayat))</option>`, folder.ID),
		// Fungsi folder tetap: rename/hapus folder terpilih,
		// hapus berpenanda bahaya btn-danger.
		fmt.Sprintf(`data-open="modal-folder-rename-%d">Rename Folder</button>`, folder.ID),
		fmt.Sprintf(`action="/live/folder/%d/hapus"`, folder.ID),
		`<button class="btn btn-danger" type="submit">Hapus Folder</button>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("halaman live tidak memuat %q", want)
		}
	}
}

// Regresi fixer wizard/Live: ?folder=999 (folder tak dikenal,
// mis. bookmark lama sesudah folder dihapus) tidak boleh
// menampilkan dropdown Semua Sesi sambil memfilter folder
// hantu (daftar kosong + terjebak karena memilih Semua Sesi
// lagi tidak memicu change). FolderID direset ke 0: opsi
// Semua Sesi terpilih, sesi tampil, dan tidak ada href yang
// membawa folder=999 (termasuk pager tab Tujuan).
func TestFolderTakDikenalResetSemuaSesi(t *testing.T) {
	e := newTestEnv(t)
	c := newClient(t)
	e.setupAdmin(t, c)
	liveCSRF(t, e, c)
	if _, err := e.panel.streams.CreateLiveFolder("Utama"); err != nil {
		t.Fatal(err)
	}
	v := makeWebVideo(t, e, "folder-hantu.mp4", 2)
	dest := buatTujuan(t, e, "Tujuan Hantu", "rtmp://127.0.0.1:1935/live", "key-hantu-1111")
	if _, err := e.panel.streams.CreateManual("Sesi Tetap Tampil",
		[]int64{v}, dest, streams.PlayLoopUrut); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"/live?tab=aktif&folder=999",
		"/live?tab=tujuan&folder=999",
	} {
		_, body := do(t, c, "GET", e.srv.URL+path, nil)
		if strings.Contains(body, "folder=999") {
			t.Errorf("%s masih membawa folder=999 di href", path)
		}
		if strings.Contains(body, ">Rename Folder</button>") ||
			strings.Contains(body, ">Hapus Folder</button>") {
			t.Errorf("%s menampilkan aksi folder untuk folder tak dikenal", path)
		}
		if path == "/live?tab=aktif&folder=999" {
			for _, want := range []string{
				`<option value="0" selected>Semua Sesi (1 entri)</option>`,
				"Sesi Tetap Tampil",
			} {
				if !strings.Contains(body, want) {
					t.Errorf("%s tidak memuat %q", path, want)
				}
			}
		}
	}
}
