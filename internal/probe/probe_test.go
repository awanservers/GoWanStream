package probe_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/awanservers/GoWanStream/internal/probe"
)

func needFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg tidak ada, tes probe asli dilewati")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe tidak ada, tes probe asli dilewati")
	}
}

func gen(t *testing.T, name string, args ...string) string {
	t.Helper()
	needFFmpeg(t)
	path := filepath.Join(t.TempDir(), name)
	full := append([]string{"-v", "error", "-y"}, args...)
	full = append(full, path)
	cmd := exec.Command("ffmpeg", full...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
	}
	return path
}

func TestProbeVideoH264AACKeyframe2Detik(t *testing.T) {
	path := gen(t, "v.mp4",
		"-f", "lavfi", "-i", "testsrc=duration=5:size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=5",
		"-c:v", "libx264", "-g", "50", "-keyint_min", "50", "-sc_threshold", "0",
		"-c:a", "aac", "-shortest")
	info, err := probe.Probe(context.Background(), path)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if info.Kind != "video" || info.VideoCodec != "h264" || info.AudioCodec != "aac" {
		t.Errorf("info = %+v, mau video h264+aac", info)
	}
	if info.Width != 320 || info.Height != 240 {
		t.Errorf("resolusi %dx%d, mau 320x240", info.Width, info.Height)
	}
	if info.DurationSeconds < 4.5 || info.DurationSeconds > 5.5 {
		t.Errorf("durasi %v, mau ~5", info.DurationSeconds)
	}
	if !info.HasGOP || info.GOPSeconds < 1.9 || info.GOPSeconds > 2.1 {
		t.Errorf("GOP %v (has=%v), mau ~2 detik terukur dari paket", info.GOPSeconds, info.HasGOP)
	}
	if info.FPS < 24 || info.FPS > 26 {
		t.Errorf("fps %v, mau ~25", info.FPS)
	}
}

func TestProbeVideoGOPPanjangTerukur(t *testing.T) {
	path := gen(t, "gop.mp4",
		"-f", "lavfi", "-i", "testsrc=duration=10:size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=10",
		"-c:v", "libx264", "-g", "250", "-keyint_min", "250", "-sc_threshold", "0",
		"-c:a", "aac", "-shortest")
	info, err := probe.Probe(context.Background(), path)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if info.GOPSeconds < 9 {
		t.Errorf("GOP %v, mau >=9 (keyframe hanya di awal)", info.GOPSeconds)
	}
}

func TestProbeVideoTanpaAudioDanAudioDanGambar(t *testing.T) {
	video := gen(t, "bisu.mp4",
		"-f", "lavfi", "-i", "testsrc=duration=3:size=320x240:rate=25",
		"-c:v", "libx264", "-g", "50", "-an")
	info, err := probe.Probe(context.Background(), video)
	if err != nil {
		t.Fatalf("Probe video bisu: %v", err)
	}
	if info.Kind != "video" || info.AudioCodec != "" {
		t.Errorf("video bisu: %+v", info)
	}

	audio := gen(t, "a.mp3",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-c:a", "libmp3lame")
	info, err = probe.Probe(context.Background(), audio)
	if err != nil {
		t.Fatalf("Probe audio: %v", err)
	}
	if info.Kind != "audio" || info.AudioCodec != "mp3" || info.DurationSeconds < 1.5 {
		t.Errorf("audio: %+v", info)
	}

	img := gen(t, "i.jpg", "-f", "lavfi", "-i", "color=c=red:s=320x240", "-frames:v", "1")
	info, err = probe.Probe(context.Background(), img)
	if err != nil {
		t.Fatalf("Probe gambar: %v", err)
	}
	if info.Kind != "gambar" || info.Width != 320 || info.Height != 240 {
		t.Errorf("gambar: %+v", info)
	}
}

func TestProbeFilePalsuDitolak(t *testing.T) {
	needFFmpeg(t)
	path := filepath.Join(t.TempDir(), "palsu.mp4")
	if err := os.WriteFile(path, []byte("ini bukan video, cuma teks sampah"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := probe.Probe(context.Background(), path)
	if !errors.Is(err, probe.ErrNotMedia) {
		t.Errorf("Probe file palsu err = %v, mau ErrNotMedia", err)
	}
}

func TestThumbnailVideo(t *testing.T) {
	path := gen(t, "v.mp4",
		"-f", "lavfi", "-i", "testsrc=duration=3:size=320x240:rate=25",
		"-c:v", "libx264", "-an")
	dst := filepath.Join(t.TempDir(), "thumb.jpg")
	if err := probe.Thumbnail(context.Background(), path, dst, 1); err != nil {
		t.Fatalf("Thumbnail: %v", err)
	}
	st, err := os.Stat(dst)
	if err != nil || st.Size() == 0 {
		t.Errorf("thumbnail tidak ada/kosong: %v", err)
	}
	info, err := probe.Probe(context.Background(), dst)
	if err != nil || info.Kind != "gambar" || info.Width != 320 {
		t.Errorf("thumbnail terprobe: %+v err=%v", info, err)
	}
}

func TestProbeAudioDenganSampulBukanVideo(t *testing.T) {
	needFFmpeg(t)
	dir := t.TempDir()
	cover := filepath.Join(dir, "cover.jpg")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi",
		"-i", "color=c=red:s=64x64", "-frames:v", "1", cover)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg cover: %v %s", err, out)
	}
	path := filepath.Join(dir, "lagu.mp3")
	cmd = exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-i", cover, "-map", "0:a", "-map", "1:v",
		"-c:a", "libmp3lame", "-c:v", "mjpeg",
		"-disposition:v", "attached_pic", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg mp3+sampul: %v %s", err, out)
	}
	info, err := probe.Probe(context.Background(), path)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if info.Kind != "audio" {
		t.Errorf("mp3 bersampul terdeteksi %q, mau audio: %+v", info.Kind, info)
	}
}

// Mayor reviewer Task 4: PTS ber-offset (TS output_ts_offset) tidak
// boleh menggelembungkan GOP; ekor file dihitung dari start_time.
func TestProbeGOPPTSOffsetTS(t *testing.T) {
	path := gen(t, "offset.ts",
		"-f", "lavfi", "-i", "testsrc=duration=10:size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=10",
		"-c:v", "libx264", "-g", "50", "-keyint_min", "50", "-sc_threshold", "0",
		"-c:a", "aac", "-shortest", "-output_ts_offset", "10")
	info, err := probe.Probe(context.Background(), path)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if info.GOPSeconds < 1.9 || info.GOPSeconds > 2.1 {
		t.Errorf("GOP TS offset %v, mau ~2 (keyframe tiap 2 detik)", info.GOPSeconds)
	}
	if info.FirstKeyframe < 0 || info.FirstKeyframe > 0.5 {
		t.Errorf("keyframe pertama ternormalisasi %v, mau ~0", info.FirstKeyframe)
	}
}

func TestProbeGOPEkorTS(t *testing.T) {
	// Keyframe hanya di awal, durasi 3,4 detik: GOP ekor 3,4 detik.
	// start_time TS ~1,46 tidak boleh memangkasnya jadi ~1,9.
	path := gen(t, "ekor.ts",
		"-f", "lavfi", "-i", "testsrc=duration=3.4:size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=3.4",
		"-c:v", "libx264", "-g", "250", "-keyint_min", "250", "-sc_threshold", "0",
		"-c:a", "aac", "-shortest")
	info, err := probe.Probe(context.Background(), path)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if info.GOPSeconds < 3.2 || info.GOPSeconds > 3.6 {
		t.Errorf("GOP ekor TS %v, mau ~3,4", info.GOPSeconds)
	}
}
