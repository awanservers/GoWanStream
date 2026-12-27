package assets

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/awanservers/GoWanStream/internal/db"
	"github.com/awanservers/GoWanStream/internal/probe"
)

type testStore struct {
	store  *Store
	data   string
	userID int64
}

func newTestStore(t *testing.T) *testStore {
	t.Helper()
	data := filepath.Join(t.TempDir(), "data")
	database, err := db.Open(filepath.Join(data, "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(database); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}
	if _, err := database.Exec(
		`INSERT INTO users (username, password_hash) VALUES ('admin', 'x')`); err != nil {
		t.Fatal(err)
	}
	settings := db.NewSettings(database)
	store, err := NewStore(database, data, settings)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	store.Start(context.Background())
	t.Cleanup(store.Close)
	return &testStore{store: store, data: data, userID: 1}
}

// stubProbeOK probe palsu yang menganggap semua file video siap, supaya
// tes upload tidak bergantung ffmpeg.
func (ts *testStore) stubProbeOK() {
	ts.store.probeFn = func(ctx context.Context, path string) (probe.MediaInfo, error) {
		return probe.MediaInfo{
			Kind: "video", Format: "mov,mp4", DurationSeconds: 60,
			VideoCodec: "h264", AudioCodec: "aac", Width: 1280, Height: 720,
			FPS: 25, Bitrate: 2_000_000, GOPSeconds: 2, HasGOP: true,
		}, nil
	}
	ts.store.thumbFn = func(ctx context.Context, src, dst string, at float64) error {
		return os.WriteFile(dst, []byte("jpeg-palsu"), 0o600)
	}
}

func (ts *testStore) waitIdle(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := ts.store.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}
}

// uploadUtuh mengupload isi lewat init+chunk+complete dalam potongan size.
func (ts *testStore) uploadUtuh(t *testing.T, kind, name string, isi []byte, potong int) Asset {
	t.Helper()
	sess, err := ts.store.InitUpload(ts.userID, kind, nil, name, int64(len(isi)))
	if err != nil {
		t.Fatalf("InitUpload %s: %v", name, err)
	}
	var off int64
	for off < int64(len(isi)) {
		end := off + int64(potong)
		if end > int64(len(isi)) {
			end = int64(len(isi))
		}
		off, err = ts.store.Chunk(sess.ID, ts.userID, off, bytes.NewReader(isi[off:end]))
		if err != nil {
			t.Fatalf("Chunk offset %d: %v", off, err)
		}
	}
	asset, err := ts.store.Complete(sess.ID, ts.userID)
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	return asset
}

func (ts *testStore) countRows(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := ts.store.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (ts *testStore) filesIn(t *testing.T, sub string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(ts.data, sub))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestUploadResumeChunkDobelDanOffsetSalah(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeOK()
	isi := bytes.Repeat([]byte("0123456789"), 100) // 1000 byte

	sess, err := ts.store.InitUpload(ts.userID, "video", nil, "Lagu Saya.mp4", int64(len(isi)))
	if err != nil {
		t.Fatalf("InitUpload: %v", err)
	}
	// Chunk pertama 400.
	off, err := ts.store.Chunk(sess.ID, ts.userID, 0, bytes.NewReader(isi[:400]))
	if err != nil || off != 400 {
		t.Fatalf("chunk 1: off=%d err=%v", off, err)
	}
	// Koneksi putus, resume: tanya offset server.
	st, err := ts.store.UploadStatus(sess.ID, ts.userID)
	if err != nil || st.Offset != 400 {
		t.Fatalf("status resume: %+v err=%v", st, err)
	}
	// Chunk dobel (kirim ulang 0..400): aman, offset tetap 400.
	off, err = ts.store.Chunk(sess.ID, ts.userID, 0, bytes.NewReader(isi[:400]))
	if err != nil || off != 400 {
		t.Fatalf("chunk dobel: off=%d err=%v", off, err)
	}
	// Chunk tumpang tindih 200..600: hanya ekornya yang ditambah.
	off, err = ts.store.Chunk(sess.ID, ts.userID, 200, bytes.NewReader(isi[200:600]))
	if err != nil || off != 600 {
		t.Fatalf("chunk tumpang tindih: off=%d err=%v", off, err)
	}
	// Offset melompat (chunk hilang): ditolak, server balas offset benar.
	_, err = ts.store.Chunk(sess.ID, ts.userID, 900, bytes.NewReader(isi[900:]))
	var mismatch *ErrOffsetMismatch
	if !errors.As(err, &mismatch) || mismatch.Offset != 600 {
		t.Fatalf("offset salah: err=%v, mau ErrOffsetMismatch offset 600", err)
	}
	// Complete sebelum utuh: ditolak dengan offset benar.
	_, err = ts.store.Complete(sess.ID, ts.userID)
	if !errors.As(err, &mismatch) || mismatch.Offset != 600 {
		t.Fatalf("complete belum utuh: err=%v", err)
	}
	// Selesaikan dari offset server.
	off, err = ts.store.Chunk(sess.ID, ts.userID, 600, bytes.NewReader(isi[600:]))
	if err != nil || off != 1000 {
		t.Fatalf("chunk terakhir: off=%d err=%v", off, err)
	}
	asset, err := ts.store.Complete(sess.ID, ts.userID)
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	ts.waitIdle(t)
	got, err := ts.store.GetAsset(asset.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ProbeStatus != "selesai" || got.Readiness != "ready" || got.Name != "Lagu Saya.mp4" {
		t.Errorf("aset sesudah probe: %+v", got)
	}
	// Isi file di disk persis sama, nama disk acak bukan nama asli.
	body, err := os.ReadFile(filepath.Join(ts.data, got.Path))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, isi) {
		t.Errorf("isi file rusak sesudah resume/dobel")
	}
	if strings.Contains(got.Path, "Lagu") || !strings.HasSuffix(got.Path, ".mp4") {
		t.Errorf("path disk %q, mau id acak + .mp4", got.Path)
	}
	if got.ThumbnailPath == "" {
		t.Errorf("thumbnail kosong")
	}
	// Sesi selesai dipertahankan ber-asset_id sampai kedaluwarsa
	// supaya complete/status ulang idempotent (bukan dihapus).
	if n := ts.countRows(t, "upload_sessions"); n != 1 {
		t.Errorf("sesi selesai tersisa %d, mau 1 (hasil complete)", n)
	}
}

func TestUploadBatasUkuranDanEkstensi(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeOK()
	if err := ts.store.settings.SetMaxUploadBytes(100); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.store.InitUpload(ts.userID, "video", nil, "besar.mp4", 101); !errors.Is(err, ErrTooLarge) {
		t.Errorf("init melebihi batas: err=%v, mau ErrTooLarge", err)
	}
	// Pesan batas memakai satuan manusiawi, bukan byte mentah
	// (minor QA v0.1): 1618512 byte = 1.5 MiB, batas 1073742 = 1.0 MiB.
	if err := ts.store.settings.SetMaxUploadBytes(1073742); err != nil {
		t.Fatal(err)
	}
	_, err := ts.store.InitUpload(ts.userID, "video", nil, "besar.mp4", 1618512)
	if !errors.Is(err, ErrTooLarge) ||
		!strings.Contains(err.Error(), "1.5 MiB") ||
		!strings.Contains(err.Error(), "1.0 MiB") ||
		strings.Contains(err.Error(), "1618512") ||
		strings.Contains(err.Error(), "1073742") {
		t.Errorf("pesan melebihi batas = %v, mau satuan MiB manusiawi", err)
	}
	if err := ts.store.settings.SetMaxUploadBytes(100); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.store.InitUpload(ts.userID, "video", nil, "kosong.mp4", 0); err == nil {
		t.Errorf("init ukuran 0 diterima")
	}
	// Ekstensi tidak cocok jenis tab ditolak sejak init.
	if _, err := ts.store.InitUpload(ts.userID, "video", nil, "lagu.mp3", 50); err == nil {
		t.Errorf("mp3 di tab video diterima")
	}
	if _, err := ts.store.InitUpload(ts.userID, "video", nil, "jahat.exe", 50); err == nil {
		t.Errorf("exe diterima")
	}
	if _, err := ts.store.InitUpload(ts.userID, "ngawur", nil, "x.mp4", 50); err == nil {
		t.Errorf("jenis ngawur diterima")
	}
	// Chunk yang membuat total melebihi ukuran deklarasi: sesi dibatalkan
	// bersih, tidak ada file parsial yatim.
	sess, err := ts.store.InitUpload(ts.userID, "video", nil, "kecil.mp4", 50)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.store.Chunk(sess.ID, ts.userID, 0, bytes.NewReader(make([]byte, 60))); err == nil {
		t.Fatalf("chunk melebihi deklarasi diterima")
	}
	if n := ts.countRows(t, "upload_sessions"); n != 0 {
		t.Errorf("sesi tersisa %d sesudah chunk berlebih", n)
	}
	if files := ts.filesIn(t, "uploads"); len(files) != 0 {
		t.Errorf("file parsial yatim: %v", files)
	}
}

func TestUploadSisaDisk(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeOK()
	ts.store.diskReserve = 10
	// Disk hampir penuh sejak init.
	ts.store.diskFreeFn = func(path string) (uint64, error) { return 50, nil }
	if _, err := ts.store.InitUpload(ts.userID, "video", nil, "x.mp4", 100); !errors.Is(err, ErrDiskFull) {
		t.Errorf("init disk penuh: err=%v, mau ErrDiskFull", err)
	}
	// Cukup saat init, habis di tengah upload: chunk ditolak dan sesi
	// dibersihkan tanpa yatim.
	free := uint64(1 << 20)
	ts.store.diskFreeFn = func(path string) (uint64, error) { return free, nil }
	sess, err := ts.store.InitUpload(ts.userID, "video", nil, "x.mp4", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.store.Chunk(sess.ID, ts.userID, 0, bytes.NewReader(make([]byte, 500))); err != nil {
		t.Fatal(err)
	}
	free = 5 // disk habis oleh proses lain
	if _, err := ts.store.Chunk(sess.ID, ts.userID, 500, bytes.NewReader(make([]byte, 500))); !errors.Is(err, ErrDiskFull) {
		t.Errorf("chunk disk penuh: err=%v, mau ErrDiskFull", err)
	}
	if n := ts.countRows(t, "upload_sessions"); n != 0 {
		t.Errorf("sesi tersisa %d sesudah disk penuh", n)
	}
	if files := ts.filesIn(t, "uploads"); len(files) != 0 {
		t.Errorf("file parsial yatim sesudah disk penuh: %v", files)
	}
}

func TestTabrakanNamaMustahil(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeOK()
	a := ts.uploadUtuh(t, "video", "Sama Persis.mp4", []byte("isi-pertama"), 4)
	b := ts.uploadUtuh(t, "video", "Sama Persis.mp4", []byte("isi-kedua!!"), 4)
	ts.waitIdle(t)
	ga, _ := ts.store.GetAsset(a.ID)
	gb, _ := ts.store.GetAsset(b.ID)
	if ga.Path == gb.Path {
		t.Errorf("path disk tabrakan: %s", ga.Path)
	}
	bodyA, _ := os.ReadFile(filepath.Join(ts.data, ga.Path))
	bodyB, _ := os.ReadFile(filepath.Join(ts.data, gb.Path))
	if string(bodyA) != "isi-pertama" || string(bodyB) != "isi-kedua!!" {
		t.Errorf("isi tertukar: %q / %q", bodyA, bodyB)
	}
}

func TestSesiKedaluwarsaDanParsialYatimDibersihkan(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeOK()
	sess, err := ts.store.InitUpload(ts.userID, "video", nil, "x.mp4", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.store.Chunk(sess.ID, ts.userID, 0, bytes.NewReader(make([]byte, 100))); err != nil {
		t.Fatal(err)
	}
	// File parsial yatim tanpa sesi (sisa crash lama).
	orphan := filepath.Join(ts.data, "uploads", "yatim.part")
	if err := os.WriteFile(orphan, []byte("sampah"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(orphan, old, old); err != nil {
		t.Fatal(err)
	}
	// Cleanup sesudah sesi kedaluwarsa (24 jam dari aktivitas terakhir).
	if err := ts.store.Cleanup(time.Now().Add(25 * time.Hour)); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if n := ts.countRows(t, "upload_sessions"); n != 0 {
		t.Errorf("sesi kedaluwarsa tersisa %d", n)
	}
	if files := ts.filesIn(t, "uploads"); len(files) != 0 {
		t.Errorf("file parsial tersisa: %v", files)
	}
}

func TestFilePalsuDitolakBersihDenganPemberitahuan(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe tidak ada")
	}
	ts := newTestStore(t) // probe asli
	asset := ts.uploadUtuh(t, "video", "palsu.mp4", []byte("sampah bukan video sama sekali"), 8)
	ts.waitIdle(t)
	if _, err := ts.store.GetAsset(asset.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("baris aset palsu masih ada: err=%v", err)
	}
	if files := ts.filesIn(t, filepath.Join("assets", "video")); len(files) != 0 {
		t.Errorf("file palsu yatim: %v", files)
	}
	if files := ts.filesIn(t, "thumbs"); len(files) != 0 {
		t.Errorf("thumbnail yatim: %v", files)
	}
	notices, err := ts.store.Notices(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(notices) != 1 || notices[0].Name != "palsu.mp4" || notices[0].Message == "" {
		t.Errorf("pemberitahuan probe gagal: %+v", notices)
	}
}

func TestJenisIsiTidakCocokTabDitolak(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg tidak ada")
	}
	ts := newTestStore(t)
	// Audio asli tapi ekstensi .mp4 diupload ke tab video.
	mp3 := filepath.Join(t.TempDir(), "a.mp3")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi",
		"-i", "sine=frequency=440:duration=1", "-c:a", "libmp3lame", mp3)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	isi, err := os.ReadFile(mp3)
	if err != nil {
		t.Fatal(err)
	}
	asset := ts.uploadUtuh(t, "video", "ternyata-audio.mp4", isi, 4096)
	ts.waitIdle(t)
	if _, err := ts.store.GetAsset(asset.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("aset jenis tidak cocok masih ada")
	}
	notices, _ := ts.store.Notices(10)
	if len(notices) != 1 || !strings.Contains(notices[0].Message, "Audio") {
		t.Errorf("pesan jenis tidak cocok: %+v", notices)
	}
}

func TestProbeAsliVideoAudioGambarDanKesiapan(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg tidak ada")
	}
	ts := newTestStore(t)
	gen := func(name string, args ...string) []byte {
		path := filepath.Join(t.TempDir(), name)
		full := append([]string{"-v", "error", "-y"}, args...)
		full = append(full, path)
		cmd := exec.Command("ffmpeg", full...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %s: %v %s", name, err, out)
		}
		isi, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return isi
	}

	ready := ts.uploadUtuh(t, "video", "siap.mp4", gen("siap.mp4",
		"-f", "lavfi", "-i", "testsrc=duration=5:size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=5",
		"-c:v", "libx264", "-g", "50", "-keyint_min", "50", "-sc_threshold", "0",
		"-c:a", "aac", "-shortest"), 8192)
	bisu := ts.uploadUtuh(t, "video", "bisu.mp4", gen("bisu.mp4",
		"-f", "lavfi", "-i", "testsrc=duration=3:size=320x240:rate=25",
		"-c:v", "libx264", "-g", "50", "-an"), 8192)
	gop := ts.uploadUtuh(t, "video", "gop-panjang.mp4", gen("gop.mp4",
		"-f", "lavfi", "-i", "testsrc=duration=10:size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=10",
		"-c:v", "libx264", "-g", "250", "-keyint_min", "250", "-sc_threshold", "0",
		"-c:a", "aac", "-shortest"), 8192)
	audio := ts.uploadUtuh(t, "audio", "lagu.mp3", gen("lagu.mp3",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2", "-c:a", "libmp3lame"), 4096)
	gambar := ts.uploadUtuh(t, "gambar", "sampul.jpg", gen("sampul.jpg",
		"-f", "lavfi", "-i", "color=c=red:s=320x240", "-frames:v", "1"), 4096)
	ts.waitIdle(t)

	got, err := ts.store.GetAsset(ready.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Readiness != "ready" || got.ProbeStatus != "selesai" || got.ThumbnailPath == "" {
		t.Errorf("video siap: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(ts.data, got.ThumbnailPath)); err != nil {
		t.Errorf("file thumbnail tidak ada: %v", err)
	}

	got, _ = ts.store.GetAsset(bisu.ID)
	if got.Readiness != "not_ready" || !strings.Contains(got.ReadinessReason, "trek audio") {
		t.Errorf("video bisu: readiness=%s alasan=%q", got.Readiness, got.ReadinessReason)
	}

	got, _ = ts.store.GetAsset(gop.ID)
	if got.Readiness != "not_ready" || !strings.Contains(got.ReadinessReason, "Keyframe") {
		t.Errorf("video GOP panjang: readiness=%s alasan=%q", got.Readiness, got.ReadinessReason)
	}

	got, _ = ts.store.GetAsset(audio.ID)
	if got.ProbeStatus != "selesai" || got.AudioCodec != "mp3" || got.DurationSeconds == nil || *got.DurationSeconds < 1.5 {
		t.Errorf("audio terprobe: %+v", got)
	}

	got, _ = ts.store.GetAsset(gambar.ID)
	if got.ProbeStatus != "selesai" || got.Width == nil || *got.Width != 320 || got.Height == nil || *got.Height != 240 {
		t.Errorf("gambar terprobe: %+v", got)
	}
}

func TestReadinessAlasanSpesifik(t *testing.T) {
	base := probe.MediaInfo{
		Kind: "video", DurationSeconds: 60, VideoCodec: "h264",
		AudioCodec: "aac", GOPSeconds: 2, HasGOP: true,
	}
	if ok, alasan := Readiness(base); !ok || len(alasan) != 0 {
		t.Errorf("siap: ok=%v alasan=%v", ok, alasan)
	}
	cases := []struct {
		nama  string
		ubah  func(*probe.MediaInfo)
		frasa string
	}{
		{"codec video", func(i *probe.MediaInfo) { i.VideoCodec = "hevc" }, "hevc"},
		{"tanpa audio", func(i *probe.MediaInfo) { i.AudioCodec = "" }, "trek audio"},
		{"codec audio", func(i *probe.MediaInfo) { i.AudioCodec = "mp3" }, "mp3"},
		{"keyframe jarang", func(i *probe.MediaInfo) { i.GOPSeconds = 8 }, "8"},
	}
	for _, c := range cases {
		info := base
		c.ubah(&info)
		ok, alasan := Readiness(info)
		if ok || len(alasan) == 0 || !strings.Contains(strings.Join(alasan, " "), c.frasa) {
			t.Errorf("%s: ok=%v alasan=%v, mau memuat %q", c.nama, ok, alasan, c.frasa)
		}
	}
}

func TestFolderCRUDDanPindahAset(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeOK()
	folder, err := ts.store.CreateFolder("video", "Ambient")
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	if _, err := ts.store.CreateFolder("video", "Ambient"); err == nil {
		t.Errorf("folder dobel nama sama diterima")
	}
	if _, err := ts.store.CreateFolder("video", "  "); err == nil {
		t.Errorf("folder nama kosong diterima")
	}
	// Folder nama sama di jenis lain boleh.
	if _, err := ts.store.CreateFolder("audio", "Ambient"); err != nil {
		t.Errorf("folder audio nama sama ditolak: %v", err)
	}

	asset := ts.uploadUtuh(t, "video", "a.mp4", []byte("isi-a"), 2)
	ts.waitIdle(t)
	if err := ts.store.MoveAsset(asset.ID, &folder.ID); err != nil {
		t.Fatalf("MoveAsset: %v", err)
	}
	list, err := ts.store.ListAssets("video", &folder.ID, true)
	if err != nil || len(list) != 1 {
		t.Fatalf("filter folder: %v %+v", err, list)
	}
	list, _ = ts.store.ListAssets("video", nil, true)
	if len(list) != 0 {
		t.Errorf("filter tanpa folder berisi %d, mau 0", len(list))
	}
	// Pindah ke folder jenis lain ditolak.
	audioFolders, _ := ts.store.ListFolders("audio")
	if err := ts.store.MoveAsset(asset.ID, &audioFolders[0].ID); err == nil {
		t.Errorf("pindah ke folder audio diterima untuk aset video")
	}
	// Rename folder + aset.
	if err := ts.store.RenameFolder(folder.ID, "Ambient 24/7"); err != nil {
		t.Errorf("RenameFolder: %v", err)
	}
	if err := ts.store.RenameAsset(asset.ID, "Judul Baru"); err != nil {
		t.Errorf("RenameAsset: %v", err)
	}
	got, _ := ts.store.GetAsset(asset.ID)
	if got.Name != "Judul Baru.mp4" {
		t.Errorf("nama aset %q, mau ekstensi tetap Judul Baru.mp4", got.Name)
	}
	if err := ts.store.RenameAsset(asset.ID, " "); err == nil {
		t.Errorf("rename aset kosong diterima")
	}
	// Hapus folder berisi aset: DITOLAK pesan jelas, aset + folder utuh.
	if err := ts.store.DeleteFolder(folder.ID); err == nil ||
		!strings.Contains(err.Error(), "masih berisi 1 file") {
		t.Fatalf("DeleteFolder berisi err=%v, mau ditolak masih berisi", err)
	}
	got, err = ts.store.GetAsset(asset.ID)
	if err != nil {
		t.Fatalf("aset ikut terhapus bersama folder: %v", err)
	}
	if got.FolderID == nil || *got.FolderID != folder.ID {
		t.Errorf("folder aset berubah sesudah hapus folder ditolak: %v", got.FolderID)
	}
	// Keluarkan aset, folder kosong baru bisa dihapus.
	if err := ts.store.MoveAsset(asset.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := ts.store.DeleteFolder(folder.ID); err != nil {
		t.Fatalf("DeleteFolder kosong: %v", err)
	}
}

func TestGuardHapusAsetDipakai(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeOK()
	asset := ts.uploadUtuh(t, "video", "dipakai.mp4", []byte("isi"), 2)
	ts.waitIdle(t)
	db := ts.store.db
	if _, err := db.Exec(`INSERT INTO playlists (name) VALUES ('Playlist Ambient')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		`INSERT INTO playlist_items (playlist_id, asset_id, position) VALUES (1, ?, 1)`, asset.ID); err != nil {
		t.Fatal(err)
	}
	err := ts.store.DeleteAsset(asset.ID)
	var inUse *ErrInUse
	if !errors.As(err, &inUse) || !strings.Contains(err.Error(), "Playlist Ambient") {
		t.Fatalf("hapus dipakai playlist: err=%v", err)
	}

	// Lepas dari playlist, pakai langsung di stream + jadwal aktif.
	if _, err := db.Exec(`DELETE FROM playlist_items`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO destinations (name, rtmp_url) VALUES ('YouTube', 'rtmp://a.rtmp.youtube.com/live2')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		`INSERT INTO streams (name, asset_id, destination_id) VALUES ('Live Pagi', ?, 1)`, asset.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		`INSERT INTO schedules (stream_id, kind, start_time, duration_minutes, enabled)
		 VALUES (1, 'harian', '06:00', 60, 1)`); err != nil {
		t.Fatal(err)
	}
	err = ts.store.DeleteAsset(asset.ID)
	if !errors.As(err, &inUse) || !strings.Contains(err.Error(), "Live Pagi") ||
		!strings.Contains(err.Error(), "jadwal") {
		t.Fatalf("hapus dipakai stream+jadwal: err=%v", err)
	}
	if _, err := ts.store.GetAsset(asset.ID); err != nil {
		t.Errorf("aset terhapus padahal dipakai: %v", err)
	}

	// Lepas semua: hapus bersih file+thumbnail+baris.
	if _, err := db.Exec(`DELETE FROM schedules`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM streams`); err != nil {
		t.Fatal(err)
	}
	got, _ := ts.store.GetAsset(asset.ID)
	if err := ts.store.DeleteAsset(asset.ID); err != nil {
		t.Fatalf("DeleteAsset bebas: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ts.data, got.Path)); !os.IsNotExist(err) {
		t.Errorf("file aset tidak terhapus")
	}
	if _, err := os.Stat(filepath.Join(ts.data, got.ThumbnailPath)); !os.IsNotExist(err) {
		t.Errorf("thumbnail tidak terhapus")
	}
	if _, err := ts.store.GetAsset(asset.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("baris aset masih ada")
	}
}

func TestThumbnailPathTraversalDitolak(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeOK()
	asset := ts.uploadUtuh(t, "video", "a.mp4", []byte("isi"), 2)
	ts.waitIdle(t)
	got, _ := ts.store.GetAsset(asset.ID)
	abs, err := ts.store.ThumbnailAbs(got)
	if err != nil || !strings.HasPrefix(abs, filepath.Join(ts.data, "thumbs")) {
		t.Errorf("ThumbnailAbs sah: %q err=%v", abs, err)
	}
	// Path thumbnail rusak/jahat di DB tidak boleh keluar folder thumbs.
	jahat := got
	jahat.ThumbnailPath = "../gowanstream.db"
	if _, err := ts.store.ThumbnailAbs(jahat); err == nil {
		t.Errorf("path traversal thumbnail diterima")
	}
	jahat.ThumbnailPath = "/etc/passwd"
	if _, err := ts.store.ThumbnailAbs(jahat); err == nil {
		t.Errorf("path absolut thumbnail diterima")
	}
}

// Mayor reviewer Task 4: error probe transien (ffprobe hilang/timeout)
// tidak boleh menghapus file bagus. Aset dipertahankan berstatus
// memproses + alasan jelas, dan diprobe ulang saat boot berikutnya.
func TestProbeErrorTransienAsetDipertahankan(t *testing.T) {
	ts := newTestStore(t)
	ts.store.probeFn = func(ctx context.Context, path string) (probe.MediaInfo, error) {
		return probe.MediaInfo{}, errors.New("ffprobe tidak ditemukan di PATH; pasang ffmpeg di server")
	}
	ts.store.thumbFn = func(ctx context.Context, src, dst string, at float64) error { return nil }
	isi := []byte("isi-video-bagus")
	asset := ts.uploadUtuh(t, "video", "bagus.mp4", isi, 4)
	ts.waitIdle(t)

	got, err := ts.store.GetAsset(asset.ID)
	if err != nil {
		t.Fatalf("aset terhapus oleh error probe transien: %v", err)
	}
	if got.ProbeStatus != "memproses" || got.Readiness != "not_ready" {
		t.Errorf("status sesudah error transien: probe=%s readiness=%s", got.ProbeStatus, got.Readiness)
	}
	if !strings.Contains(got.ReadinessReason, "ffprobe") ||
		!strings.Contains(got.ReadinessReason, "Periksa ulang") {
		t.Errorf("alasan error transien tidak jelas: %q", got.ReadinessReason)
	}
	body, err := os.ReadFile(filepath.Join(ts.data, got.Path))
	if err != nil || !bytes.Equal(body, isi) {
		t.Errorf("file aset hilang/rusak: err=%v isi=%q", err, body)
	}
	if notices, _ := ts.store.Notices(10); len(notices) != 0 {
		t.Errorf("error transien jadi pemberitahuan ditolak: %+v", notices)
	}

	// Boot berikutnya (ffmpeg sudah dipasang): aset memproses diantrekan
	// ulang otomatis dan selesai tanpa upload ulang.
	ts.store.Close()
	store2, err := NewStore(ts.store.db, ts.data, ts.store.settings)
	if err != nil {
		t.Fatal(err)
	}
	defer store2.Close()
	store2.probeFn = func(ctx context.Context, path string) (probe.MediaInfo, error) {
		return probe.MediaInfo{
			Kind: "video", DurationSeconds: 60, VideoCodec: "h264",
			AudioCodec: "aac", GOPSeconds: 2, HasGOP: true,
		}, nil
	}
	store2.thumbFn = func(ctx context.Context, src, dst string, at float64) error {
		return os.WriteFile(dst, []byte("jpeg"), 0o600)
	}
	store2.Start(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := store2.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle boot ulang: %v", err)
	}
	got, err = store2.GetAsset(asset.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ProbeStatus != "selesai" || got.Readiness != "ready" || got.ReadinessReason != "" {
		t.Errorf("sesudah probe ulang boot: %+v", got)
	}
}

// Mayor reviewer Task 4: complete idempotent. Respons complete yang
// hilang di jaringan tidak boleh membuat retry 404 / aset dobel.
func TestCompleteIdempotent(t *testing.T) {
	ts := newTestStore(t)
	ts.stubProbeOK()
	isi := bytes.Repeat([]byte("x"), 100)
	sess, err := ts.store.InitUpload(ts.userID, "video", nil, "a.mp4", int64(len(isi)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.store.Chunk(sess.ID, ts.userID, 0, bytes.NewReader(isi)); err != nil {
		t.Fatal(err)
	}
	asset, err := ts.store.Complete(sess.ID, ts.userID)
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	// Retry complete (respons pertama hilang): aset yang sama.
	lagi, err := ts.store.Complete(sess.ID, ts.userID)
	if err != nil {
		t.Fatalf("Complete ulang: %v", err)
	}
	if lagi.ID != asset.ID {
		t.Errorf("Complete ulang membuat aset dobel: %d != %d", lagi.ID, asset.ID)
	}
	// Status sesi selesai: offset penuh, bukan 404.
	st, err := ts.store.UploadStatus(sess.ID, ts.userID)
	if err != nil {
		t.Fatalf("UploadStatus sesudah complete: %v", err)
	}
	if st.Offset != int64(len(isi)) || st.AssetID != asset.ID || !st.Completed {
		t.Errorf("status sesudah complete: %+v, mau offset penuh + aset %d", st, asset.ID)
	}
	// Chunk dobel sesudah complete: aman, offset tetap penuh.
	off, err := ts.store.Chunk(sess.ID, ts.userID, 0, bytes.NewReader(isi))
	if err != nil || off != int64(len(isi)) {
		t.Errorf("chunk sesudah complete: off=%d err=%v", off, err)
	}
	ts.waitIdle(t)
	if n := ts.countRows(t, "assets"); n != 1 {
		t.Errorf("jumlah aset %d, mau 1", n)
	}
	// Sesi selesai kedaluwarsa dibersihkan, asetnya tetap.
	if err := ts.store.Cleanup(time.Now().Add(25 * time.Hour)); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if n := ts.countRows(t, "upload_sessions"); n != 0 {
		t.Errorf("sesi selesai kedaluwarsa tersisa %d", n)
	}
	if _, err := ts.store.GetAsset(asset.ID); err != nil {
		t.Errorf("aset ikut terhapus cleanup sesi: %v", err)
	}
	if _, err := ts.store.Complete(sess.ID, ts.userID); !errors.Is(err, ErrNotFound) {
		t.Errorf("complete sesudah sesi kedaluwarsa: err=%v, mau ErrNotFound", err)
	}
}

// Mayor reviewer Task 4: GOP TS ber-offset PTS. Keyframe tiap 2 detik
// dengan output_ts_offset 10 harus READY; ekor tanpa keyframe 3,4 detik
// di TS normal harus BELUM READY (bukan lolos karena start_time).
func TestProbeTSOffsetDanEkorKesiapan(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg tidak ada")
	}
	ts := newTestStore(t)
	gen := func(name string, args ...string) []byte {
		path := filepath.Join(t.TempDir(), name)
		full := append([]string{"-v", "error", "-y"}, args...)
		full = append(full, path)
		cmd := exec.Command("ffmpeg", full...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %s: %v %s", name, err, out)
		}
		isi, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return isi
	}
	offset := ts.uploadUtuh(t, "video", "offset.mkv", gen("offset.ts",
		"-f", "lavfi", "-i", "testsrc=duration=10:size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=10",
		"-c:v", "libx264", "-g", "50", "-keyint_min", "50", "-sc_threshold", "0",
		"-c:a", "aac", "-shortest", "-output_ts_offset", "10"), 8192)
	ekor := ts.uploadUtuh(t, "video", "ekor.mkv", gen("ekor.ts",
		"-f", "lavfi", "-i", "testsrc=duration=3.4:size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=3.4",
		"-c:v", "libx264", "-g", "250", "-keyint_min", "250", "-sc_threshold", "0",
		"-c:a", "aac", "-shortest"), 8192)
	ts.waitIdle(t)

	got, err := ts.store.GetAsset(offset.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Readiness != "ready" {
		t.Errorf("TS offset keyframe 2dtk: readiness=%s alasan=%q gop=%v",
			got.Readiness, got.ReadinessReason, got.GOPSeconds)
	}
	if got.ThumbnailPath == "" {
		t.Errorf("TS offset thumbnail kosong")
	}
	got, err = ts.store.GetAsset(ekor.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Readiness != "not_ready" || !strings.Contains(got.ReadinessReason, "Keyframe") {
		t.Errorf("TS ekor 3,4dtk tanpa keyframe: readiness=%s alasan=%q",
			got.Readiness, got.ReadinessReason)
	}
}
