package engine

import (
	"context"
	"errors"
)

// Integrasi YouTube API (fase streaming tahap 2). Engine tidak
// mengenal HTTP Google: paket youtube memasang YouTubePreparer lewat
// Manager.SetYouTubePreparer. Tanpa preparer, sesi API gagal tercatat
// jujur di riwayat, bukan diam-diam jalan pakai key manual.

// ErrRunFailedRecorded start gagal SEBELUM ffmpeg jalan dan run
// gagalnya sudah tercatat di riwayat oleh supervisor (persiapan
// YouTube API: kuota habis, token kedaluwarsa, channel belum
// eligible, dst). Pemanggil (scheduler) tidak boleh mencatat run
// dilewati kedua untuk kegagalan yang sama; pesan sesudah sentinel
// ini siap tampil ke user dan tidak memuat stream key.
var ErrRunFailedRecorded = errors.New("run gagal tercatat")

// YouTubeRunRequest konfigurasi siaran YouTube otomatis satu run,
// dibekukan loadConfig dari streams.yt_* (+ timpa grup jadwal).
// Grup judul/thumbnail dirujuk id; rotasi + klaim indeksnya urusan
// preparer, karena judul final harus diketahui sebelum broadcast
// dibuat.
type YouTubeRunRequest struct {
	StreamID            int64
	StreamName          string
	ChannelDBID         int64 // baris youtube_channels
	ChannelID           string
	ChannelName         string
	Title               string
	Description         string
	CategoryID          string
	Privacy             string
	Tags                string
	ThumbnailAssetID    int64
	TitlePlaylistID     int64
	ThumbnailPlaylistID int64
	AIDisclosure        string // "" | ya | tidak
	MadeForKids         *bool
	AdsEnabled          bool
	AdsIntervalMinutes  int
	// OnBroadcastCreated dipanggil preparer segera sesudah
	// liveBroadcasts.insert berhasil, sebelum langkah persiapan
	// lain: engine mencatat video id ke run saat itu juga supaya
	// broadcast yatim (stop/shutdown/crash di tengah persiapan)
	// ditemukan cleanup boot. Boleh nil.
	OnBroadcastCreated func(videoID, channelName string)
	// OnBroadcastRemoved dipanggil preparer sesudah broadcast yang
	// baru dibuat berhasil dihapus cleanup persiapan gagal: engine
	// membersihkan tautan video run yang sudah basi. Boleh nil.
	OnBroadcastRemoved func()
}

// YouTubeSession broadcast yang sudah dibuat + di-bind preparer.
// StreamKey hanya hidup di memori run ini; engine memakainya untuk
// URL ffmpeg + redaksi log, tidak pernah menampilkannya.
type YouTubeSession interface {
	VideoID() string
	ChannelName() string
	RTMPURL() string
	StreamKey() string
	// GoLive menunggu media diterima YouTube lalu transition live.
	// Dipanggil asinkron sesudah frame pertama mengalir; ctx batal
	// saat run ditutup.
	GoLive(ctx context.Context) error
	// Complete transition complete broadcast. Idempoten: panggilan
	// kedua tidak error dan tidak memanggil API lagi.
	Complete(ctx context.Context) error
}

// YouTubePreparer membuat broadcast+stream YouTube untuk satu run.
// Error dikembalikan apa adanya sebagai alasan run gagal: pesannya
// wajib jujur (kuota, token, eligibility) dan bebas stream key.
type YouTubePreparer interface {
	PrepareYouTube(ctx context.Context, req YouTubeRunRequest) (YouTubeSession, error)
}

// SetYouTubePreparer memasang preparer YouTube API (dipanggil sekali
// saat wiring server, sebelum stream pertama start).
func (m *Manager) SetYouTubePreparer(p YouTubePreparer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.youtube = p
}

func (m *Manager) youTubePreparer() YouTubePreparer {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.youtube
}
