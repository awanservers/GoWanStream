-- GoWanStream skema awal (desain §4 + keputusan perilaku §12).
--
-- Konvensi:
-- * Semua timestamp TEXT RFC3339 UTC, contoh '2026-12-20T12:00:00Z'.
--   Default memakai strftime UTC SQLite; kode Go yang menulis timestamp
--   wajib memakai time.Time.UTC().Format(time.RFC3339).
-- * Boolean INTEGER 0/1 dengan CHECK.
-- * Foreign key ON DELETE RESTRICT, kecuali playlist_items yang cascade
--   dari playlist. Aset yang dipakai playlist/stream tidak bisa dihapus;
--   playlist/tujuan yang dipakai stream tidak bisa dihapus.
-- * schedules.start_time: kind 'sekali' = datetime RFC3339 UTC,
--   kind 'harian' = jam dinding 'HH:MM' di timezone aplikasi.
-- * schedules.days: bitmask hari Senin..Minggu, bit 0 = Senin ...
--   bit 6 = Minggu, 127 = semua hari. 0 ditolak CHECK (1..127):
--   tidak ada hari terpilih = jadwal harian tidak pernah jalan.
-- * runs.result: NULL = masih berjalan; 'selesai'/'dihentikan'/'gagal'
--   = run yang benar-benar jalan; 'dilewati' = jadwal yang tidak
--   dijalankan (mis. stream sudah live manual / tujuan bentrok).
--   Untuk 'dilewati': started_at = jam terjadwalnya (bukan jam proses
--   mulai, karena tidak ada proses), finished_at = started_at (sama,
--   bukan NULL: NULL artinya masih berjalan), dan error_message =
--   alasan dilewati.
-- * destinations.stream_key_encrypted: blob AES-256-GCM (Task 5),
--   kosong sampai tujuan dibuat.

CREATE TABLE users (
    id            INTEGER PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE TABLE sessions (
    id         INTEGER PRIMARY KEY,
    token_hash TEXT NOT NULL UNIQUE,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    csrf_token TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX idx_sessions_user ON sessions (user_id);
CREATE INDEX idx_sessions_expires ON sessions (expires_at);

CREATE TABLE folders (
    id         INTEGER PRIMARY KEY,
    kind       TEXT NOT NULL CHECK (kind IN ('video', 'audio', 'gambar')),
    name       TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE (kind, name)
);

CREATE TABLE assets (
    id               INTEGER PRIMARY KEY,
    folder_id        INTEGER REFERENCES folders (id) ON DELETE RESTRICT,
    kind             TEXT NOT NULL CHECK (kind IN ('video', 'audio', 'gambar')),
    name             TEXT NOT NULL,
    path             TEXT NOT NULL UNIQUE,
    size_bytes       INTEGER NOT NULL DEFAULT 0 CHECK (size_bytes >= 0),
    duration_seconds REAL CHECK (duration_seconds IS NULL OR duration_seconds >= 0),
    video_codec      TEXT NOT NULL DEFAULT '',
    audio_codec      TEXT NOT NULL DEFAULT '',
    width            INTEGER CHECK (width IS NULL OR width > 0),
    height           INTEGER CHECK (height IS NULL OR height > 0),
    fps              REAL CHECK (fps IS NULL OR fps > 0),
    bitrate          INTEGER CHECK (bitrate IS NULL OR bitrate >= 0),
    gop_seconds      REAL CHECK (gop_seconds IS NULL OR gop_seconds >= 0),
    readiness        TEXT NOT NULL DEFAULT 'not_ready'
                     CHECK (readiness IN ('ready', 'not_ready')),
    readiness_reason TEXT NOT NULL DEFAULT '',
    thumbnail_path   TEXT NOT NULL DEFAULT '',
    created_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX idx_assets_kind_folder ON assets (kind, folder_id);

CREATE TABLE playlists (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL,
    order_mode TEXT NOT NULL DEFAULT 'urut' CHECK (order_mode IN ('urut', 'acak')),
    loop       INTEGER NOT NULL DEFAULT 1 CHECK (loop IN (0, 1)),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE TABLE playlist_items (
    id          INTEGER PRIMARY KEY,
    playlist_id INTEGER NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
    asset_id    INTEGER NOT NULL REFERENCES assets (id) ON DELETE RESTRICT,
    position    INTEGER NOT NULL CHECK (position >= 1),
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE (playlist_id, position)
);
CREATE INDEX idx_playlist_items_asset ON playlist_items (asset_id);

CREATE TABLE destinations (
    id                   INTEGER PRIMARY KEY,
    name                 TEXT NOT NULL,
    rtmp_url             TEXT NOT NULL,
    stream_key_encrypted BLOB,
    created_at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE TABLE streams (
    id              INTEGER PRIMARY KEY,
    name            TEXT NOT NULL,
    asset_id        INTEGER REFERENCES assets (id) ON DELETE RESTRICT,
    playlist_id     INTEGER REFERENCES playlists (id) ON DELETE RESTRICT,
    destination_id  INTEGER NOT NULL REFERENCES destinations (id) ON DELETE RESTRICT,
    status          TEXT NOT NULL DEFAULT 'stopped'
                    CHECK (status IN ('stopped', 'starting', 'live',
                                      'stopping', 'retrying', 'failed')),
    generation      INTEGER NOT NULL DEFAULT 0 CHECK (generation >= 0),
    owner           TEXT NOT NULL DEFAULT 'manual'
                    CHECK (owner IN ('manual', 'jadwal')),
    loop            INTEGER NOT NULL DEFAULT 1 CHECK (loop IN (0, 1)),
    last_started_at TEXT,
    last_stopped_at TEXT,
    stop_reason     TEXT NOT NULL DEFAULT '',
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    CHECK ((asset_id IS NULL) <> (playlist_id IS NULL))
);
CREATE INDEX idx_streams_destination ON streams (destination_id);
CREATE INDEX idx_streams_asset ON streams (asset_id);
CREATE INDEX idx_streams_playlist ON streams (playlist_id);

CREATE TABLE schedules (
    id               INTEGER PRIMARY KEY,
    stream_id        INTEGER NOT NULL REFERENCES streams (id) ON DELETE RESTRICT,
    kind             TEXT NOT NULL CHECK (kind IN ('sekali', 'harian')),
    start_time       TEXT NOT NULL,
    duration_minutes INTEGER NOT NULL CHECK (duration_minutes > 0),
    days             INTEGER NOT NULL DEFAULT 127 CHECK (days BETWEEN 1 AND 127),
    enabled          INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    next_run_at      TEXT,
    created_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX idx_schedules_stream ON schedules (stream_id);
CREATE INDEX idx_schedules_next_run ON schedules (enabled, next_run_at);

CREATE TABLE runs (
    id            INTEGER PRIMARY KEY,
    stream_id     INTEGER NOT NULL REFERENCES streams (id) ON DELETE RESTRICT,
    schedule_id   INTEGER REFERENCES schedules (id) ON DELETE RESTRICT,
    owner         TEXT NOT NULL DEFAULT 'manual'
                  CHECK (owner IN ('manual', 'jadwal')),
    started_at    TEXT NOT NULL,
    finished_at   TEXT,
    result        TEXT CHECK (result IS NULL
                              OR result IN ('selesai', 'dihentikan', 'gagal',
                                            'dilewati')),
    error_message TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX idx_runs_stream_started ON runs (stream_id, started_at);

CREATE TABLE settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
