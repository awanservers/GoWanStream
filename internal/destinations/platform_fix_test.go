package destinations

import "testing"

// M3: klasifikasi platform tujuan lama ketat. Host jahat yang
// sekadar mengandung teks platform, teks platform di path, dan
// URL platform non-preset (mis. server cadangan b.rtmp) adalah
// Custom RTMP supaya URL lamanya tidak ditimpa preset diam-diam
// saat rename. Hanya URL persis preset yang jadi preset.
func TestPlatformForURLKetat(t *testing.T) {
	cases := []struct {
		url  string
		want string
	}{
		{"rtmp://a.rtmp.youtube.com/live2", PlatformYouTube},
		{"rtmps://live-api-s.facebook.com:443/rtmp/", PlatformFacebook},
		{"rtmp://b.rtmp.youtube.com/live2", PlatformCustom},
		{"rtmp://a.rtmp.youtube.com/live2/", PlatformCustom},
		{"rtmp://notyoutube.com/live2", PlatformCustom},
		{"rtmp://youtube.com.evil.example/live2", PlatformCustom},
		{"rtmp://evil.example/youtube.com/live2", PlatformCustom},
		{"rtmp://notfacebook.com/rtmp/", PlatformCustom},
		{"rtmp://facebook.com.evil.example/rtmp/", PlatformCustom},
		{"rtmp://evil.example/facebook.com/rtmp/", PlatformCustom},
		{"rtmps://live-api.facebook.com:443/rtmp/", PlatformCustom},
		{"rtmp://127.0.0.1:1935/live", PlatformCustom},
	}
	for _, tc := range cases {
		if got := PlatformForURL(tc.url); got != tc.want {
			t.Errorf("PlatformForURL(%q) = %q, mau %q", tc.url, got, tc.want)
		}
	}
}

// Rename tujuan non-preset tidak mengubah URL-nya; tujuan preset
// sah tetap preset sesudah rename.
func TestRenameTujuanTidakMenimpaURL(t *testing.T) {
	store, _, _ := newTestStore(t, "secret-tes-rename")
	cadangan, err := store.Create("Cadangan",
		"rtmp://b.rtmp.youtube.com/live2", "key-cadangan-1234")
	if err != nil {
		t.Fatal(err)
	}
	if cadangan.Platform != PlatformCustom {
		t.Fatalf("platform cadangan = %q, mau custom", cadangan.Platform)
	}
	if err := store.UpdateWithPlatform(cadangan.ID, "Cadangan Baru",
		PlatformCustom, cadangan.RTMPURL, ""); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(cadangan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Cadangan Baru" ||
		got.RTMPURL != "rtmp://b.rtmp.youtube.com/live2" ||
		got.Platform != PlatformCustom {
		t.Errorf("sesudah rename = %+v", got)
	}

	preset, err := store.Create("Preset",
		"rtmp://a.rtmp.youtube.com/live2", "key-preset-5678")
	if err != nil {
		t.Fatal(err)
	}
	if preset.Platform != PlatformYouTube {
		t.Fatalf("platform preset = %q, mau youtube", preset.Platform)
	}
	if err := store.UpdateWithPlatform(preset.ID, "Preset Baru",
		PlatformYouTube, preset.RTMPURL, ""); err != nil {
		t.Fatal(err)
	}
	got, err = store.Get(preset.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Platform != PlatformYouTube ||
		got.RTMPURL != PresetURL(PlatformYouTube) {
		t.Errorf("preset sesudah rename = %+v", got)
	}
}
