// Package probe memeriksa isi file media dengan ffprobe/ffmpeg
// eksternal (desain §3: binary tidak membundel ffmpeg).
//
// Validasi isi sungguhan, bukan ekstensi: file sampah berekstensi
// .mp4 ditolak ErrNotMedia. Jenis ditentukan dari trek isinya:
// trek video sungguhan = video, trek audio saja = audio (sampul album
// attached_pic tidak dihitung video), format gambar = gambar.
//
// GOP/keyframe interval diukur dari paket video (ffprobe
// -show_packets, flag K), bukan ditebak dari metadata: jarak terbesar
// antar keyframe berurutan, termasuk jarak keyframe terakhir ke akhir
// file (keyframe yang hilang di ekor berarti intervalnya memang
// lebih panjang dari itu).
package probe

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// ErrNotMedia isi file bukan media yang bisa dibaca (sampah, rusak,
// atau tanpa trek audio/video/gambar).
var ErrNotMedia = errors.New("isi file bukan media yang valid")

// MediaInfo hasil probe satu file.
type MediaInfo struct {
	Kind            string // "video" | "audio" | "gambar"
	Format          string
	DurationSeconds float64
	VideoCodec      string
	AudioCodec      string
	Width           int
	Height          int
	FPS             float64
	Bitrate         int64
	// GOPSeconds jarak keyframe terbesar terukur (video saja),
	// ternormalisasi terhadap start_time kontainer: PTS TS yang
	// ber-offset (mis. mulai di 11,4 detik) tidak menggelembungkan
	// jarak keyframe pertama maupun memangkas ekor file.
	GOPSeconds    float64
	HasGOP        bool
	FirstKeyframe float64 // relatif terhadap awal file (start_time)
	// StartTime PTS awal kontainer (TS biasanya ~1,46, bukan 0).
	StartTime float64
}

const (
	probeInfoTimeout = 60 * time.Second
	// Scan paket membaca seluruh file (demux saja, tanpa decode);
	// file 10 GiB di disk lambat bisa lama, beri ruang besar.
	probePacketsTimeout = 15 * time.Minute
	thumbnailTimeout    = 60 * time.Second
)

type ffprobeStream struct {
	CodecType   string `json:"codec_type"`
	CodecName   string `json:"codec_name"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	AvgFPS      string `json:"avg_frame_rate"`
	RFrameRate  string `json:"r_frame_rate"`
	Duration    string `json:"duration"`
	StartTime   string `json:"start_time"`
	Disposition struct {
		AttachedPic int `json:"attached_pic"`
	} `json:"disposition"`
}

type ffprobeOutput struct {
	Streams []ffprobeStream `json:"streams"`
	Format  struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
		BitRate    string `json:"bit_rate"`
		StartTime  string `json:"start_time"`
	} `json:"format"`
}

// format gambar satu frame (ffprobe melaporkan treknya sebagai video).
func isImageFormat(format string) bool {
	for _, f := range strings.Split(format, ",") {
		switch strings.TrimSpace(f) {
		case "image2", "gif", "webp":
			return true
		}
		if strings.HasSuffix(f, "_pipe") { // jpeg_pipe, png_pipe, bmp_pipe, ...
			return true
		}
	}
	return false
}

// Probe memeriksa file di path. Error ErrNotMedia bila isinya bukan
// media valid; error lain (ffprobe tidak ada, timeout) dibedakan
// supaya pesan ke user jujur soal penyebabnya.
func Probe(ctx context.Context, path string) (MediaInfo, error) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return MediaInfo{}, fmt.Errorf("ffprobe tidak ditemukan di PATH; pasang ffmpeg di server: %w", err)
	}
	infoCtx, cancel := context.WithTimeout(ctx, probeInfoTimeout)
	defer cancel()
	cmd := exec.CommandContext(infoCtx, "ffprobe",
		"-v", "error",
		"-show_entries", "stream=codec_type,codec_name,width,height,avg_frame_rate,r_frame_rate,duration,start_time:stream_disposition=attached_pic:format=format_name,duration,bit_rate,start_time",
		"-of", "json", path)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if infoCtx.Err() != nil {
			return MediaInfo{}, fmt.Errorf("ffprobe timeout memeriksa file: %w", infoCtx.Err())
		}
		return MediaInfo{}, fmt.Errorf("%w: ffprobe tidak bisa membaca file ini", ErrNotMedia)
	}
	var out ffprobeOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return MediaInfo{}, fmt.Errorf("hasil ffprobe tidak terbaca: %w", err)
	}

	info := MediaInfo{Format: out.Format.FormatName}
	info.StartTime, _ = strconv.ParseFloat(out.Format.StartTime, 64)
	info.DurationSeconds, _ = strconv.ParseFloat(out.Format.Duration, 64)
	info.Bitrate, _ = strconv.ParseInt(out.Format.BitRate, 10, 64)

	var video, audio *ffprobeStream
	for i := range out.Streams {
		s := &out.Streams[i]
		switch s.CodecType {
		case "video":
			if s.Disposition.AttachedPic == 1 {
				continue // sampul album, bukan trek video
			}
			if video == nil {
				video = s
			}
		case "audio":
			if audio == nil {
				audio = s
			}
		}
	}
	if audio != nil {
		info.AudioCodec = audio.CodecName
	}
	switch {
	case video != nil && isImageFormat(info.Format) && audio == nil:
		info.Kind = "gambar"
		info.VideoCodec = video.CodecName
		info.Width, info.Height = video.Width, video.Height
		info.DurationSeconds = 0
	case video != nil:
		info.Kind = "video"
		info.VideoCodec = video.CodecName
		info.Width, info.Height = video.Width, video.Height
		info.FPS = parseRate(video.AvgFPS)
		if info.FPS == 0 {
			info.FPS = parseRate(video.RFrameRate)
		}
		if info.DurationSeconds == 0 {
			info.DurationSeconds, _ = strconv.ParseFloat(video.Duration, 64)
		}
		if info.DurationSeconds <= 0 {
			return MediaInfo{}, fmt.Errorf("%w: durasi video tidak terbaca", ErrNotMedia)
		}
		start := info.StartTime
		if start == 0 {
			// Format tanpa start_time: pakai trek video.
			start, _ = strconv.ParseFloat(video.StartTime, 64)
			info.StartTime = start
		}
		gop, first, err := measureGOP(ctx, path, info.DurationSeconds, start)
		if err != nil {
			return MediaInfo{}, err
		}
		info.GOPSeconds, info.FirstKeyframe, info.HasGOP = gop, first, true
	case audio != nil:
		info.Kind = "audio"
		if info.DurationSeconds == 0 {
			info.DurationSeconds, _ = strconv.ParseFloat(audio.Duration, 64)
		}
		if info.DurationSeconds <= 0 {
			return MediaInfo{}, fmt.Errorf("%w: durasi audio tidak terbaca", ErrNotMedia)
		}
	default:
		return MediaInfo{}, fmt.Errorf("%w: tidak ada trek video, audio, atau gambar", ErrNotMedia)
	}
	return info, nil
}

func parseRate(s string) float64 {
	num, den, ok := strings.Cut(s, "/")
	if !ok {
		v, _ := strconv.ParseFloat(s, 64)
		return v
	}
	n, err1 := strconv.ParseFloat(num, 64)
	d, err2 := strconv.ParseFloat(den, 64)
	if err1 != nil || err2 != nil || d == 0 {
		return 0
	}
	return n / d
}

// measureGOP mengukur jarak keyframe terbesar dari paket trek video
// pertama. PTS paket dinormalisasi terhadap startTime kontainer:
// jarak awal = keyframe pertama - startTime, jarak ekor = duration -
// (keyframe terakhir - startTime). Tanpa normalisasi, TS ber-offset
// PTS besar terukur GOP raksasa palsu dan ekor TS normal terukur
// lebih pendek dari aslinya sebesar start_time. Output csv di-stream
// baris per baris supaya file panjang tidak menumpuk di memori.
func measureGOP(ctx context.Context, path string, duration, startTime float64) (gop, first float64, err error) {
	ctx, cancel := context.WithTimeout(ctx, probePacketsTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffprobe",
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "packet=pts_time,flags",
		"-of", "csv=p=0", path)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, 0, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return 0, 0, fmt.Errorf("jalankan ffprobe paket: %w", err)
	}
	var keyframes []float64
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		ptsStr, flags, ok := strings.Cut(scanner.Text(), ",")
		if !ok || !strings.Contains(flags, "K") {
			continue
		}
		pts, perr := strconv.ParseFloat(strings.TrimSpace(ptsStr), 64)
		if perr != nil {
			continue
		}
		keyframes = append(keyframes, pts)
	}
	scanErr := scanner.Err()
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return 0, 0, fmt.Errorf("ffprobe timeout mengukur keyframe: %w", ctx.Err())
		}
		return 0, 0, fmt.Errorf("%w: paket video tidak terbaca", ErrNotMedia)
	}
	if scanErr != nil {
		return 0, 0, fmt.Errorf("baca paket ffprobe: %w", scanErr)
	}
	if len(keyframes) == 0 {
		return 0, 0, fmt.Errorf("%w: tidak ada keyframe video", ErrNotMedia)
	}
	first = keyframes[0] - startTime
	if first < 0 {
		first = 0
	}
	gop = first // jarak dari awal file ke keyframe pertama
	for i := 1; i < len(keyframes); i++ {
		if gap := keyframes[i] - keyframes[i-1]; gap > gop {
			gop = gap
		}
	}
	if tail := duration - (keyframes[len(keyframes)-1] - startTime); tail > gop {
		gop = tail
	}
	return gop, first, nil
}

// Thumbnail mengekstrak satu frame video di atSeconds menjadi JPEG
// lebar 320 (tinggi mengikuti rasio) di dst.
func Thumbnail(ctx context.Context, src, dst string, atSeconds float64) error {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return fmt.Errorf("ffmpeg tidak ditemukan di PATH; pasang ffmpeg di server: %w", err)
	}
	if atSeconds < 0 {
		atSeconds = 0
	}
	ctx, cancel := context.WithTimeout(ctx, thumbnailTimeout)
	defer cancel()
	// -ss sesudah -i (output seek): decode dari awal sampai titik
	// thumbnail (maks ~1 detik), jadi file GOP panjang/TS ber-offset
	// yang input-seek-nya tidak menemukan keyframe tetap dapat
	// thumbnail.
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-v", "error", "-y",
		"-i", src,
		"-ss", strconv.FormatFloat(atSeconds, 'f', 3, 64),
		"-frames:v", "1",
		// format=yuvj420p: sumber limited-range (TS) ditolak encoder
		// mjpeg tanpa konversi full-range ini.
		"-vf", "scale=320:-2,format=yuvj420p",
		"-q:v", "4",
		dst)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("ffmpeg timeout membuat thumbnail: %w", ctx.Err())
		}
		return fmt.Errorf("ffmpeg gagal membuat thumbnail: %s", strings.TrimSpace(stderr.String()))
	}
	return nil
}
