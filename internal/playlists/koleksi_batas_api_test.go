package playlists

import (
	"strings"
	"testing"
)

// M7: batas API ditegakkan di koleksi — judul >100 / mengandung
// <> ditolak tambah/edit/impor; gambar thumbnail tidak layak
// ditolak masuk grup.
func TestKoleksiBatasAPI(t *testing.T) {
	ts := newTestStore(t)
	grup, err := ts.store.CreateKind("Judul", KindJudul)
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("z", 101)
	if _, err := ts.store.AddTitle(grup.ID, long, "", ""); err == nil ||
		!strings.Contains(err.Error(), "100") {
		t.Errorf("tambah judul >100 err = %v", err)
	}
	if _, err := ts.store.AddTitle(grup.ID, "Judul <X>", "", ""); err == nil ||
		!strings.Contains(err.Error(), "< atau >") {
		t.Errorf("tambah judul <> err = %v", err)
	}
	item, err := ts.store.AddTitle(grup.ID, "Judul Bagus", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := ts.store.UpdateTitle(grup.ID, item.ID, long, "", ""); err == nil {
		t.Error("edit judul >100 harus ditolak")
	}
	if _, err := ts.store.ImportTitles(grup.ID, "judul.txt",
		strings.NewReader(long+"\n")); err == nil {
		t.Error("impor judul >100 harus ditolak")
	}
	if _, err := ts.store.ImportTitles(grup.ID, "judul.txt",
		strings.NewReader("Judul <Y>\n")); err == nil {
		t.Error("impor judul <> harus ditolak")
	}

	thumb, err := ts.store.CreateKind("Thumb", KindThumbnail)
	if err != nil {
		t.Fatal(err)
	}
	bmp := ts.insertAsset(t, "gambar", "t.bmp", nil)
	if _, err := ts.store.AddImages(thumb.ID, []int64{bmp}); err == nil ||
		!strings.Contains(err.Error(), "t.bmp") {
		t.Errorf("thumbnail bmp err = %v, mau ditolak menyebut file", err)
	}
	png := ts.insertAsset(t, "gambar", "t.png", nil)
	if _, err := ts.store.AddImages(thumb.ID, []int64{png}); err != nil {
		t.Errorf("thumbnail png layak ditolak: %v", err)
	}
}

// Minor: AddItem jalur lama ke grup thumbnail wajib validasi yang
// sama seperti AddImages (format + batas 50 MiB), bukan hanya
// jenis aset gambar.
func TestAddItemThumbnailValidasiBatasAPI(t *testing.T) {
	ts := newTestStore(t)
	thumb, err := ts.store.CreateKind("Thumb AddItem", KindThumbnail)
	if err != nil {
		t.Fatal(err)
	}
	bmp := ts.insertAsset(t, "gambar", "add.bmp", nil)
	if _, err := ts.store.AddItem(thumb.ID, bmp); err == nil ||
		!strings.Contains(err.Error(), "add.bmp") {
		t.Errorf("AddItem bmp err = %v, mau ditolak menyebut file", err)
	}
	besar := ts.insertAsset(t, "gambar", "besar.png", nil)
	if _, err := ts.db.Exec(`UPDATE assets SET size_bytes = ? WHERE id = ?`,
		int64(51<<20), besar); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.store.AddItem(thumb.ID, besar); err == nil ||
		!strings.Contains(err.Error(), "50 MiB") {
		t.Errorf("AddItem png >50MiB err = %v, mau ditolak batas API", err)
	}
	png := ts.insertAsset(t, "gambar", "add.png", nil)
	if _, err := ts.store.AddItem(thumb.ID, png); err != nil {
		t.Errorf("AddItem png layak ditolak: %v", err)
	}
}
