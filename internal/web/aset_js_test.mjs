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
  const byId = {
    dropzone: el(),
    "file-input": input,
    "upload-list": el(),
    "upload-folder": el(),
  };
  const location = {
    href: "http://panel/aset?jenis=video&folder=3&galat=Folder+sudah+ada&pesan=lama",
    reloaded: false,
    assigned: null,
    reload() { this.reloaded = true; },
    assign(url) { this.assigned = String(url); },
  };
  const store = {};
  const sandbox = {
    document: {
      currentScript: el({
        getAttribute: (n) => (n === "data-csrf" ? "token" : "video"),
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
  for (let i = 0; i < 50 && !location.assigned && !location.reloaded; i++) {
    await new Promise((resolve) => setImmediate(resolve));
  }
  const navigated = location.assigned ?? (location.reloaded ? location.href : null);
  assert.equal(navigated, "http://panel/aset?jenis=video&folder=3");
});
