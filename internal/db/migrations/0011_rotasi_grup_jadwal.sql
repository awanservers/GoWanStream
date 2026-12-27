-- Fixer streaming tahap 2:
--
-- rotation_released: indeks rotasi grup Judul/Thumbnail yang klaimnya
-- dilepas karena persiapan run gagal. Klaim berikutnya mengambil
-- indeks terkecil dari pool ini dulu sebelum memajukan
-- playlists.rotation_next_index, jadi dua klaim bersamaan yang
-- sama-sama gagal (atau Advance manual di tengah persiapan) tidak
-- membakar item: indeks kembali ke item yang belum terpakai.
--
-- schedules.title/thumbnail_group_disabled: pilihan eksplisit
-- "tidak pakai grup" pada jadwal. Tanpa penanda ini, grup kosong di
-- jadwal berarti "ikut grup sesi" (perilaku jadwal lama), sehingga
-- pilihan tidak-pakai di Jadwal Ulang/Edit diabaikan diam-diam dan
-- grup sesi tetap berputar. disabled=1 + playlist_id NULL =
-- benar-benar tanpa grup untuk run jadwal itu; grup sesi tidak
-- dihapus.

CREATE TABLE rotation_released (
    id          INTEGER PRIMARY KEY,
    playlist_id INTEGER NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
    claim_index INTEGER NOT NULL CHECK (claim_index >= 0),
    UNIQUE (playlist_id, claim_index)
);

ALTER TABLE schedules ADD COLUMN title_group_disabled INTEGER NOT NULL DEFAULT 0
    CHECK (title_group_disabled IN (0, 1));
ALTER TABLE schedules ADD COLUMN thumbnail_group_disabled INTEGER NOT NULL DEFAULT 0
    CHECK (thumbnail_group_disabled IN (0, 1));
