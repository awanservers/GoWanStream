// Tes inti urutan terpilih modal playlist wizard ber-tab
// (playlist.js asli): urutan mengikuti centang, naik/turun/hapus
// di tab Urutan, dedupe, label count tab Urutan, validasi kosong
// yang menunjuk sisi kosong di tab Pilih, kaki wizard per tab.
// Jalankan:
//   node --test internal/web/playlist_js_test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

const here = dirname(fileURLToPath(import.meta.url));
const source = readFileSync(join(here, "static", "playlist.js"), "utf8");
// Tanpa document: hanya inti murni yang terpasang ke globalThis.
new Function(source)();
const { createOrder, urutanLabel, validateSelection, wizardFoot } =
  globalThis.KoleksiOrder;

test("urutan mengikuti urutan centang, lepas centang menghapus", () => {
  const o = createOrder();
  o.toggle("3", true);
  o.toggle("1", true);
  o.toggle("2", true);
  assert.deepEqual(o.list(), ["3", "1", "2"]);
  o.toggle("1", false);
  assert.deepEqual(o.list(), ["3", "2"]);
  o.toggle("1", true);
  assert.deepEqual(o.list(), ["3", "2", "1"]);
});

test("naik/turun menukar tetangga, ujung tidak bergerak", () => {
  const o = createOrder();
  o.set(["1", "2", "3"]);
  assert.equal(o.move("3", -1), true);
  assert.deepEqual(o.list(), ["1", "3", "2"]);
  assert.equal(o.move("1", -1), false);
  assert.equal(o.move("2", 1), false);
  assert.equal(o.move("1", 1), true);
  assert.deepEqual(o.list(), ["3", "1", "2"]);
});

test("set mempertahankan dobel lama, id kosong dibuang", () => {
  const o = createOrder();
  o.set(["1", "1", "", "2", null, "2"]);
  // Dobel playlist lama tidak menyusut diam-diam saat edit modal.
  assert.deepEqual(o.list(), ["1", "1", "2", "2"]);
  o.removeAt(1);
  assert.deepEqual(o.list(), ["1", "2", "2"]);
  o.moveAt(2, -1);
  assert.deepEqual(o.list(), ["1", "2", "2"]);
  // Lepas centang membuang semua kemunculan.
  o.toggle("2", false);
  assert.deepEqual(o.list(), ["1"]);
  o.remove("1");
  assert.deepEqual(o.list(), []);
  o.set(["3", "3"]);
  o.clear();
  assert.deepEqual(o.list(), []);
});

test("dua sisi muxing independen", () => {
  const video = createOrder();
  const audio = createOrder();
  video.set(["v1", "v2"]);
  audio.set(["a1"]);
  audio.toggle("a2", true);
  video.move("v2", -1);
  assert.deepEqual(video.list(), ["v2", "v1"]);
  assert.deepEqual(audio.list(), ["a1", "a2"]);
});

test("label count tab Urutan video dan muxing", () => {
  assert.equal(urutanLabel("video", 0, 0), "0");
  assert.equal(urutanLabel("video", 3, 0), "3");
  assert.equal(urutanLabel("muxing", 0, 0), "0 video • 0 audio");
  assert.equal(urutanLabel("muxing", 2, 5), "2 video • 5 audio");
});

test("validasi kosong menunjuk sisi kosong di tab Pilih", () => {
  // Video Playlist tanpa video -> sisi video tab Pilih.
  let r = validateSelection("video", 0, 0);
  assert.equal(r.ok, false);
  assert.equal(r.tab, "pilih");
  assert.equal(r.side, "video");
  assert.match(r.message, /minimal satu video/);
  assert.equal(validateSelection("video", 1, 0).ok, true);
  // Muxing: kedua sisi wajib; video kosong didahulukan, lalu
  // audio kosong (kolom kanan yang difokuskan).
  r = validateSelection("muxing", 0, 0);
  assert.equal(r.ok, false);
  assert.equal(r.tab, "pilih");
  assert.equal(r.side, "video");
  r = validateSelection("muxing", 0, 3);
  assert.equal(r.ok, false);
  assert.equal(r.side, "video");
  assert.match(r.message, /sisi video muxing/);
  r = validateSelection("muxing", 2, 0);
  assert.equal(r.ok, false);
  assert.equal(r.tab, "pilih");
  assert.equal(r.side, "audio");
  assert.match(r.message, /sisi audio muxing/);
  r = validateSelection("muxing", 2, 3);
  assert.equal(r.ok, true);
  assert.equal(r.side, "");
});

test("kaki wizard: Pilih hanya Lanjut, Urutan hanya Simpan", () => {
  assert.deepEqual(wizardFoot("pilih"), { lanjut: true, simpan: false });
  assert.deepEqual(wizardFoot("urutan"), { lanjut: false, simpan: true });
});
