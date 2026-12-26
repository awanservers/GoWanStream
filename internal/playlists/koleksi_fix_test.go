package playlists

import (
	"errors"
	"strings"
	"testing"
)

// Impor TXT: ekstensi menentukan format; judul berkoma utuh satu
// baris. CSV berkoma tanpa quote dipecah kolom. Ekstensi lain
// ditolak jelas.
func TestImporJudulEkstensiTxtCsv(t *testing.T) {
	ts := newTestStore(t)
	grup, err := ts.store.CreateKind("Judul Impor", KindJudul)
	if err != nil {
		t.Fatal(err)
	}
	n, err := ts.store.ImportTitles(grup.ID, "daftar.txt", strings.NewReader(
		"Hujan, Petir, dan Angin Malam\nJudul Kedua, Tetap Utuh\n"))
	if err != nil || n != 2 {
		t.Fatalf("impor TXT berkoma n=%d err=%v", n, err)
	}
	got, _ := ts.store.Get(grup.ID)
	if len(got.Titles) != 2 ||
		got.Titles[0].Title != "Hujan, Petir, dan Angin Malam" ||
		got.Titles[1].Title != "Judul Kedua, Tetap Utuh" {
		t.Fatalf("judul TXT terpecah koma: %+v", got.Titles)
	}
	// CSV: koma memisah kolom judul/deskripsi/tag.
	n, err = ts.store.ImportTitles(grup.ID, "daftar.csv", strings.NewReader(
		"Judul CSV,Deskripsi CSV,tag1\n"))
	if err != nil || n != 1 {
		t.Fatalf("impor CSV n=%d err=%v", n, err)
	}
	got, _ = ts.store.Get(grup.ID)
	last := got.Titles[len(got.Titles)-1]
	if last.Title != "Judul CSV" || last.Description != "Deskripsi CSV" ||
		last.Tags != "tag1" {
		t.Fatalf("kolom CSV salah: %+v", last)
	}
	// Ekstensi lain / tanpa ekstensi ditolak, tidak ditebak.
	for _, name := range []string{"daftar.docx", "daftar", "daftar.csv.txt.exe"} {
		if _, err := ts.store.ImportTitles(grup.ID, name,
			strings.NewReader("Judul\n")); err == nil {
			t.Errorf("impor %q harus ditolak", name)
		}
	}
	// Huruf besar ekstensi tetap diterima.
	if n, err := ts.store.ImportTitles(grup.ID, "DAFTAR.TXT",
		strings.NewReader("Judul Kapital\n")); err != nil || n != 1 {
		t.Errorf("impor .TXT kapital n=%d err=%v", n, err)
	}
}

// Ganti nama grup DIGUNAKAN jadwal terkunci server; legacy item
// endpoint terkunci saat stream live sama seperti modal.
func TestRenameGrupDipakaiJadwalDanLegacyGuardLive(t *testing.T) {
	ts := newTestStore(t)
	v1 := ts.insertAsset(t, "video", "v1.mp4", nil)
	v2 := ts.insertAsset(t, "video", "v2.mp4", nil)
	pl, err := ts.store.CreateWithItems("Video Live", KindVideo, []int64{v1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	judul, _ := ts.store.CreateKind("Grup Judul", KindJudul)
	if _, err := ts.db.Exec(`INSERT INTO destinations (id, name, rtmp_url)
		VALUES (1, 'YT', 'rtmp://127.0.0.1/live')`); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.db.Exec(`INSERT INTO streams
		(id, name, playlist_id, destination_id, status)
		VALUES (1, 'Stream', ?, 1, 'live')`, pl.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.db.Exec(`INSERT INTO schedules
		(id, stream_id, kind, start_time, duration_minutes, days, enabled,
		 title_playlist_id)
		VALUES (1, 1, 'harian', '19:00', 60, 127, 1, ?)`, judul.ID); err != nil {
		t.Fatal(err)
	}
	// Rename grup dipakai jadwal: ErrInUse, nama tidak berubah.
	err = ts.store.Rename(judul.ID, "Nama Baru")
	var inUse *ErrInUse
	if !errors.As(err, &inUse) {
		t.Fatalf("rename grup DIGUNAKAN err=%v, mau ErrInUse", err)
	}
	if got, _ := ts.store.Get(judul.ID); got.Name != "Grup Judul" {
		t.Errorf("nama grup berubah padahal terkunci: %q", got.Name)
	}
	// Legacy item endpoint saat live: semua terkunci.
	itemID := pl.Items[0].ID
	for name, fn := range map[string]func() error{
		"AddItem":    func() error { _, err := ts.store.AddItem(pl.ID, v2); return err },
		"RemoveItem": func() error { return ts.store.RemoveItem(pl.ID, itemID) },
		"MoveItem":   func() error { return ts.store.MoveItem(pl.ID, itemID, 1) },
		"Reorder":    func() error { return ts.store.Reorder(pl.ID, []int64{itemID}) },
		"Update":     func() error { return ts.store.Update(pl.ID, "Baru", "urut", true) },
	} {
		err := fn()
		var inUse *ErrInUse
		if !errors.As(err, &inUse) {
			t.Errorf("%s saat live err=%v, mau ErrInUse terkunci", name, err)
		}
	}
	if got, _ := ts.store.Get(pl.ID); len(got.Items) != 1 || got.Name != "Video Live" {
		t.Errorf("isi/nama berubah padahal live terkunci: %+v", got)
	}
	// Sesudah stop + jadwal dilepas, semua boleh lagi.
	if _, err := ts.db.Exec(`UPDATE streams SET status = 'stopped' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.db.Exec(`UPDATE schedules SET title_playlist_id = NULL WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := ts.store.Rename(judul.ID, "Nama Baru"); err != nil {
		t.Errorf("rename sesudah lepas jadwal harus boleh: %v", err)
	}
	if _, err := ts.store.AddItem(pl.ID, v2); err != nil {
		t.Errorf("AddItem sesudah stop harus boleh: %v", err)
	}
}

// Peringatan muxing: audio video yang dibuang tidak diperingatkan
// (video bisu, codec audio video beda, codec audio sisi audio
// beda), tapi masalah video sungguhan tetap diperingatkan.
func TestPeringatanMuxingAbaikanAudioVideo(t *testing.T) {
	ts := newTestStore(t)
	bisu := ts.insertAsset(t, "video", "bisu.mp4", func(f *assetFields) {
		f.audioCodec = ""
		f.readiness = "not_ready"
		f.reason = "Tidak ada trek audio; live butuh suara."
	})
	mp3Video := ts.insertAsset(t, "video", "mp3video.mp4", func(f *assetFields) {
		f.audioCodec = "mp3"
		f.readiness = "not_ready"
		f.reason = "Codec audio mp3, harus AAC supaya bisa live tanpa encode ulang."
	})
	a1 := ts.insertAsset(t, "audio", "a1.mp3", func(f *assetFields) { f.audioCodec = "mp3" })
	a2 := ts.insertAsset(t, "audio", "a2.flac", func(f *assetFields) { f.audioCodec = "flac" })
	mux, err := ts.store.CreateWithItems("Muxing Bisu", KindMuxing,
		[]int64{bisu, mp3Video}, []int64{a1, a2})
	if err != nil {
		t.Fatal(err)
	}
	if len(mux.Warnings) != 0 {
		t.Errorf("muxing video bisu/audio beda tidak boleh diperingatkan: %v", mux.Warnings)
	}
	// Alasan campuran: bagian audio dibuang, bagian GOP tetap.
	gop := ts.insertAsset(t, "video", "gop.mp4", func(f *assetFields) {
		f.audioCodec = ""
		f.readiness = "not_ready"
		f.reason = "Tidak ada trek audio; live butuh suara. Keyframe tiap 4.0 detik, harus maksimal 2 detik."
	})
	mux2, err := ts.store.CreateWithItems("Muxing GOP", KindMuxing,
		[]int64{gop}, []int64{a1})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(mux2.Warnings, "\n")
	if !strings.Contains(joined, "Keyframe") || strings.Contains(joined, "trek audio") {
		t.Errorf("peringatan muxing GOP salah: %v", mux2.Warnings)
	}
	// Video Playlist biasa tetap memperingatkan audio.
	vid, err := ts.store.CreateWithItems("Video Bisu", KindVideo, []int64{bisu}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(vid.Warnings, "\n"), "trek audio") {
		t.Errorf("video playlist bisu harus tetap diperingatkan: %v", vid.Warnings)
	}
}

// folder_id negatif ditolak jelas di store.
func TestAddImagesFromFolderNegatifDitolak(t *testing.T) {
	ts := newTestStore(t)
	grup, _ := ts.store.CreateKind("Thumb", KindThumbnail)
	if _, err := ts.store.AddImagesFromFolder(grup.ID, -5); err == nil {
		t.Error("folder_id negatif harus ditolak")
	}
}
