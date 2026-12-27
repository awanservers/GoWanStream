-- Fase Streaming tahap 1 paritas panel acuan (tanpa YouTube API).
--
-- destinations.platform: preset platform tujuan (youtube/facebook/
-- custom). Tujuan lama diturunkan dari host URL-nya; yang tidak
-- dikenal jadi 'custom' dan URL/key lamanya tidak diubah sama
-- sekali, jadi tujuan lama tetap terbaca dan terpakai apa adanya.
--
-- live_folders: folder sesi live. Satu folder bisa menampung sesi
-- (streams), jadwal (schedules), dan riwayat (runs); ketiganya
-- folder_id ON DELETE RESTRICT supaya folder berisi tidak bisa
-- dihapus di level DB juga (guard pesan jelas di aplikasi).
--
-- stream_videos: sumber Manual Video multi-video berurutan untuk
-- satu stream. Invariant: baris stream_videos ada = sumber manual
-- (urutan position), dan streams.asset_id tetap terisi video
-- pertama demi CHECK sumber lama (asset XOR playlist) dan guard
-- hapus aset. Engine membaca stream_videos lebih dulu.
--
-- streams.stop_at/stop_run_id: waktu stop yang diubah user untuk
-- run yang sedang berjalan (Ubah Stop). stop_run_id mengikatnya ke
-- run persis itu: restart/start baru membersihkannya, jadi waktu
-- stop lama tidak membunuh run baru.
--
-- runs.platform/play_mode/source_label: snapshot badge kartu
-- riwayat saat run dibuat (stream bisa diedit/dihapus sesudahnya).
-- Run lama diisi dari konfigurasi stream-nya sekarang bila masih
-- ada; yang stream-nya sudah terhapus dibiarkan kosong.

ALTER TABLE destinations ADD COLUMN platform TEXT NOT NULL DEFAULT 'custom'
    CHECK (platform IN ('youtube', 'facebook', 'custom'));
-- Ketat: hanya URL persis preset yang jadi preset. Host yang
-- sekadar mengandung teks platform, teks platform di path, dan
-- URL platform non-preset (server cadangan) tetap 'custom'
-- supaya URL lamanya tidak ditimpa preset saat rename.
UPDATE destinations SET platform = 'youtube'
    WHERE lower(rtmp_url) = 'rtmp://a.rtmp.youtube.com/live2';
UPDATE destinations SET platform = 'facebook'
    WHERE lower(rtmp_url) = 'rtmps://live-api-s.facebook.com:443/rtmp/';

CREATE TABLE live_folders (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE (name)
);

ALTER TABLE streams ADD COLUMN folder_id INTEGER
    REFERENCES live_folders (id) ON DELETE RESTRICT;
ALTER TABLE streams ADD COLUMN stop_at TEXT;
ALTER TABLE streams ADD COLUMN stop_run_id INTEGER;

ALTER TABLE schedules ADD COLUMN folder_id INTEGER
    REFERENCES live_folders (id) ON DELETE RESTRICT;

ALTER TABLE runs ADD COLUMN folder_id INTEGER
    REFERENCES live_folders (id) ON DELETE RESTRICT;
ALTER TABLE runs ADD COLUMN platform TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN play_mode TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN source_label TEXT NOT NULL DEFAULT '';
UPDATE runs SET
    platform = COALESCE((SELECT d.platform FROM streams s
        JOIN destinations d ON d.id = s.destination_id
        WHERE s.id = runs.stream_id), ''),
    play_mode = COALESCE((SELECT s.play_mode FROM streams s
        WHERE s.id = runs.stream_id), '');

CREATE TABLE stream_videos (
    stream_id INTEGER NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
    asset_id  INTEGER NOT NULL REFERENCES assets (id) ON DELETE RESTRICT,
    position  INTEGER NOT NULL CHECK (position >= 1),
    PRIMARY KEY (stream_id, position)
);
CREATE INDEX idx_stream_videos_asset ON stream_videos (asset_id);
CREATE INDEX idx_streams_folder ON streams (folder_id);
CREATE INDEX idx_schedules_folder ON schedules (folder_id);
CREATE INDEX idx_runs_folder ON runs (folder_id);
