package streams_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/awanservers/GoWanStream/internal/db"
	"github.com/awanservers/GoWanStream/internal/playlists"
	"github.com/awanservers/GoWanStream/internal/streams"
)

type harness struct {
	db    *sql.DB
	store *streams.Store
	pl    *playlists.Store
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	pl := playlists.NewStore(database)
	return &harness{db: database, store: streams.NewStore(database, pl), pl: pl}
}

func (h *harness) asset(t *testing.T, kind, name, probe, readiness, reason string, fps float64) int64 {
	t.Helper()
	var fpsVal any = fps
	if fps == 0 {
		fpsVal = nil
	}
	res, err := h.db.Exec(`INSERT INTO assets
		(kind, name, path, duration_seconds, video_codec, audio_codec,
		 width, height, fps, probe_status, readiness, readiness_reason)
		VALUES (?, ?, ?, 60, 'h264', 'aac', 1920, 1080, ?, ?, ?, ?)`,
		kind, name, "assets/"+kind+"/"+name, fpsVal, probe, readiness, reason)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func (h *harness) dest(t *testing.T, name string) int64 {
	t.Helper()
	res, err := h.db.Exec(`INSERT INTO destinations (name, rtmp_url)
		VALUES (?, 'rtmp://127.0.0.1/live')`, name)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestCRUDValidasiStream(t *testing.T) {
	h := newHarness(t)
	vid := h.asset(t, "video", "ambient.mp4", "selesai", "ready", "", 30)
	audio := h.asset(t, "audio", "lagu.mp3", "selesai", "ready", "", 0)
	dest := h.dest(t, "YouTube")
	pl, err := h.pl.Create("Ambient", "urut", true)
	if err != nil {
		t.Fatal(err)
	}

	kasus := []struct {
		nama               string
		asset, playlist, d int64
		mau                string
	}{
		{"", vid, 0, dest, "Nama stream tidak boleh kosong"},
		{"S", vid, pl.ID, dest, "satu sumber saja"},
		{"S", 0, 0, dest, "Pilih sumber dulu"},
		{"S", audio, 0, dest, "bukan video"},
		{"S", 9999, 0, dest, "Video yang dipilih tidak ditemukan"},
		{"S", 0, pl.ID, dest, "masih kosong"},
		{"S", 0, 9999, dest, "Playlist yang dipilih tidak ditemukan"},
		{"S", vid, 0, 0, "Pilih tujuan dulu"},
		{"S", vid, 0, 9999, "Tujuan yang dipilih tidak ditemukan"},
	}
	for _, k := range kasus {
		_, err := h.store.Create(k.nama, k.asset, k.playlist, k.d, true)
		var v *streams.ErrValidation
		if !errors.As(err, &v) || !strings.Contains(err.Error(), k.mau) {
			t.Errorf("Create(%q,%d,%d,%d) err = %v, mau validasi %q",
				k.nama, k.asset, k.playlist, k.d, err, k.mau)
		}
	}
	var n int
	h.db.QueryRow(`SELECT COUNT(*) FROM streams`).Scan(&n)
	if n != 0 {
		t.Fatalf("stream invalid ikut tersimpan: %d baris", n)
	}

	// Valid: aset tunggal + loop, lalu ubah ke playlist berisi.
	st, err := h.store.Create("Live Ambient", vid, 0, dest, true)
	if err != nil {
		t.Fatal(err)
	}
	if st.AssetID == nil || *st.AssetID != vid || !st.Loop ||
		!strings.Contains(st.SourceLabel, "ambient.mp4") ||
		st.DestinationName != "YouTube" {
		t.Errorf("stream dibuat salah: %+v", st)
	}
	if _, err := h.pl.AddItem(pl.ID, vid); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Update(st.ID, "Live Ambient 2", 0, pl.ID, dest, false); err != nil {
		t.Fatal(err)
	}
	got, err := h.store.Get(st.ID)
	if err != nil || got.PlaylistID == nil || got.AssetID != nil ||
		got.Name != "Live Ambient 2" {
		t.Errorf("sesudah ubah: %+v err=%v", got, err)
	}
	// Update invalid tidak mengubah baris.
	if err := h.store.Update(st.ID, "X", vid, pl.ID, dest, false); err == nil {
		t.Error("update sumber dobel harus ditolak")
	}
	got, _ = h.store.Get(st.ID)
	if got.Name != "Live Ambient 2" || got.PlaylistID == nil {
		t.Errorf("update invalid mengubah baris: %+v", got)
	}
	if err := h.store.Update(9999, "X", vid, 0, dest, true); !errors.Is(err, streams.ErrNotFound) {
		t.Errorf("update asing err = %v, mau ErrNotFound", err)
	}
	list, err := h.store.List()
	if err != nil || len(list) != 1 {
		t.Errorf("List = %d, %v", len(list), err)
	}
}

func TestWarningsSumber(t *testing.T) {
	h := newHarness(t)
	dest := h.dest(t, "YT")
	ready := h.asset(t, "video", "siap.mp4", "selesai", "ready", "", 30)
	belum := h.asset(t, "video", "buruk.mp4", "selesai", "not_ready",
		"Keyframe terlalu jarang (GOP 8 detik).", 30)
	proses := h.asset(t, "video", "baru.mp4", "memproses", "not_ready", "", 30)

	mk := func(name string, assetID int64) int64 {
		st, err := h.store.Create(name, assetID, 0, dest, true)
		if err != nil {
			t.Fatal(err)
		}
		return st.ID
	}
	if w, err := h.store.Warnings(mk("Siap", ready)); err != nil || len(w) != 0 {
		t.Errorf("ready warnings = %v, %v; mau kosong", w, err)
	}
	w, _ := h.store.Warnings(mk("Belum", belum))
	if len(w) != 1 || !strings.Contains(w[0], "BELUM READY") ||
		!strings.Contains(w[0], "Keyframe terlalu jarang") {
		t.Errorf("belum ready warnings = %v", w)
	}
	w, _ = h.store.Warnings(mk("Proses", proses))
	if len(w) != 1 || !strings.Contains(w[0], "masih diperiksa") {
		t.Errorf("memproses warnings = %v", w)
	}

	// Playlist tidak kompatibel: fps beda + item BELUM READY.
	pl, _ := h.pl.Create("Campur", "urut", true)
	lain := h.asset(t, "video", "lain.mp4", "selesai", "ready", "", 25)
	h.pl.AddItem(pl.ID, ready)
	h.pl.AddItem(pl.ID, lain)
	h.pl.AddItem(pl.ID, belum)
	st, err := h.store.Create("DariPlaylist", 0, pl.ID, dest, false)
	if err != nil {
		t.Fatal(err)
	}
	w, _ = h.store.Warnings(st.ID)
	joined := strings.Join(w, "\n")
	if !strings.Contains(joined, "FPS antar item beda") ||
		!strings.Contains(joined, "BELUM READY") {
		t.Errorf("playlist warnings = %v", w)
	}
	// Playlist dikosongkan sesudah stream dibuat: peringatan jelas.
	items, _ := h.pl.Get(pl.ID)
	for _, it := range items.Items {
		h.pl.RemoveItem(pl.ID, it.ID)
	}
	w, _ = h.store.Warnings(st.ID)
	if len(w) != 1 || !strings.Contains(w[0], "kosong") {
		t.Errorf("playlist kosong warnings = %v", w)
	}
}

func TestHapusStreamRiwayatTetapTerbaca(t *testing.T) {
	h := newHarness(t)
	vid := h.asset(t, "video", "a.mp4", "selesai", "ready", "", 30)
	dest := h.dest(t, "YT")
	st, err := h.store.Create("Live Sekali", vid, 0, dest, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(`INSERT INTO runs
		(stream_id, stream_name, owner, started_at, finished_at, result, error_message)
		VALUES (?, 'Live Sekali', 'manual', '2026-12-22T10:00:00Z',
		 '2026-12-22T11:00:00Z', 'selesai', '')`, st.ID); err != nil {
		t.Fatal(err)
	}
	// Jadwal menghalangi hapus.
	if _, err := h.db.Exec(`INSERT INTO schedules
		(stream_id, kind, start_time, duration_minutes)
		VALUES (?, 'harian', '20:00', 60)`, st.ID); err != nil {
		t.Fatal(err)
	}
	var inUse *streams.ErrInUse
	if err := h.store.Delete(st.ID); !errors.As(err, &inUse) ||
		!strings.Contains(err.Error(), "jadwal") {
		t.Fatalf("hapus berjadwal err = %v, mau ErrInUse jadwal", err)
	}
	h.db.Exec(`DELETE FROM schedules WHERE stream_id = ?`, st.ID)
	if err := h.store.Delete(st.ID); err != nil {
		t.Fatalf("hapus stream berhenti: %v", err)
	}
	runs, total, err := h.store.Runs(50, 0)
	if err != nil || total != 1 || len(runs) != 1 {
		t.Fatalf("Runs sesudah hapus = %v total %d err %v", runs, total, err)
	}
	if runs[0].StreamID != nil || runs[0].StreamName != "Live Sekali" ||
		runs[0].Result != "selesai" {
		t.Errorf("riwayat sesudah hapus salah: %+v", runs[0])
	}
	if err := h.store.Delete(st.ID); !errors.Is(err, streams.ErrNotFound) {
		t.Errorf("hapus ulang err = %v, mau ErrNotFound", err)
	}
}

func TestRunsUrutanPagination(t *testing.T) {
	h := newHarness(t)
	vid := h.asset(t, "video", "a.mp4", "selesai", "ready", "", 30)
	dest := h.dest(t, "YT")
	st, _ := h.store.Create("S", vid, 0, dest, true)
	for i, r := range []struct{ mulai, selesai, hasil, owner string }{
		{"2026-12-20T10:00:00Z", "2026-12-20T11:00:00Z", "selesai", "manual"},
		{"2026-12-21T10:00:00Z", "2026-12-21T10:30:00Z", "gagal", "jadwal"},
		{"2026-12-22T10:00:00Z", "", "", "manual"}, // berjalan
	} {
		var selesai, hasil any = r.selesai, r.hasil
		if r.selesai == "" {
			selesai, hasil = nil, nil
		}
		if _, err := h.db.Exec(`INSERT INTO runs
			(stream_id, stream_name, owner, started_at, finished_at, result)
			VALUES (?, 'S', ?, ?, ?, ?)`,
			st.ID, r.owner, r.mulai, selesai, hasil); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	runs, total, err := h.store.Runs(2, 0)
	if err != nil || total != 3 || len(runs) != 2 {
		t.Fatalf("Runs(2,0) = %d total %d err %v", len(runs), total, err)
	}
	if runs[0].Result != "" || runs[0].FinishedAt != "" {
		t.Errorf("terbaru harus run berjalan: %+v", runs[0])
	}
	if runs[1].Result != "gagal" || runs[1].Owner != "jadwal" {
		t.Errorf("kedua harus gagal jadwal: %+v", runs[1])
	}
	runs, _, _ = h.store.Runs(2, 2)
	if len(runs) != 1 || runs[0].Result != "selesai" {
		t.Errorf("halaman kedua salah: %+v", runs)
	}
}
