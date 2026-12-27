// Tes aset.js asli (upload selesai -> muat ulang halaman) dengan
// DOM/fetch minimal, tanpa dependensi baru. Jalankan:
//   node --test internal/web/aset_js_test.mjs
// Regresi minor QA v0.1: banner galat/pesan lama di URL tidak boleh
// tampil lagi sesudah upload selesai memuat ulang halaman; filter
// jenis/folder tetap dipertahankan.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import vm from "node:vm";

const here = dirname(fileURLToPath(import.meta.url));
const source = readFileSync(join(here, "static", "aset.js"), "utf8");

function el(extra = {}) {
  return Object.assign(
    {
      textContent: "",
      title: "",
      className: "",
      value: "",
      style: {},
      listeners: {},
      classList: { add() {}, remove() {} },
      appendChild() {},
      addEventListener(type, fn) { this.listeners[type] = fn; },
      fire(type) { if (this.listeners[type]) this.listeners[type](); },
      click() {},
      getAttribute() { return null; },
    },
    extra,
  );
}

test("upload selesai memuat ulang tanpa banner galat/pesan lama", async () => {
  const file = {
    name: "ambient.mp4", size: 10, lastModified: 1,
    slice() { return {}; },
  };
  const input = el({ files: [file] });
  const mulai = el();
  const byId = {
    dropzone: el(),
    "file-input": input,
    "upload-list": el(),
    "upload-folder": el(),
    "mulai-upload": mulai,
  };
  const location = {
    href: "http://panel/aset?jenis=video&folder=3&galat=Folder+sudah+ada&pesan=lama",
    reloaded: false,
    assigned: null,
    reload() { this.reloaded = true; },
    assign(url) { this.assigned = String(url); },
    replace(url) { this.assigned = String(url); },
  };
  const store = {};
  const sandbox = {
    document: {
      currentScript: el({
        getAttribute: (n) => ({
          "data-csrf": "token", "data-jenis": "video",
          "data-view": "grid", "data-sort": "terbaru",
          "data-formats": ".mp4,.mkv,.webm",
        })[n] ?? null,
      }),
      getElementById: (id) => byId[id] || null,
      querySelectorAll: () => [],
      createElement: () => el(),
    },
    window: {
      location,
      localStorage: {
        getItem: (k) => store[k] ?? null,
        setItem: (k, v) => { store[k] = v; },
        removeItem: (k) => { delete store[k]; },
      },
      confirm: () => true,
    },
    fetch(path) {
      let data = {};
      if (path === "/api/aset/upload/init") data = { id: "s1", offset: 0, chunk: 1024 };
      else if (path.endsWith("/chunk")) data = { offset: file.size };
      else if (path.endsWith("/complete")) data = { aset_id: 9 };
      else if (path === "/api/aset/9") data = { probe_status: "selesai", readiness: "ready" };
      return Promise.resolve({ status: 200, json: () => Promise.resolve(data) });
    },
    setTimeout(fn) { fn(); return 1; },
    URL,
    console,
  };
  vm.createContext(sandbox);
  vm.runInContext(source, sandbox);

  input.fire("change");
  mulai.fire("click");
  for (let i = 0; i < 50 && !location.assigned && !location.reloaded; i++) {
    await new Promise((resolve) => setImmediate(resolve));
  }
  const navigated = location.assigned ?? (location.reloaded ? location.href : null);
  assert.equal(navigated, "http://panel/aset?jenis=video&folder=3");
});

function sandboxAset({ href, store, files }) {
  const input = el({ files });
  const mulai = el();
  const byId = {
    dropzone: el(), "file-input": input, "upload-list": el(),
    "upload-folder": el(), "mulai-upload": mulai,
  };
  const location = {
    href, assigned: null, reloaded: false,
    reload() { this.reloaded = true; },
    assign(url) { this.assigned = String(url); },
    replace(url) { this.assigned = String(url); },
  };
  let fetches = 0;
  const sandbox = {
    document: {
      currentScript: el({
        getAttribute: (n) => ({
          "data-csrf": "token", "data-jenis": "video",
          "data-view": "grid", "data-sort": "terbaru",
          "data-formats": ".mp4,.mkv,.webm",
        })[n] ?? null,
      }),
      getElementById: (id) => byId[id] || null,
      querySelectorAll: () => [],
      createElement: () => el(),
    },
    window: {
      location,
      localStorage: {
        getItem: (k) => store[k] ?? null,
        setItem: (k, v) => { store[k] = v; },
        removeItem: (k) => { delete store[k]; },
      },
      confirm: () => true,
    },
    fetch() {
      fetches++;
      return Promise.resolve({
        status: 200, json: () => Promise.resolve({}),
      });
    },
    setTimeout(fn) { fn(); return 1; },
    URL,
    console,
  };
  vm.createContext(sandbox);
  vm.runInContext(source, sandbox);
  return { input, mulai, location, fetches: () => fetches };
}

test("view/sort persisten dipakai saat URL tanpa parameter", () => {
  const store = { "gowan-aset-view": "detail", "gowan-aset-sort": "nama-az" };
  const { location } = sandboxAset({
    href: "http://panel/aset?jenis=video", store, files: [],
  });
  assert.equal(
    location.assigned,
    "http://panel/aset?jenis=video&tampilan=detail&urut=nama-az");
});

test("format di luar tab ditolak di modal, tidak diupload", async () => {
  const file = { name: "lagu.mp3", size: 10, lastModified: 1, slice() { return {}; } };
  const { input, mulai, fetches } = sandboxAset({
    href: "http://panel/aset?jenis=video&tampilan=grid&urut=terbaru",
    store: {}, files: [file],
  });
  input.fire("change");
  mulai.fire("click");
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(fetches(), 0);
});

// Fixer: polling import tidak berhenti di 10 menit selama job aktif.
test("polling import jalan terus melewati 200 poll selama job aktif", async () => {
  const importStatus = el({ getAttribute: (n) => (n === "data-active" ? "1" : null) });
  const byId = { "import-status": importStatus };
  const location = {
    href: "http://panel/aset?jenis=video&pesan=lama",
    assigned: null,
    reload() {},
    assign(url) { this.assigned = String(url); },
    replace(url) { this.assigned = String(url); },
  };
  let fetches = 0;
  const sandbox = {
    document: {
      currentScript: el({
        getAttribute: (n) => ({
          "data-csrf": "token", "data-jenis": "video",
          "data-view": "grid", "data-sort": "terbaru",
          "data-formats": ".mp4",
        })[n] ?? null,
      }),
      getElementById: (id) => byId[id] || null,
      querySelectorAll: () => [],
      createElement: () => el(),
    },
    window: {
      location,
      localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
      confirm: () => true,
    },
    fetch() {
      fetches++;
      // Aktif 250 poll pertama (> batas lama 200 poll/10 menit),
      // baru selesai sesudahnya.
      const status = fetches <= 250 ? "jalan" : "selesai";
      return Promise.resolve({
        status: 200,
        json: () => Promise.resolve({ import: [{ id: 1, status }] }),
      });
    },
    setTimeout(fn) { fn(); return 1; },
    URL,
    console,
  };
  vm.createContext(sandbox);
  vm.runInContext(source, sandbox);
  for (let i = 0; i < 2000 && !location.assigned; i++) {
    await new Promise((resolve) => setImmediate(resolve));
  }
  assert.equal(fetches, 251);
  assert.equal(location.assigned, "http://panel/aset?jenis=video");
});

// Fixer M2: load-more mengambil fragmen chunk berikutnya dan
// menempelkannya, href maju ke mulai berikutnya, hitungan diperbarui.
test("load-more append fragmen chunk berikutnya", async () => {
  const count = el();
  const attrs = { href: "/aset?jenis=video&urut=terlama&mulai=60" };
  const loadMore = el({
    getAttribute: (n) => attrs[n] ?? null,
    setAttribute: (n, v) => { attrs[n] = v; },
    removeAttribute: (n) => { delete attrs[n]; },
    querySelector: () => count,
    remove() { this.removed = true; },
  });
  let appended = "";
  const asetList = el({
    insertAdjacentHTML: (pos, html) => { appended += pos + ":" + html; },
    querySelectorAll: () => [],
  });
  const byId = { "load-more": loadMore, "aset-list": asetList };
  const location = {
    href: "http://panel/aset?jenis=video&urut=terlama",
    assigned: null,
    reload() {},
    assign(url) { this.assigned = String(url); },
    replace(url) { this.assigned = String(url); },
  };
  let fetched = "";
  const sandbox = {
    document: {
      currentScript: el({
        getAttribute: (n) => ({
          "data-csrf": "token", "data-jenis": "video",
          "data-view": "grid", "data-sort": "terlama",
          "data-formats": ".mp4",
        })[n] ?? null,
      }),
      getElementById: (id) => byId[id] || null,
      querySelectorAll: () => [],
      createElement: () => el(),
    },
    window: {
      location,
      localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
      confirm: () => true,
    },
    fetch(path) {
      fetched = path;
      return Promise.resolve({
        ok: true,
        headers: {
          get: (n) => ({
            "X-Aset-Has-More": "1",
            "X-Aset-Next-Mulai": "120",
            "X-Aset-Shown": "120",
            "X-Aset-Total": "650",
          })[n] ?? null,
        },
        text: () => Promise.resolve('<article class="aset-card">file-060</article>'),
      });
    },
    setTimeout(fn) { fn(); return 1; },
    URL,
    console,
  };
  vm.createContext(sandbox);
  vm.runInContext(source, sandbox);
  loadMore.listeners.click({ preventDefault() {} });
  for (let i = 0; i < 50 && !appended; i++) {
    await new Promise((resolve) => setImmediate(resolve));
  }
  assert.match(fetched, /mulai=60&fragmen=1/);
  assert.match(appended, /beforeend:.*file-060/);
  assert.equal(attrs.href, "/aset?jenis=video&urut=terlama&mulai=120");
  assert.equal(count.textContent, "(120 dari 650)");
  assert.equal(location.assigned, null);
});
