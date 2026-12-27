package scheduler

import (
	"strings"
	"testing"
)

// M5: pilihan eksplisit tidak pakai grup tersimpan sebagai penanda
// disabled (bukan sekadar grup kosong = ikut sesi), dan bisa
// diganti bolak-balik lewat Update.
func TestJadwalTidakPakaiGrupEksplisit(t *testing.T) {
	e := newTestEnv(t)
	for _, q := range []string{
		`INSERT INTO playlists (id, name, kind) VALUES (10, 'Judul', 'judul')`,
		`INSERT INTO title_items (playlist_id, position, title)
			VALUES (10, 1, 'Judul Satu')`,
	} {
		if _, err := e.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	base := Input{StreamID: 1, Kind: KindHarian, Clock: "19:00",
		DurationMinutes: 60, Days: 127, Enabled: true, FolderID: -1}
	in := base
	in.TitleGroupDisabled = true
	in.ThumbnailGroupDisabled = true
	sch, err := e.svc.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.Get(sch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.TitleGroupDisabled || !got.ThumbnailGroupDisabled ||
		got.TitlePlaylistID != 0 || got.ThumbnailPlaylistID != 0 {
		t.Fatalf("tidak pakai grup = %+v, mau disabled dan id 0", got)
	}
	// Ganti jadi pakai grup: penanda mati.
	in = base
	in.TitlePlaylistID = 10
	if _, err := e.svc.Update(sch.ID, in); err != nil {
		t.Fatal(err)
	}
	got, _ = e.svc.Get(sch.ID)
	if got.TitleGroupDisabled || got.TitlePlaylistID != 10 {
		t.Fatalf("pakai grup = %+v, mau grup 10 tanpa disabled", got)
	}
	// Ganti lagi jadi tidak pakai: penanda hidup, grup lepas.
	in = base
	in.TitleGroupDisabled = true
	if _, err := e.svc.Update(sch.ID, in); err != nil {
		t.Fatal(err)
	}
	got, _ = e.svc.Get(sch.ID)
	if !got.TitleGroupDisabled || got.TitlePlaylistID != 0 {
		t.Fatalf("tidak pakai lagi = %+v, mau disabled id 0", got)
	}
}

// M7: item grup tidak layak batas API ditolak saat simpan jadwal
// menyebut itemnya (judul >100, mengandung <>, thumbnail format
// tidak diterima / terlalu besar).
func TestJadwalGrupItemTidakLayakDitolak(t *testing.T) {
	e := newTestEnv(t)
	long := strings.Repeat("x", 101)
	for _, q := range []string{
		`INSERT INTO playlists (id, name, kind) VALUES (10, 'Judul', 'judul')`,
		`INSERT INTO playlists (id, name, kind) VALUES (11, 'Thumb', 'thumbnail')`,
		`INSERT INTO assets (id, kind, name, path, size_bytes)
			VALUES (9, 'gambar', 't.bmp', 'assets/gambar/t.bmp', 100)`,
		`INSERT INTO assets (id, kind, name, path, size_bytes)
			VALUES (12, 'gambar', 'besar.png', 'assets/gambar/besar.png', 62914560)`,
	} {
		if _, err := e.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.db.Exec(`INSERT INTO title_items
		(playlist_id, position, title) VALUES (10, 1, 'Judul Bagus'),
		(10, 2, ?)`, long); err != nil {
		t.Fatal(err)
	}
	base := Input{StreamID: 1, Kind: KindHarian, Clock: "19:00",
		DurationMinutes: 60, Days: 127, Enabled: true, FolderID: -1}
	in := base
	in.TitlePlaylistID = 10
	if _, err := e.svc.Create(in); err == nil ||
		!strings.Contains(err.Error(), "ke-2") ||
		!strings.Contains(err.Error(), "100 karakter") {
		t.Errorf("judul >100 err = %v, mau ditolak menyebut item ke-2", err)
	}
	if _, err := e.db.Exec(`UPDATE title_items SET title = 'Judul <b>X</b>'
		WHERE playlist_id = 10 AND position = 2`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(in); err == nil ||
		!strings.Contains(err.Error(), "< atau >") {
		t.Errorf("judul <> err = %v, mau ditolak", err)
	}
	if _, err := e.db.Exec(`INSERT INTO playlist_items
		(playlist_id, asset_id, side, position) VALUES (11, 9, 'gambar', 1)`); err != nil {
		t.Fatal(err)
	}
	in = base
	in.ThumbnailPlaylistID = 11
	if _, err := e.svc.Create(in); err == nil ||
		!strings.Contains(err.Error(), "t.bmp") {
		t.Errorf("thumbnail bmp err = %v, mau ditolak menyebut file", err)
	}
	if _, err := e.db.Exec(`UPDATE playlist_items SET asset_id = 12
		WHERE playlist_id = 11`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(in); err == nil ||
		!strings.Contains(err.Error(), "50 MiB") {
		t.Errorf("thumbnail raksasa err = %v, mau ditolak 50 MiB", err)
	}
}
