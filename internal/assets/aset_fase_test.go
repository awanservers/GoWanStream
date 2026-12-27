package assets

import (
	"errors"
	"strings"
	"testing"
)

// Fase Aset: sort/search/limit, folder guard + ukuran, rename
// ekstensi tetap + terkunci, bulk hapus/pindah, UsedAssetIDs.
func TestSortSearchLimitAset(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeOK()
	names := []string{"b-rain.mp4", "A-rain.mp4", "c-100%.mp4", "d-lain.mp4"}
	ids := map[string]int64{}
	for _, n := range names {
		a := ts.uploadUtuh(t, "video", n, []byte("isi-"+n), 4)
		ids[n] = a.ID
	}
	ts.waitIdle(t)
	// Tanggal dibuat berbeda tegas untuk sort terbaru/terlama.
	dates := map[string]string{
		"b-rain.mp4": "2026-12-20T00:00:00Z",
		"A-rain.mp4": "2026-12-22T00:00:00Z",
		"c-100%.mp4": "2026-12-21T00:00:00Z",
		"d-lain.mp4": "2026-12-23T00:00:00Z",
	}
	for name, date := range dates {
		if _, err := ts.store.db.Exec(
			`UPDATE assets SET created_at = ? WHERE id = ?`, date, ids[name]); err != nil {
			t.Fatal(err)
		}
	}
	namaDari := func(list []Asset) []string {
		out := []string{}
		for _, a := range list {
			out = append(out, a.Name)
		}
		return out
	}
	cek := func(sort string, mau []string) {
		t.Helper()
		list, total, err := ts.store.ListAssetsQuery(ListQuery{Kind: "video", Sort: sort})
		if err != nil || total != 4 {
			t.Fatalf("sort %s: total=%d err=%v", sort, total, err)
		}
		if got := strings.Join(namaDari(list), ","); got != strings.Join(mau, ",") {
			t.Errorf("sort %s = %s, mau %s", sort, got, strings.Join(mau, ","))
		}
	}
	cek(SortTerbaru, []string{"d-lain.mp4", "A-rain.mp4", "c-100%.mp4", "b-rain.mp4"})
	cek(SortTerlama, []string{"b-rain.mp4", "c-100%.mp4", "A-rain.mp4", "d-lain.mp4"})
	cek(SortNamaAZ, []string{"A-rain.mp4", "b-rain.mp4", "c-100%.mp4", "d-lain.mp4"})
	cek(SortNamaZA, []string{"d-lain.mp4", "c-100%.mp4", "b-rain.mp4", "A-rain.mp4"})

	// Search tidak peka huruf; % dicari apa adanya, bukan wildcard.
	list, total, err := ts.store.ListAssetsQuery(ListQuery{Kind: "video", Search: "RAIN"})
	if err != nil || total != 2 || len(list) != 2 {
		t.Errorf("search RAIN: total=%d list=%v err=%v", total, namaDari(list), err)
	}
	list, total, _ = ts.store.ListAssetsQuery(ListQuery{Kind: "video", Search: "100%"})
	if total != 1 || len(list) != 1 || list[0].Name != "c-100%.mp4" {
		t.Errorf("search 100%%: total=%d list=%v", total, namaDari(list))
	}
	// Limit + total untuk Tampilkan Lebih Banyak.
	list, total, _ = ts.store.ListAssetsQuery(ListQuery{Kind: "video", Limit: 2})
	if total != 4 || len(list) != 2 {
		t.Errorf("limit 2: total=%d len=%d", total, len(list))
	}
	// Offset: chunk berikutnya tanpa tumpang tindih, ekor pendek
	// apa adanya, total tetap utuh (pagination load-more).
	chunk1, _, _ := ts.store.ListAssetsQuery(ListQuery{Kind: "video", Limit: 2, Offset: 0})
	chunk2, total, _ := ts.store.ListAssetsQuery(ListQuery{Kind: "video", Limit: 2, Offset: 2})
	chunk3, _, _ := ts.store.ListAssetsQuery(ListQuery{Kind: "video", Limit: 2, Offset: 3})
	if total != 4 || len(chunk2) != 2 || len(chunk3) != 1 {
		t.Fatalf("offset chunk: total=%d chunk2=%v chunk3=%v",
			total, namaDari(chunk2), namaDari(chunk3))
	}
	for _, a := range chunk2 {
		for _, b := range chunk1 {
			if a.ID == b.ID {
				t.Errorf("chunk offset tumpang tindih di %s", a.Name)
			}
		}
	}
	if chunk3[0].ID != chunk2[1].ID {
		t.Errorf("offset 3 = %s, mau baris terakhir %s", chunk3[0].Name, chunk2[1].Name)
	}
}

func TestFolderGuardUkuranDanRenameTerkunci(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeOK()
	folder, err := ts.store.CreateFolder("video", "Ambient")
	if err != nil {
		t.Fatal(err)
	}
	a := ts.uploadUtuh(t, "video", "satu.mp4", []byte("1234567890"), 4)
	ts.waitIdle(t)
	if err := ts.store.MoveAsset(a.ID, &folder.ID); err != nil {
		t.Fatal(err)
	}
	folders, err := ts.store.ListFolders("video")
	if err != nil || len(folders) != 1 || folders[0].Count != 1 ||
		folders[0].SizeBytes != 10 || folders[0].CreatedAt == "" {
		t.Fatalf("ListFolders ukuran/tanggal: %+v err=%v", folders, err)
	}
	// Hapus folder berisi ditolak, folder + aset utuh.
	err = ts.store.DeleteFolder(folder.ID)
	var val *ErrValidation
	if !errors.As(err, &val) || !strings.Contains(err.Error(), "masih berisi 1 file") {
		t.Fatalf("DeleteFolder berisi err=%v", err)
	}

	// Rename ekstensi tetap: tanpa ekstensi, dengan ekstensi sama,
	// ekstensi lain tidak mengganti ekstensi asli.
	if err := ts.store.RenameAsset(a.ID, "Baru"); err != nil {
		t.Fatal(err)
	}
	if got, _ := ts.store.GetAsset(a.ID); got.Name != "Baru.mp4" {
		t.Errorf("rename tanpa ekstensi: %q", got.Name)
	}
	if err := ts.store.RenameAsset(a.ID, "Baru Lagi.mp4"); err != nil {
		t.Fatal(err)
	}
	if got, _ := ts.store.GetAsset(a.ID); got.Name != "Baru Lagi.mp4" {
		t.Errorf("rename ekstensi sama: %q", got.Name)
	}
	if err := ts.store.RenameAsset(a.ID, "jahat.exe"); err != nil {
		t.Fatal(err)
	}
	if got, _ := ts.store.GetAsset(a.ID); got.Name != "jahat.exe.mp4" {
		t.Errorf("rename ekstensi lain: %q, mau ekstensi asli tetap", got.Name)
	}
	if err := ts.store.RenameAsset(a.ID, "a/b"); err == nil {
		t.Error("rename mengandung garis miring diterima")
	}
	if err := ts.store.RenameAsset(a.ID, "   "); err == nil {
		t.Error("rename kosong diterima")
	}

	// Dipakai playlist: terkunci rename + hapus, UsedAssetIDs tahu.
	db := ts.store.db
	if _, err := db.Exec(`INSERT INTO playlists (name) VALUES ('P1')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		`INSERT INTO playlist_items (playlist_id, asset_id, position) VALUES (1, ?, 1)`,
		a.ID); err != nil {
		t.Fatal(err)
	}
	used, err := ts.store.UsedAssetIDs()
	if err != nil || !used[a.ID] {
		t.Errorf("UsedAssetIDs playlist: %v err=%v", used, err)
	}
	var inUse *ErrInUse
	if err := ts.store.RenameAsset(a.ID, "Tidak Boleh"); !errors.As(err, &inUse) {
		t.Errorf("rename terkunci err=%v, mau ErrInUse", err)
	}
	if err := ts.store.DeleteAsset(a.ID); !errors.As(err, &inUse) {
		t.Errorf("hapus terkunci err=%v, mau ErrInUse", err)
	}
	if err := ts.store.MoveAsset(a.ID, nil); !errors.As(err, &inUse) {
		t.Errorf("pindah terkunci err=%v, mau ErrInUse", err)
	}
	if got, _ := ts.store.GetAsset(a.ID); got.FolderID == nil || *got.FolderID != folder.ID {
		t.Errorf("aset terkunci ikut pindah: folder=%v", got.FolderID)
	}
}

func TestBulkHapusPindah(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeOK()
	folder, _ := ts.store.CreateFolder("video", "Tujuan")
	a := ts.uploadUtuh(t, "video", "a.mp4", []byte("a"), 1)
	b := ts.uploadUtuh(t, "video", "b.mp4", []byte("b"), 1)
	c := ts.uploadUtuh(t, "video", "c.mp4", []byte("c"), 1)
	ts.waitIdle(t)
	// c dipakai playlist: bulk hapus melewatinya, a+b terhapus.
	db := ts.store.db
	if _, err := db.Exec(`INSERT INTO playlists (name) VALUES ('P1')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		`INSERT INTO playlist_items (playlist_id, asset_id, position) VALUES (1, ?, 1)`,
		c.ID); err != nil {
		t.Fatal(err)
	}
	// Bulk pindah: a+b pindah, c TERKUNCI dilewati + dilaporkan namanya.
	res, err := ts.store.BulkMove([]int64{a.ID, b.ID, c.ID}, &folder.ID)
	if err != nil || res.Done != 2 || len(res.Failed) != 1 ||
		!strings.Contains(res.Failed[0], "c.mp4") ||
		!strings.Contains(res.Failed[0], "terkunci") {
		t.Fatalf("BulkMove terkunci dilewati: %+v err=%v", res, err)
	}
	if got, _ := ts.store.GetAsset(c.ID); got.FolderID != nil {
		t.Errorf("aset terkunci ikut bulk pindah ke folder %v", *got.FolderID)
	}
	res, err = ts.store.BulkDelete([]int64{a.ID, b.ID, c.ID, 9999})
	if err != nil || res.Done != 2 || len(res.Failed) != 2 {
		t.Fatalf("BulkDelete: %+v err=%v", res, err)
	}
	if _, err := ts.store.GetAsset(c.ID); err != nil {
		t.Errorf("aset terkunci ikut terhapus bulk: %v", err)
	}
	if _, err := ts.store.BulkDelete(nil); err == nil {
		t.Error("BulkDelete tanpa pilihan diterima")
	}
	// Bulk pindah yang isinya cuma terkunci: tidak ada yang pindah.
	res, err = ts.store.BulkMove([]int64{c.ID}, &folder.ID)
	if err != nil || res.Done != 0 || len(res.Failed) != 1 {
		t.Fatalf("BulkMove cuma terkunci: %+v err=%v", res, err)
	}
}
