package scheduler

import (
	"strings"
	"testing"
)

// Grup judul/thumbnail kosong ditolak saat jadwal dibuat/diubah;
// sesudah diisi boleh dipilih.
func TestJadwalGrupKosongDitolak(t *testing.T) {
	e := newTestEnv(t)
	for _, q := range []string{
		`INSERT INTO playlists (id, name, kind) VALUES (10, 'Judul Kosong', 'judul')`,
		`INSERT INTO playlists (id, name, kind) VALUES (11, 'Thumb Kosong', 'thumbnail')`,
		`INSERT INTO assets (id, kind, name, path) VALUES (9, 'gambar', 't.jpg', 'assets/gambar/t.jpg')`,
	} {
		if _, err := e.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	base := Input{StreamID: 1, Kind: KindHarian, Clock: "19:00",
		DurationMinutes: 60, Days: 127, Enabled: true}
	in := base
	in.TitlePlaylistID = 10
	if _, err := e.svc.Create(in); err == nil ||
		!strings.Contains(err.Error(), "masih kosong") {
		t.Errorf("jadwal grup judul kosong err=%v, mau ditolak kosong", err)
	}
	in = base
	in.ThumbnailPlaylistID = 11
	if _, err := e.svc.Create(in); err == nil ||
		!strings.Contains(err.Error(), "masih kosong") {
		t.Errorf("jadwal grup thumbnail kosong err=%v, mau ditolak kosong", err)
	}
	// Isi keduanya: boleh.
	if _, err := e.db.Exec(`INSERT INTO title_items
		(playlist_id, position, title) VALUES (10, 1, 'Judul Satu')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO playlist_items
		(playlist_id, asset_id, side, position) VALUES (11, 9, 'gambar', 1)`); err != nil {
		t.Fatal(err)
	}
	in = base
	in.TitlePlaylistID = 10
	in.ThumbnailPlaylistID = 11
	sch, err := e.svc.Create(in)
	if err != nil {
		t.Fatalf("jadwal grup terisi harus boleh: %v", err)
	}
	// Kosongkan lagi lalu Update ke grup itu: ditolak juga.
	if _, err := e.db.Exec(`DELETE FROM title_items WHERE playlist_id = 10`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Update(sch.ID, in); err == nil ||
		!strings.Contains(err.Error(), "masih kosong") {
		t.Errorf("update jadwal grup kosong err=%v, mau ditolak kosong", err)
	}
}
