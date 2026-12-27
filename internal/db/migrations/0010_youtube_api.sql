-- Fase streaming tahap 2: YouTube API + rotasi judul/thumbnail.
--
-- youtube_config: satu baris (id=1) kredensial OAuth client Google
-- milik user. client_secret terenkripsi AES-256-GCM (mekanisme kunci
-- existing, AAD khusus), tidak pernah tampil utuh.
--
-- youtube_channels: channel tertaut OAuth. refresh_token terenkripsi;
-- kosong sesudah tautan diputus. status: terhubung | kedaluwarsa
-- (refresh invalid_grant: kedaluwarsa atau dicabut, API tidak
-- membedakan) | terputus (diputus dari panel). Baris dipertahankan
-- sesudah putus supaya konfigurasi sesi yang menunjuk channel ini
-- tidak rusak; tautkan lagi channel yang sama menghidupkannya.
--
-- youtube_oauth_states: state anti-CSRF callback OAuth, tersimpan
-- ter-hash, sekali pakai, terikat user sesi, kedaluwarsa 10 menit.
--
-- destinations.youtube_channel_id: tujuan placeholder per channel
-- API. Sesi API tetap punya destination_id (FK + cek tumpang tindih
-- satu tujuan scheduler + klaim satu tujuan engine bekerja apa
-- adanya), tapi URL/key efektifnya datang dari API tiap run; key
-- placeholder acak tidak pernah dipakai live dan barisnya tidak
-- tampil di daftar tujuan manual.
--
-- playlists.rotation_next_index: indeks item berikutnya rotasi grup
-- judul/thumbnail. Persisten supaya multi-slot dan restart server
-- melanjutkan urutan. Diklaim atomik saat run API disiapkan.
--
-- streams.yt_*: konfigurasi siaran YouTube otomatis milik sesi.
-- yt_enabled=0 = perilaku tahap 1 persis (platform + stream key
-- manual). Grup judul/thumbnail sesi dipakai Live Manual; jadwal
-- boleh menimpa lewat schedules.title/thumbnail_playlist_id yang
-- sudah ada sejak fase playlist. yt_ai_disclosure '' = tidak diatur
-- (field tidak dikirim), 'ya'/'tidak' = containsSyntheticMedia.
-- yt_made_for_kids NULL = tidak diatur.
--
-- runs.yt_video_id/yt_channel_name/yt_channel_id: snapshot badge +
-- tautan video riwayat. yt_channel_id menunjuk youtube_channels
-- (SET NULL bila baris channel kelak dihapus) untuk penutupan
-- broadcast basi saat boot.

CREATE TABLE youtube_config (
    id                      INTEGER PRIMARY KEY CHECK (id = 1),
    client_id               TEXT NOT NULL DEFAULT '',
    client_secret_encrypted BLOB,
    updated_at              TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE TABLE youtube_channels (
    id                      INTEGER PRIMARY KEY,
    channel_id              TEXT NOT NULL UNIQUE,
    title                   TEXT NOT NULL DEFAULT '',
    avatar_url              TEXT NOT NULL DEFAULT '',
    refresh_token_encrypted BLOB,
    status                  TEXT NOT NULL DEFAULT 'terhubung'
                            CHECK (status IN ('terhubung', 'kedaluwarsa', 'terputus')),
    status_detail           TEXT NOT NULL DEFAULT '',
    connected_at            TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    last_checked_at         TEXT,
    updated_at              TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE TABLE youtube_oauth_states (
    state_hash TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

ALTER TABLE destinations ADD COLUMN youtube_channel_id INTEGER
    REFERENCES youtube_channels (id) ON DELETE RESTRICT;
CREATE UNIQUE INDEX idx_destinations_youtube_channel
    ON destinations (youtube_channel_id) WHERE youtube_channel_id IS NOT NULL;

ALTER TABLE playlists ADD COLUMN rotation_next_index INTEGER NOT NULL DEFAULT 0
    CHECK (rotation_next_index >= 0);

ALTER TABLE streams ADD COLUMN yt_enabled INTEGER NOT NULL DEFAULT 0
    CHECK (yt_enabled IN (0, 1));
ALTER TABLE streams ADD COLUMN yt_channel_id INTEGER
    REFERENCES youtube_channels (id) ON DELETE RESTRICT;
ALTER TABLE streams ADD COLUMN yt_title TEXT NOT NULL DEFAULT '';
ALTER TABLE streams ADD COLUMN yt_description TEXT NOT NULL DEFAULT '';
ALTER TABLE streams ADD COLUMN yt_category_id TEXT NOT NULL DEFAULT '24';
ALTER TABLE streams ADD COLUMN yt_privacy TEXT NOT NULL DEFAULT 'public'
    CHECK (yt_privacy IN ('public', 'unlisted', 'private'));
ALTER TABLE streams ADD COLUMN yt_tags TEXT NOT NULL DEFAULT '';
ALTER TABLE streams ADD COLUMN yt_thumbnail_asset_id INTEGER
    REFERENCES assets (id) ON DELETE RESTRICT;
ALTER TABLE streams ADD COLUMN yt_title_playlist_id INTEGER
    REFERENCES playlists (id) ON DELETE RESTRICT;
ALTER TABLE streams ADD COLUMN yt_thumbnail_playlist_id INTEGER
    REFERENCES playlists (id) ON DELETE RESTRICT;
ALTER TABLE streams ADD COLUMN yt_ai_disclosure TEXT NOT NULL DEFAULT ''
    CHECK (yt_ai_disclosure IN ('', 'ya', 'tidak'));
ALTER TABLE streams ADD COLUMN yt_made_for_kids INTEGER
    CHECK (yt_made_for_kids IS NULL OR yt_made_for_kids IN (0, 1));
ALTER TABLE streams ADD COLUMN yt_ads_enabled INTEGER NOT NULL DEFAULT 0
    CHECK (yt_ads_enabled IN (0, 1));
ALTER TABLE streams ADD COLUMN yt_ads_interval_minutes INTEGER NOT NULL DEFAULT 12
    CHECK (yt_ads_interval_minutes BETWEEN 6 AND 60);

ALTER TABLE runs ADD COLUMN yt_video_id TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN yt_channel_name TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN yt_channel_id INTEGER
    REFERENCES youtube_channels (id) ON DELETE SET NULL;
