package streams_test

import (
	"strings"
	"testing"

	"github.com/awanservers/GoWanStream/internal/streams"
)

func (h *harness) ytFixture(t *testing.T) (streamID, channelID int64) {
	t.Helper()
	vid := h.asset(t, "video", "ambient.mp4", "selesai", "ready", "", 30)
	dest := h.dest(t, "YouTube")
	stream, err := h.store.Create("Sesi API", vid, 0, dest, true)
	if err != nil {
		t.Fatal(err)
	}
	res, err := h.db.Exec(`INSERT INTO youtube_channels
		(channel_id, title, refresh_token_encrypted, status)
		VALUES ('UCx', 'Channel X', 'enc', 'terhubung')`)
	if err != nil {
		t.Fatal(err)
	}
	channelID, _ = res.LastInsertId()
	return stream.ID, channelID
}

func (h *harness) makeGroup(t *testing.T, name, kind string) int64 {
	t.Helper()
	res, err := h.db.Exec(`INSERT INTO playlists (name, kind) VALUES (?, ?)`,
		name, kind)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// M7: item grup judul >100 / mengandung <> dan thumbnail tidak
// layak ditolak saat simpan konfigurasi sesi, menyebut itemnya.
func TestSimpanConfigGrupItemTidakLayakDitolak(t *testing.T) {
	h := newHarness(t)
	streamID, channelID := h.ytFixture(t)
	titleGroup := h.makeGroup(t, "Judul", "judul")
	if _, err := h.db.Exec(`INSERT INTO title_items
		(playlist_id, position, title) VALUES (?, 1, 'Bagus'), (?, 2, ?)`,
		titleGroup, titleGroup, strings.Repeat("y", 101)); err != nil {
		t.Fatal(err)
	}
	cfg := streams.YouTubeConfig{
		Enabled: true, ChannelID: channelID, TitlePlaylistID: titleGroup,
	}
	err := h.store.SetYouTubeConfig(streamID, cfg)
	if err == nil || !strings.Contains(err.Error(), "ke-2") ||
		!strings.Contains(err.Error(), "100 karakter") {
		t.Errorf("judul grup >100 err = %v, mau ditolak menyebut item", err)
	}
	if _, err := h.db.Exec(`UPDATE title_items SET title = 'Judul <X>'
		WHERE playlist_id = ? AND position = 2`, titleGroup); err != nil {
		t.Fatal(err)
	}
	err = h.store.SetYouTubeConfig(streamID, cfg)
	if err == nil || !strings.Contains(err.Error(), "< atau >") {
		t.Errorf("judul grup <> err = %v, mau ditolak", err)
	}
	if _, err := h.db.Exec(`UPDATE title_items SET title = 'Bagus 2'
		WHERE playlist_id = ? AND position = 2`, titleGroup); err != nil {
		t.Fatal(err)
	}
	thumbGroup := h.makeGroup(t, "Thumb", "thumbnail")
	res, err := h.db.Exec(`INSERT INTO assets (kind, name, path, size_bytes)
		VALUES ('gambar', 't.tiff', 'assets/gambar/t.tiff', 100)`)
	if err != nil {
		t.Fatal(err)
	}
	imgID, _ := res.LastInsertId()
	if _, err := h.db.Exec(`INSERT INTO playlist_items
		(playlist_id, asset_id, side, position) VALUES (?, ?, 'gambar', 1)`,
		thumbGroup, imgID); err != nil {
		t.Fatal(err)
	}
	cfg.ThumbnailPlaylistID = thumbGroup
	err = h.store.SetYouTubeConfig(streamID, cfg)
	if err == nil || !strings.Contains(err.Error(), "t.tiff") {
		t.Errorf("thumbnail grup tiff err = %v, mau ditolak menyebut file", err)
	}
	// Thumbnail tunggal tidak layak juga ditolak saat simpan.
	cfg.ThumbnailPlaylistID = 0
	cfg.ThumbnailAssetID = imgID
	err = h.store.SetYouTubeConfig(streamID, cfg)
	if err == nil || !strings.Contains(err.Error(), "t.tiff") {
		t.Errorf("thumbnail tunggal tiff err = %v, mau ditolak menyebut file", err)
	}
}

// Minor: interval iklan tidak reset saat field tidak terkirim (0).
func TestIntervalIklanTidakReset(t *testing.T) {
	h := newHarness(t)
	streamID, channelID := h.ytFixture(t)
	cfg := streams.YouTubeConfig{
		Enabled: true, ChannelID: channelID, Title: "Judul",
		AdsEnabled: true, AdsIntervalMinutes: 30,
	}
	if err := h.store.SetYouTubeConfig(streamID, cfg); err != nil {
		t.Fatal(err)
	}
	cfg.AdsIntervalMinutes = 0 // field tidak terkirim di form lain
	if err := h.store.SetYouTubeConfig(streamID, cfg); err != nil {
		t.Fatal(err)
	}
	st, err := h.store.Get(streamID)
	if err != nil {
		t.Fatal(err)
	}
	if st.YouTube.AdsIntervalMinutes != 30 {
		t.Errorf("interval iklan = %d, mau tetap 30 (tidak reset)",
			st.YouTube.AdsIntervalMinutes)
	}
}
