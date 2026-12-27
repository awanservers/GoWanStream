-- Fase Playlist paritas panel acuan: Koleksi 4 jenis (video, muxing,
-- judul, thumbnail) di dalam Aset.
--
-- playlists.kind: playlist lama semuanya 'video' (default), data dan
-- itemnya tetap terbaca apa adanya. order_mode/loop lama dipertahankan
-- sebagai kolom warisan; mode putar kini milik stream/jadwal
-- (streams.play_mode / schedules.play_mode) dan nilai lama dimigrasikan
-- ke streams di bawah.
--
-- playlist_items.side: sisi item di dalam koleksi. Video Playlist dan
-- sisi video Muxing = 'video', sisi audio Muxing = 'audio', item
-- Thumbnail Playlist = 'gambar'. Posisi rapat per (playlist, side).
-- Tabel dibangun ulang karena UNIQUE lama (playlist_id, position)
-- tidak bisa diubah di tempat.
--
-- title_items: isi Judul Playlist (bukan aset, jadi tabel sendiri).
--
-- streams.play_mode: 'loop-urut' | 'loop-acak' | 'tanpa-loop'.
-- Migrasi nilai lama: sumber playlist mengikuti order_mode+loop
-- playlist-nya, sumber aset tunggal mengikuti streams.loop.
-- schedules.play_mode: '' = ikut stream, selain itu menimpa mode
-- stream untuk run jadwal itu. Jadwal lama '' sehingga perilakunya
-- tidak berubah.
-- schedules.title_playlist_id / thumbnail_playlist_id: grup judul /
-- thumbnail yang dipakai jadwal (rotasi YouTube API fase berikutnya;
-- sekarang pilihan + guard hapus DIGUNAKAN). ON DELETE RESTRICT:
-- grup yang dipakai jadwal tidak bisa dihapus di level DB juga.

ALTER TABLE playlists ADD COLUMN kind TEXT NOT NULL DEFAULT 'video'
    CHECK (kind IN ('video', 'muxing', 'judul', 'thumbnail'));
CREATE INDEX idx_playlists_kind ON playlists (kind);

CREATE TABLE playlist_items_new (
    id          INTEGER PRIMARY KEY,
    playlist_id INTEGER NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
    asset_id    INTEGER NOT NULL REFERENCES assets (id) ON DELETE RESTRICT,
    side        TEXT NOT NULL DEFAULT 'video'
                CHECK (side IN ('video', 'audio', 'gambar')),
    position    INTEGER NOT NULL CHECK (position >= 1),
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE (playlist_id, side, position)
);
INSERT INTO playlist_items_new (id, playlist_id, asset_id, side, position, created_at)
SELECT id, playlist_id, asset_id, 'video', position, created_at
FROM playlist_items;
DROP TABLE playlist_items;
ALTER TABLE playlist_items_new RENAME TO playlist_items;
CREATE INDEX idx_playlist_items_asset ON playlist_items (asset_id);

CREATE TABLE title_items (
    id          INTEGER PRIMARY KEY,
    playlist_id INTEGER NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
    position    INTEGER NOT NULL CHECK (position >= 1),
    title       TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    tags        TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE (playlist_id, position)
);

ALTER TABLE streams ADD COLUMN play_mode TEXT NOT NULL DEFAULT 'loop-urut'
    CHECK (play_mode IN ('loop-urut', 'loop-acak', 'tanpa-loop'));
UPDATE streams SET play_mode = CASE
    WHEN playlist_id IS NOT NULL THEN (
        SELECT CASE
            WHEN p.loop = 0 THEN 'tanpa-loop'
            WHEN p.order_mode = 'acak' THEN 'loop-acak'
            ELSE 'loop-urut' END
        FROM playlists p WHERE p.id = streams.playlist_id)
    WHEN loop = 0 THEN 'tanpa-loop'
    ELSE 'loop-urut' END;

ALTER TABLE schedules ADD COLUMN play_mode TEXT NOT NULL DEFAULT ''
    CHECK (play_mode IN ('', 'loop-urut', 'loop-acak', 'tanpa-loop'));
ALTER TABLE schedules ADD COLUMN title_playlist_id INTEGER
    REFERENCES playlists (id) ON DELETE RESTRICT;
ALTER TABLE schedules ADD COLUMN thumbnail_playlist_id INTEGER
    REFERENCES playlists (id) ON DELETE RESTRICT;
