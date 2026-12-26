package playlists

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestKoleksiVideoMuxingCRUDValidasiSisi(t *testing.T) {
	ts := newTestStore(t)
	v1 := ts.insertAsset(t, "video", "v1.mp4", nil)
	v2 := ts.insertAsset(t, "video", "v2.mp4", nil)
	a1 := ts.insertAsset(t, "audio", "a1.mp3", nil)
	a2 := ts.insertAsset(t, "audio", "a2.mp3", nil)
	g1 := ts.insertAsset(t, "gambar", "g1.jpg", nil)

	// Video: urutan mengikuti pilihan, audio/gambar ditolak.
	vid, err := ts.store.CreateWithItems("Video Saja", KindVideo,
		[]int64{v2, v1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(vid.Items) != 2 || vid.Items[0].AssetID != v2 || vid.Items[1].AssetID != v1 {
		t.Errorf("urutan video salah: %+v", vid.Items)
	}
	if _, err := ts.store.CreateWithItems("Salah", KindVideo, []int64{a1}, nil); err == nil {
		t.Error("audio di sisi video harus ditolak")
	}
	if _, err := ts.store.CreateWithItems("Salah", KindVideo, []int64{g1}, nil); err == nil {
		t.Error("gambar di sisi video harus ditolak")
	}
	if _, err := ts.store.CreateWithItems("Kosong", KindVideo, nil, nil); err == nil {
		t.Error("video playlist kosong harus ditolak di modal")
	}
	// Dobel boleh dan dipertahankan (sama seperti jalur lama):
	// edit modal playlist lama berdobel tidak menyusut diam-diam.
	dobel, err := ts.store.CreateWithItems("Dobel", KindVideo, []int64{v1, v1}, nil)
	if err != nil {
		t.Fatalf("pilihan dobel harus boleh: %v", err)
	}
	if len(dobel.Items) != 2 {
		t.Errorf("dobel tidak dipertahankan: %+v", dobel.Items)
	}

	// Muxing: dua sisi, masing-masing minimal satu, tipe per sisi.
	mux, err := ts.store.CreateWithItems("Muxing", KindMuxing,
		[]int64{v1}, []int64{a2, a1})
	if err != nil {
		t.Fatal(err)
	}
	if len(mux.Items) != 1 || len(mux.AudioItems) != 2 ||
		mux.AudioItems[0].AssetID != a2 {
		t.Errorf("isi muxing salah: video=%+v audio=%+v", mux.Items, mux.AudioItems)
	}
	if _, err := ts.store.CreateWithItems("MuxSalah", KindMuxing,
		[]int64{a1}, []int64{a1}); err == nil {
		t.Error("audio di sisi video muxing harus ditolak")
	}
	if _, err := ts.store.CreateWithItems("MuxSalah", KindMuxing,
		[]int64{v1}, []int64{v1}); err == nil {
		t.Error("video di sisi audio muxing harus ditolak")
	}
	if _, err := ts.store.CreateWithItems("MuxKosong", KindMuxing,
		[]int64{v1}, nil); err == nil {
		t.Error("muxing tanpa audio harus ditolak")
	}

	// Edit mengganti isi atomik.
	if err := ts.store.UpdateWithItems(mux.ID, "Muxing Baru",
		[]int64{v2, v1}, []int64{a1}); err != nil {
		t.Fatal(err)
	}
	got, err := ts.store.Get(mux.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Muxing Baru" || len(got.Items) != 2 || len(got.AudioItems) != 1 {
		t.Errorf("hasil edit muxing salah: %+v", got)
	}
	// Edit gagal tidak mengubah isi lama.
	if err := ts.store.UpdateWithItems(mux.ID, "Muxing Baru",
		[]int64{g1}, []int64{a1}); err == nil {
		t.Fatal("edit dengan gambar di sisi video harus ditolak")
	}
	got, _ = ts.store.Get(mux.ID)
	if len(got.Items) != 2 {
		t.Errorf("isi berubah padahal edit gagal: %+v", got.Items)
	}

	counts, err := ts.store.Counts()
	if err != nil {
		t.Fatal(err)
	}
	if counts[KindVideo] != 2 || counts[KindMuxing] != 1 {
		t.Errorf("counts salah: %v", counts)
	}
	used, err := ts.store.UsedAssetIDs()
	if err != nil {
		t.Fatal(err)
	}
	if !used[v1] || !used[a1] || used[g1] {
		t.Errorf("UsedAssetIDs salah: %v", used)
	}
}

func TestKoleksiGuardHapusDanEditLive(t *testing.T) {
	ts := newTestStore(t)
	v1 := ts.insertAsset(t, "video", "v1.mp4", nil)
	a1 := ts.insertAsset(t, "audio", "a1.mp3", nil)
	mux, err := ts.store.CreateWithItems("Muxing", KindMuxing, []int64{v1}, []int64{a1})
	if err != nil {
		t.Fatal(err)
	}
	judul, err := ts.store.CreateKind("Grup Judul", KindJudul)
	if err != nil {
		t.Fatal(err)
	}
	thumb, err := ts.store.CreateKind("Grup Thumb", KindThumbnail)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.db.Exec(`INSERT INTO destinations (id, name, rtmp_url)
		VALUES (1, 'YT', 'rtmp://127.0.0.1/live')`); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.db.Exec(`INSERT INTO streams
		(id, name, playlist_id, destination_id, status)
		VALUES (1, 'Live Muxing', ?, 1, 'stopped')`, mux.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.db.Exec(`INSERT INTO schedules
		(id, stream_id, kind, start_time, duration_minutes, days, enabled,
		 title_playlist_id, thumbnail_playlist_id)
		VALUES (1, 1, 'harian', '19:00', 60, 127, 1, ?, ?)`,
		judul.ID, thumb.ID); err != nil {
		t.Fatal(err)
	}
	// Hapus terkunci server untuk ketiganya.
	for _, id := range []int64{mux.ID, judul.ID, thumb.ID} {
		err := ts.store.Delete(id)
		var inUse *ErrInUse
		if !errors.As(err, &inUse) {
			t.Errorf("hapus koleksi %d dipakai: err=%v, mau ErrInUse", id, err)
		}
	}
	got, _ := ts.store.Get(judul.ID)
	if !got.Used {
		t.Error("grup judul harus Used (DIGUNAKAN jadwal)")
	}
	// Edit saat stream berhenti boleh (berlaku run berikutnya),
	// saat live terkunci.
	if err := ts.store.UpdateWithItems(mux.ID, "Muxing Edit",
		[]int64{v1}, []int64{a1}); err != nil {
		t.Errorf("edit saat berhenti harus boleh: %v", err)
	}
	if _, err := ts.db.Exec(`UPDATE streams SET status = 'live' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	err = ts.store.UpdateWithItems(mux.ID, "Muxing Edit 2", []int64{v1}, []int64{a1})
	var inUse *ErrInUse
	if !errors.As(err, &inUse) {
		t.Errorf("edit saat live: err=%v, mau ErrInUse terkunci", err)
	}
	got, _ = ts.store.Get(mux.ID)
	if !got.ActiveUsed {
		t.Error("muxing harus ActiveUsed saat stream live")
	}
}

func TestJudulCRUDCSVRoundtripFormula(t *testing.T) {
	ts := newTestStore(t)
	grup, err := ts.store.CreateKind("Judul Ambient", KindJudul)
	if err != nil {
		t.Fatal(err)
	}
	t1, err := ts.store.AddTitle(grup.ID, "=SUM(A1:A9)", "Deskripsi, berkoma", "ambient, hujan")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.store.AddTitle(grup.ID, "Judul Biasa", "", "tidur"); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.store.AddTitle(grup.ID, "   ", "", ""); err == nil {
		t.Error("judul kosong harus ditolak")
	}
	if err := ts.store.UpdateTitle(grup.ID, t1.ID, "@formula", "baru", "x"); err != nil {
		t.Fatal(err)
	}
	// Ekspor: formula dinetralkan apostrof, koma ter-quote CSV.
	var buf bytes.Buffer
	if err := ts.store.ExportTitlesCSV(grup.ID, &buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "'@formula") {
		t.Errorf("ekspor tidak menetralkan formula:\n%s", out)
	}
	if !strings.HasPrefix(out, "judul,deskripsi,tag") {
		t.Errorf("ekspor tanpa header:\n%s", out)
	}
	// Roundtrip ke grup lain.
	grup2, _ := ts.store.CreateKind("Hasil Impor", KindJudul)
	n, err := ts.store.ImportTitles(grup2.ID, "ekspor.csv", strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("impor roundtrip n=%d mau 2", n)
	}
	got, _ := ts.store.Get(grup2.ID)
	if len(got.Titles) != 2 || got.Titles[1].Title != "Judul Biasa" ||
		got.Titles[0].Tags != "x" {
		t.Errorf("hasil roundtrip salah: %+v", got.Titles)
	}
	// Impor TXT satu judul per baris.
	n, err = ts.store.ImportTitles(grup2.ID, "judul.txt",
		strings.NewReader("Satu\n\nDua\n"))
	if err != nil || n != 2 {
		t.Errorf("impor TXT n=%d err=%v", n, err)
	}
	// Impor CSV tag berkoma ter-quote.
	n, err = ts.store.ImportTitles(grup2.ID, "judul.csv", strings.NewReader(
		"judul,deskripsi,tag\n\"Judul, Koma\",\"Desc\",\"a, b\"\n"))
	if err != nil || n != 1 {
		t.Errorf("impor CSV quote n=%d err=%v", n, err)
	}
	// Batas baris + ukuran.
	banyak := strings.Repeat("Judul X\n", MaxImportRows+1)
	if _, err := ts.store.ImportTitles(grup2.ID, "banyak.txt", strings.NewReader(banyak)); err == nil {
		t.Error("impor melebihi batas baris harus ditolak")
	}
	besar := strings.NewReader(strings.Repeat("x", MaxImportBytes+1))
	if _, err := ts.store.ImportTitles(grup2.ID, "besar.txt", besar); err == nil {
		t.Error("impor melebihi batas ukuran harus ditolak")
	}
	// Hapus merapatkan posisi.
	got, _ = ts.store.Get(grup.ID)
	if err := ts.store.DeleteTitle(grup.ID, got.Titles[0].ID); err != nil {
		t.Fatal(err)
	}
	got, _ = ts.store.Get(grup.ID)
	if len(got.Titles) != 1 || got.Titles[0].Position != 1 {
		t.Errorf("posisi sesudah hapus salah: %+v", got.Titles)
	}
}

func TestThumbnailGrupFolderFileBulk(t *testing.T) {
	ts := newTestStore(t)
	g1 := ts.insertAsset(t, "gambar", "g1.jpg", nil)
	g2 := ts.insertAsset(t, "gambar", "g2.png", nil)
	v1 := ts.insertAsset(t, "video", "v1.mp4", nil)
	// Folder gambar berisi g2.
	res, err := ts.db.Exec(`INSERT INTO folders (kind, name) VALUES ('gambar', 'Thumb')`)
	if err != nil {
		t.Fatal(err)
	}
	folderID, _ := res.LastInsertId()
	if _, err := ts.db.Exec(`UPDATE assets SET folder_id = ? WHERE id = ?`,
		folderID, g2); err != nil {
		t.Fatal(err)
	}
	grup, err := ts.store.CreateKind("Thumb Ambient", KindThumbnail)
	if err != nil {
		t.Fatal(err)
	}
	// Video ditolak masuk grup thumbnail.
	if _, err := ts.store.AddImages(grup.ID, []int64{v1}); err == nil {
		t.Error("video masuk grup thumbnail harus ditolak")
	}
	n, err := ts.store.AddImagesFromFolder(grup.ID, folderID)
	if err != nil || n != 1 {
		t.Fatalf("tarik folder n=%d err=%v", n, err)
	}
	n, err = ts.store.AddImages(grup.ID, []int64{g1, g2})
	if err != nil || n != 1 {
		t.Fatalf("tambah file n=%d err=%v (g2 dobel dilewati)", n, err)
	}
	got, _ := ts.store.Get(grup.ID)
	if len(got.ImageItems) != 2 || got.ImageItems[0].Position != 1 ||
		got.ImageItems[1].Position != 2 {
		t.Fatalf("isi grup salah: %+v", got.ImageItems)
	}
	// Bulk hapus satu, posisi rapat lagi, aset tetap ada.
	n, err = ts.store.RemoveImages(grup.ID, []int64{got.ImageItems[0].ID})
	if err != nil || n != 1 {
		t.Fatalf("bulk hapus n=%d err=%v", n, err)
	}
	got, _ = ts.store.Get(grup.ID)
	if len(got.ImageItems) != 1 || got.ImageItems[0].Position != 1 ||
		got.ImageItems[0].AssetID != g1 {
		t.Errorf("sesudah bulk hapus salah: %+v", got.ImageItems)
	}
	var cnt int
	if err := ts.db.QueryRow(`SELECT COUNT(*) FROM assets WHERE kind='gambar'`).Scan(&cnt); err != nil || cnt != 2 {
		t.Errorf("aset gambar ikut terhapus: cnt=%d err=%v", cnt, err)
	}
	// Rename grup.
	if err := ts.store.Rename(grup.ID, "Thumb Baru"); err != nil {
		t.Fatal(err)
	}
}
