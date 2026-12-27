-- Koreksi klasifikasi platform tujuan untuk database yang
-- migrasi 0008 versi awalnya sudah jalan: pencocokan teks bebas
-- di URL salah melabeli host jahat (notyoutube.com,
-- youtube.com.evil), teks platform di path, dan URL platform
-- non-preset (server cadangan) sebagai preset. Label preset
-- berbahaya karena rename tujuan bisa menimpa URL lama dengan
-- URL preset diam-diam.
--
-- Koreksi aman: hanya label platform yang diubah, URL dan stream
-- key tidak disentuh. Tujuan preset sah (URL persis preset)
-- tetap preset; selain itu yang berlabel preset diturunkan jadi
-- 'custom' dan URL-nya tetap terpakai apa adanya. Snapshot
-- platform riwayat lama dibiarkan: itu catatan saat run terjadi.

UPDATE destinations SET platform = 'custom'
    WHERE platform = 'youtube'
      AND lower(rtmp_url) <> 'rtmp://a.rtmp.youtube.com/live2';
UPDATE destinations SET platform = 'custom'
    WHERE platform = 'facebook'
      AND lower(rtmp_url) <> 'rtmps://live-api-s.facebook.com:443/rtmp/';
