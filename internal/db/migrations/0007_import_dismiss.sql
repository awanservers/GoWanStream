-- Fixer fase aset: kartu status import bisa ditutup user.
--
-- dismissed_at: job selesai/gagal yang ditutup dari kartu status
-- Import di halaman Aset. Job antre/jalan tidak bisa ditutup
-- (statusnya harus tetap terlihat sampai selesai). Baris job
-- sendiri dipertahankan sebagai riwayat; yang disembunyikan hanya
-- tampilannya di kartu status.

ALTER TABLE import_jobs ADD COLUMN dismissed_at TEXT NOT NULL DEFAULT '';
