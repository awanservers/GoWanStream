package destinations

import "testing"

// Platform preset fase streaming: URL YouTube/Facebook dipaksa
// preset server, Custom bebas, FindOrCreate tidak menumpuk baris
// tujuan untuk platform+URL+key yang sama, key hanya masked.
func TestPlatformPresetDanFindOrCreate(t *testing.T) {
	store, _, _ := newTestStore(t, "secret-tes-platform")
	yt, err := store.CreateWithPlatform("YT", PlatformYouTube,
		"rtmp://jahat.example/live", "key-yt-9876")
	if err != nil {
		t.Fatal(err)
	}
	if yt.RTMPURL != PresetURL(PlatformYouTube) || yt.Platform != PlatformYouTube {
		t.Errorf("youtube = %q/%q", yt.Platform, yt.RTMPURL)
	}
	if yt.KeyMasked != "••••9876" {
		t.Errorf("key masked = %q", yt.KeyMasked)
	}
	lagi, err := store.FindOrCreate("YT Lagi", PlatformYouTube,
		"rtmp://abaikan.example/live", "key-yt-9876")
	if err != nil {
		t.Fatal(err)
	}
	if lagi.ID != yt.ID {
		t.Errorf("FindOrCreate dobel: %d != %d", lagi.ID, yt.ID)
	}
	fb, err := store.FindOrCreate("FB", PlatformFacebook, "", "key-fb-1234")
	if err != nil {
		t.Fatal(err)
	}
	if fb.RTMPURL != PresetURL(PlatformFacebook) {
		t.Errorf("facebook URL = %q", fb.RTMPURL)
	}
	custom, err := store.FindOrCreate("Sendiri", PlatformCustom,
		"rtmp://127.0.0.1:1935/live", "key-custom-5555")
	if err != nil {
		t.Fatal(err)
	}
	if custom.Platform != PlatformCustom ||
		custom.RTMPURL != "rtmp://127.0.0.1:1935/live" {
		t.Errorf("custom = %q/%q", custom.Platform, custom.RTMPURL)
	}
	if _, err := store.CreateWithPlatform("Aneh", "twitch",
		"rtmp://live.twitch.tv/app", "key-x-0000"); err == nil {
		t.Fatal("platform tidak dikenal harus ditolak")
	}
	// Tujuan lama jalur Create menurunkan platform dari URL.
	lama, err := store.Create("Lama YT", "rtmp://a.rtmp.youtube.com/live2",
		"key-lama-7777")
	if err != nil {
		t.Fatal(err)
	}
	if lama.Platform != PlatformYouTube {
		t.Errorf("platform tujuan lama = %q", lama.Platform)
	}
}
