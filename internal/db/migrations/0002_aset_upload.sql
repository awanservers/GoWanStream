-- Task 4 (aset): status probe, sesi upload chunked, pemberitahuan
-- probe gagal.
--
-- assets.probe_status: 'memproses' sejak upload selesai sampai worker
-- probe selesai; 'selesai' sesudah terprobe (badge READY/BELUM READY
-- dari kolom readiness). File palsu/jenis tidak cocok TIDAK disimpan
-- sebagai baris 'gagal': baris+file+thumbnail dihapus bersih dan
-- alasannya dicatat di asset_notices supaya user tetap tahu hasil
-- probe asinkronnya di halaman Aset.
--
-- upload_sessions: satu baris per upload chunked yang belum selesai.
-- id acak (hex) sekaligus nama file parsial di data/uploads/<id>.part.
-- received_bytes adalah offset resmi server; klien resume dari situ.
-- expires_at diperpanjang tiap chunk; sesi kedaluwarsa + file
-- parsialnya dibersihkan berkala. folder_id ON DELETE SET NULL:
-- folder dihapus di tengah upload -> aset jadi tanpa folder, upload
-- tidak gagal karenanya.
--
-- Sesudah complete, baris sesi TIDAK langsung dihapus: asset_id +
-- completed_at menyimpan hasil complete sampai expires_at (24 jam),
-- supaya complete/status yang diulang (respons pertama hilang di
-- jaringan, atau file yang sama diseret lagi) mengembalikan aset
-- yang sama, bukan 404 / upload ulang penuh / aset dobel. Aset
-- dihapus/ditolak probe -> asset_id SET NULL, completed_at tetap
-- sebagai penanda sesi ini sudah selesai (tidak dihidupkan lagi).

ALTER TABLE assets ADD COLUMN probe_status TEXT NOT NULL DEFAULT 'memproses'
    CHECK (probe_status IN ('memproses', 'selesai'));

CREATE TABLE upload_sessions (
    id             TEXT PRIMARY KEY,
    user_id        INTEGER NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    folder_id      INTEGER REFERENCES folders (id) ON DELETE SET NULL,
    kind           TEXT NOT NULL CHECK (kind IN ('video', 'audio', 'gambar')),
    name           TEXT NOT NULL,
    ext            TEXT NOT NULL,
    size_bytes     INTEGER NOT NULL CHECK (size_bytes > 0),
    received_bytes INTEGER NOT NULL DEFAULT 0 CHECK (received_bytes >= 0),
    created_at     TEXT NOT NULL,
    updated_at     TEXT NOT NULL,
    expires_at     TEXT NOT NULL,
    asset_id       INTEGER REFERENCES assets (id) ON DELETE SET NULL,
    completed_at   TEXT
);
CREATE INDEX idx_upload_sessions_expires ON upload_sessions (expires_at);

CREATE TABLE asset_notices (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL,
    message    TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
