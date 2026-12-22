// Tes regresi drag urutan playlist (playlist.js asli) dengan DOM
// minimal, tanpa dependensi baru. Jalankan:
//   node --test internal/web/playlist_js_test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

const here = dirname(fileURLToPath(import.meta.url));
const source = readFileSync(join(here, "static", "playlist.js"), "utf8");

// DOM minimal: satu daftar playlist berisi baris 1,2,3.
function makeWorld(fetchImpl) {
  const calls = { fetch: [], reload: 0, alert: [] };
  const list = {
    children: [],
    getAttribute(name) { return name === "data-playlist" ? "7" : null; },
    querySelectorAll(sel) {
      assert.equal(sel, "li[data-item]");
      return this.children.slice();
    },
    insertBefore(node, ref) {
      this.children = this.children.filter((c) => c !== node);
      const i = ref ? this.children.indexOf(ref) : -1;
      if (i < 0) this.children.push(node); else this.children.splice(i, 0, node);
      syncSiblings();
    },
    appendChild(node) {
      this.children = this.children.filter((c) => c !== node);
      this.children.push(node);
      syncSiblings();
    },
  };
  function syncSiblings() {
    list.children.forEach((row, i) => {
      row.nextSibling = list.children[i + 1] || null;
    });
  }
  const rows = ["1", "2", "3"].map((id) => {
    const pos = { textContent: id };
    const row = {
      id, pos, nextSibling: null, listeners: {},
      classList: { add() {}, remove() {} },
      getAttribute(name) { return name === "data-item" ? id : null; },
      querySelector(sel) { return sel === ".item-pos" ? pos : null; },
      getBoundingClientRect() { return { top: 0, height: 100 }; },
      addEventListener(type, fn) { this.listeners[type] = fn; },
    };
    list.children.push(row);
    return row;
  });
  syncSiblings();

  globalThis.document = {
    currentScript: { getAttribute: () => "token-csrf" },
    querySelectorAll(sel) {
      if (sel === "form[data-confirm]") return [];
      if (sel === ".playlist-items") return [list];
      throw new Error("selector tak dikenal: " + sel);
    },
  };
  globalThis.window = {
    confirm: () => true,
    alert: (msg) => calls.alert.push(msg),
    location: { reload: () => { calls.reload++; } },
  };
  globalThis.fetch = (url, opts) => {
    calls.fetch.push({ url, opts });
    return fetchImpl(url, opts);
  };
  eval(source); // eslint-disable-line no-eval -- menjalankan file asli

  const fire = (row, type, extra = {}) => {
    const e = {
      target: { closest: () => null },
      dataTransfer: { setData() {} },
      preventDefault() { this.defaultPrevented = true; },
      ...extra,
    };
    row.listeners[type](e);
    return e;
  };
  // Seret baris 1 ke bawah baris 3: tampilan jadi 2,3,1.
  const dragFirstBelowThird = () => {
    fire(rows[0], "dragstart");
    fire(rows[2], "dragover", { clientY: 90 });
    assert.deepEqual(order(), ["2", "3", "1"], "dragover menggeser tampilan");
  };
  const order = () => list.children.map((r) => r.id);
  const positions = () => list.children.map((r) => r.pos.textContent);
  return { calls, rows, fire, dragFirstBelowThird, order, positions };
}

const flush = () => new Promise((r) => setImmediate(r));

test("drag batal (dragend tanpa drop) memulihkan urutan asal + nomor", () => {
  const w = makeWorld(() => Promise.resolve({ ok: true }));
  w.dragFirstBelowThird();
  w.fire(w.rows[0], "dragend"); // Esc / lepas di luar baris
  assert.deepEqual(w.order(), ["1", "2", "3"]);
  assert.deepEqual(w.positions(), ["1", "2", "3"]);
  assert.equal(w.calls.fetch.length, 0, "batal tidak mengirim apa pun");
  assert.equal(w.calls.reload, 0, "pulih tanpa reload");
});

test("drop sukses mengirim urutan baru dan dragend sesudahnya tidak memulihkan", async () => {
  const w = makeWorld(() => Promise.resolve({ ok: true }));
  w.dragFirstBelowThird();
  w.fire(w.rows[2], "drop");
  w.fire(w.rows[0], "dragend"); // browser: dragend sesudah drop
  await flush();
  assert.equal(w.calls.fetch.length, 1);
  assert.equal(w.calls.fetch[0].url, "/playlist/7/urutan");
  assert.match(w.calls.fetch[0].opts.body, /csrf_token=token-csrf/);
  assert.match(w.calls.fetch[0].opts.body, /item_id=2&item_id=3&item_id=1/);
  assert.deepEqual(w.order(), ["2", "3", "1"]);
  assert.deepEqual(w.positions(), ["1", "2", "3"], "nomor ikut urutan baru");
  assert.equal(w.calls.reload, 0);
  assert.equal(w.calls.alert.length, 0);
});

test("seret baru ditahan selagi kirim urutan berjalan", async () => {
  let resolveFetch;
  const w = makeWorld(() => new Promise((r) => { resolveFetch = r; }));
  w.dragFirstBelowThird();
  w.fire(w.rows[2], "drop");
  w.fire(w.rows[0], "dragend");
  const e = w.fire(w.rows[1], "dragstart");
  assert.equal(e.defaultPrevented, true, "dragstart ditolak saat menyimpan");
  resolveFetch({ ok: true });
  await flush();
  assert.deepEqual(w.order(), ["2", "3", "1"]);
  assert.equal(w.calls.fetch.length, 1);
});

test("drop gagal non-200 memulihkan urutan asal + pesan + reload", async () => {
  const w = makeWorld(() => Promise.resolve({ ok: false, status: 500 }));
  w.dragFirstBelowThird();
  w.fire(w.rows[2], "drop");
  w.fire(w.rows[0], "dragend");
  await flush();
  assert.deepEqual(w.order(), ["1", "2", "3"], "tidak meninggalkan tampilan bohong");
  assert.deepEqual(w.positions(), ["1", "2", "3"]);
  assert.equal(w.calls.alert.length, 1, "ada pesan gagal");
  assert.match(w.calls.alert[0], /gagal/i);
  assert.equal(w.calls.reload, 1, "reload memastikan urutan server");
});

test("drop gagal jaringan memulihkan urutan asal + pesan + reload", async () => {
  const w = makeWorld(() => Promise.reject(new Error("putus")));
  w.dragFirstBelowThird();
  w.fire(w.rows[2], "drop");
  w.fire(w.rows[0], "dragend");
  await flush();
  assert.deepEqual(w.order(), ["1", "2", "3"]);
  assert.deepEqual(w.positions(), ["1", "2", "3"]);
  assert.equal(w.calls.alert.length, 1);
  assert.equal(w.calls.reload, 1);
});
