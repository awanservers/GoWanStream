-- Fase Aset paritas panel acuan: import GDrive / link langsung.
--
-- import_jobs: satu baris per permintaan import, persisten supaya
-- status (antre/jalan/selesai/gagal) tetap terlihat sesudah halaman
-- dimuat ulang / server restart. Job yang tertinggal 'antre'/'jalan'
-- saat server mati ditandai 'gagal' saat boot (unduhan tidak
-- dilanjutkan diam-diam; user bisa import ulang).
-- folder_id: tujuan opsional yang dipilih user. Jenis file hasil
-- import terdeteksi dari isi; file yang jenisnya beda dengan folder
-- tujuan masuk tanpa folder (folder per jenis), dicatat di message.
-- ON DELETE SET NULL: folder tujuan dihapus di tengah import tidak
-- menggagalkan import, hasilnya masuk tanpa folder.

CREATE TABLE import_jobs (
    id          INTEGER PRIMARY KEY,
    url         TEXT NOT NULL,
    folder_id   INTEGER REFERENCES folders (id) ON DELETE SET NULL,
    status      TEXT NOT NULL DEFAULT 'antre'
                CHECK (status IN ('antre', 'jalan', 'selesai', 'gagal')),
    message     TEXT NOT NULL DEFAULT '',
    total_files INTEGER NOT NULL DEFAULT 0 CHECK (total_files >= 0),
    done_files  INTEGER NOT NULL DEFAULT 0 CHECK (done_files >= 0),
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX idx_import_jobs_created ON import_jobs (id DESC);
