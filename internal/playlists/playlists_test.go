package playlists

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/awanservers/GoWanStream/internal/db"
)

type testStore struct {
	store *Store
	db    *sql.DB
}

func newTestStore(t *testing.T) *testStore {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "data", "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	return &testStore{store: NewStore(database), db: database}
}

// insertAsset baris aset langsung (tanpa upload/probe).
func (ts *testStore) insertAsset(t *testing.T, kind, name string, mutate func(*assetFields)) int64 {
	t.Helper()
	f := assetFields{
		duration: 60.0, videoCodec: "h264", audioCodec: "aac",
		width: 1920, height: 1080, fps: 30.0,
		probeStatus: "selesai", readiness: "ready", reason: "",
	}
	if mutate != nil {
		mutate(&f)
	}
	res, err := ts.db.Exec(`INSERT INTO assets
		(kind, name, path, size_bytes, duration_seconds, video_codec,
		 audio_codec, width, height, fps, probe_status, readiness,
		 readiness_reason, thumbnail_path)
		VALUES (?, ?, ?, 1000, ?, ?, ?, ?, ?, ?, ?, ?, ?, '')`,
		kind, name, "assets/"+kind+"/"+name, f.duration, f.videoCodec,
		f.audioCodec, f.width, f.height, f.fps, f.probeStatus,
		f.readiness, f.reason)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

type assetFields struct {
	duration    float64
	videoCodec  string
	audioCodec  string
	width       int64
	height      int64
	fps         float64
	probeStatus string
	readiness   string
	reason      string
}

func TestPlaylistCRUDModeLoopDanUrutan(t *testing.T) {
	ts := newTestStore(t)
	a := ts.insertAsset(t, "video", "a.mp4", nil)
	b := ts.insertAsset(t, "video", "b.mp4", func(f *assetFields) { f.duration = 30 })
	c := ts.insertAsset(t, "video", "c.mp4", func(f *assetFields) { f.duration = 90 })

	pl, err := ts.store.Create("Ambient Malam", "acak", false)
	if err != nil {
		t.Fatal(err)
	}
	if pl.OrderMode != "acak" || pl.Loop {
		t.Errorf("mode/loop tidak tersimpan: %+v", pl)
	}
	// Item dobel BOLEH (keputusan Task 5: berguna untuk loop).
	for _, id := range []int64{a, b, a, c} {
		if _, err := ts.store.AddItem(pl.ID, id); err != nil {
			t.Fatalf("AddItem %d: %v", id, err)
		}
	}
	got, err := ts.store.Get(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 4 {
		t.Fatalf("item = %d, mau 4 (dobel boleh)", len(got.Items))
	}
	for i, it := range got.Items {
		if it.Position != i+1 {
			t.Errorf("item %d posisi %d, mau %d", i, it.Position, i+1)
		}
	}
	if got.TotalDuration != 60+30+60+90 {
		t.Errorf("durasi total = %v, mau 240", got.TotalDuration)
	}

	// Naik/turun tanpa JS.
	itemC := got.Items[3]
	if err := ts.store.MoveItem(pl.ID, itemC.ID, -1); err != nil {
		t.Fatal(err)
	}
	got, _ = ts.store.Get(pl.ID)
	if got.Items[2].AssetID != c || got.Items[3].AssetID != a {
		t.Errorf("sesudah naik urutan salah: %+v", got.Items)
	}
	if err := ts.store.MoveItem(pl.ID, got.Items[0].ID, -1); err == nil {
		t.Error("naik dari posisi pertama harus ditolak sopan")
	}
	if err := ts.store.MoveItem(pl.ID, got.Items[3].ID, 1); err == nil {
		t.Error("turun dari posisi terakhir harus ditolak sopan")
	}

	// Reorder penuh (drag JS).
	ids := []int64{got.Items[3].ID, got.Items[2].ID, got.Items[1].ID, got.Items[0].ID}
	if err := ts.store.Reorder(pl.ID, ids); err != nil {
		t.Fatal(err)
	}
	got, _ = ts.store.Get(pl.ID)
	for i, it := range got.Items {
		if it.ID != ids[i] || it.Position != i+1 {
			t.Errorf("reorder item %d = id %d posisi %d", i, it.ID, it.Position)
		}
	}
	// Reorder tidak lengkap/dobel ditolak, urutan tidak berubah.
	if err := ts.store.Reorder(pl.ID, ids[:3]); err == nil {
		t.Error("reorder kurang item harus ditolak")
	}
	if err := ts.store.Reorder(pl.ID, []int64{ids[0], ids[0], ids[1], ids[2]}); err == nil {
		t.Error("reorder dobel harus ditolak")
	}

	// Hapus item: posisi rapat lagi 1..n.
	if err := ts.store.RemoveItem(pl.ID, got.Items[1].ID); err != nil {
		t.Fatal(err)
	}
	got, _ = ts.store.Get(pl.ID)
	if len(got.Items) != 3 {
		t.Fatalf("item sesudah hapus = %d, mau 3", len(got.Items))
	}
	for i, it := range got.Items {
		if it.Position != i+1 {
			t.Errorf("posisi sesudah hapus tidak rapat: %+v", got.Items)
		}
	}

	// Update nama/mode/loop.
	if err := ts.store.Update(pl.ID, "Ambient Pagi", "urut", true); err != nil {
		t.Fatal(err)
	}
	got, _ = ts.store.Get(pl.ID)
	if got.Name != "Ambient Pagi" || got.OrderMode != "urut" || !got.Loop {
		t.Errorf("update tidak tersimpan: %+v", got)
	}
	if _, err := ts.store.Create("  ", "urut", true); err == nil {
		t.Error("nama kosong harus ditolak")
	}
	if _, err := ts.store.Create("X", "acak-acak", true); err == nil {
		t.Error("mode tidak dikenal harus ditolak")
	}

	// List memuat item + durasi.
	list, err := ts.store.List()
	if err != nil || len(list) != 1 || len(list[0].Items) != 3 {
		t.Errorf("List = %+v err=%v", list, err)
	}
}

func TestPlaylistHanyaVideo(t *testing.T) {
	ts := newTestStore(t)
	pl, _ := ts.store.Create("P", "urut", true)
	audio := ts.insertAsset(t, "audio", "lagu.mp3", nil)
	gambar := ts.insertAsset(t, "gambar", "sampul.jpg", nil)
	for _, id := range []int64{audio, gambar} {
		_, err := ts.store.AddItem(pl.ID, id)
		if err == nil || !strings.Contains(err.Error(), "video") {
			t.Errorf("AddItem non-video %d err = %v, mau penolakan jelas", id, err)
		}
	}
	if _, err := ts.store.AddItem(pl.ID, 9999); err == nil {
		t.Error("aset tidak ada harus ditolak")
	}
	if _, err := ts.store.AddItem(9999, audio); err == nil {
		t.Error("playlist tidak ada harus ditolak")
	}
}

func TestPeringatanKompatibilitas(t *testing.T) {
	ts := newTestStore(t)
	pl, _ := ts.store.Create("P", "urut", true)
	// 29.97 vs 30: TIDAK boleh false alarm (toleransi 1%).
	a := ts.insertAsset(t, "video", "a.mp4", func(f *assetFields) { f.fps = 29.97 })
	b := ts.insertAsset(t, "video", "b.mp4", nil) // 30 fps
	ts.store.AddItem(pl.ID, a)
	ts.store.AddItem(pl.ID, b)
	got, _ := ts.store.Get(pl.ID)
	if len(got.Warnings) != 0 {
		t.Errorf("29.97 vs 30 tidak boleh diperingatkan: %v", got.Warnings)
	}

	// Beda codec + resolusi + fps jauh + BELUM READY: semua tampil.
	c := ts.insertAsset(t, "video", "c.mp4", func(f *assetFields) {
		f.videoCodec = "hevc"
		f.width, f.height = 1280, 720
		f.fps = 25
		f.readiness = "not_ready"
		f.reason = "Codec video hevc, harus h264."
	})
	if _, err := ts.store.AddItem(pl.ID, c); err != nil {
		t.Fatalf("item tidak kompatibel tetap boleh disimpan: %v", err)
	}
	got, _ = ts.store.Get(pl.ID)
	joined := strings.Join(got.Warnings, "\n")
	for _, mau := range []string{"codec", "resolusi", "fps", "BELUM READY", "c.mp4"} {
		if !strings.Contains(strings.ToLower(joined), strings.ToLower(mau)) {
			t.Errorf("peringatan tidak memuat %q:\n%s", mau, joined)
		}
	}
}

func TestGuardHapusPlaylistDipakaiStream(t *testing.T) {
	ts := newTestStore(t)
	pl, _ := ts.store.Create("P", "urut", true)
	vid := ts.insertAsset(t, "video", "a.mp4", nil)
	ts.store.AddItem(pl.ID, vid)

	// Baris stream langsung di DB (fitur stream Task 6-7).
	if _, err := ts.db.Exec(`INSERT INTO destinations (name, rtmp_url)
		VALUES ('YouTube', 'rtmp://a.rtmp.youtube.com/live2')`); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.db.Exec(`INSERT INTO streams
		(name, playlist_id, destination_id) VALUES ('Live Ambient', ?, 1)`, pl.ID); err != nil {
		t.Fatal(err)
	}
	err := ts.store.Delete(pl.ID)
	if err == nil || !strings.Contains(err.Error(), "Live Ambient") {
		t.Fatalf("hapus playlist dipakai stream err = %v, mau menyebut nama stream", err)
	}

	// Stream dilepas: hapus playlist cascade item saja, aset utuh.
	if _, err := ts.db.Exec(`DELETE FROM streams`); err != nil {
		t.Fatal(err)
	}
	if err := ts.store.Delete(pl.ID); err != nil {
		t.Fatal(err)
	}
	var items, assets int
	ts.db.QueryRow(`SELECT COUNT(*) FROM playlist_items`).Scan(&items)
	ts.db.QueryRow(`SELECT COUNT(*) FROM assets WHERE id = ?`, vid).Scan(&assets)
	if items != 0 || assets != 1 {
		t.Errorf("sesudah hapus playlist: item=%d aset=%d, mau 0/1", items, assets)
	}
}
