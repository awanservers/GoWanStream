// Tes shell.js asli (tab tampilan + ARIA + fokus auto-search)
// dengan DOM minimal, tanpa dependensi baru. Jalankan:
//   node --test internal/web/shell_js_test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import vm from "node:vm";

const here = dirname(fileURLToPath(import.meta.url));
const source = readFileSync(join(here, "static", "shell.js"), "utf8");

function el(extra = {}) {
  const attrs = {};
  return Object.assign(
    {
      id: "",
      hidden: false,
      listeners: {},
      classList: {
        _set: new Set(),
        add(c) { this._set.add(c); },
        toggle(c, on) { if (on) this._set.add(c); else this._set.delete(c); },
        contains(c) { return this._set.has(c); },
      },
      getAttribute(n) { return n in attrs ? attrs[n] : null; },
      setAttribute(n, v) { attrs[n] = String(v); },
      hasAttribute(n) { return n in attrs; },
      addEventListener(type, fn) { this.listeners[type] = fn; },
      fire(type, ev = {}) { if (this.listeners[type]) this.listeners[type](ev); },
      _attrs: attrs,
    },
    extra,
  );
}

function makeWorld({ search = "", focusMark = null } = {}) {
  // Akar sub-tab Sesi/Tujuan (?sub=) seperti tab Aktif Live.
  const btnSesi = el(); btnSesi.setAttribute("data-tab-btn", "sesi");
  const btnTujuan = el(); btnTujuan.setAttribute("data-tab-btn", "tujuan");
  const panelSesi = el(); panelSesi.setAttribute("data-tab-panel", "sesi");
  const panelTujuan = el({ hidden: true });
  panelTujuan.setAttribute("data-tab-panel", "tujuan");
  const root = el({
    querySelectorAll(sel) {
      if (sel === "[data-tab-btn]") return [btnSesi, btnTujuan];
      if (sel === "[data-tab-panel]") return [panelSesi, panelTujuan];
      return [];
    },
  });
  root.setAttribute("data-tab-url-param", "sub");
  root.setAttribute("data-tab-awal", "sesi");

  // Form pencarian auto-apply.
  const form = el({ submitted: false, submit() { this.submitted = true; } });
  form.setAttribute("action", "/live");
  const input = el({
    id: "", name: "cari", value: "hujan", selectionStart: 3,
    form, focused: false, sel: null,
    focus() { this.focused = true; },
    setSelectionRange(a, b) { this.sel = [a, b]; },
  });
  const sessionStore = {};
  if (focusMark) sessionStore["gowan-auto-search-focus"] = focusMark;
  const replaced = [];
  const timers = [];
  const sandbox = {
    document: {
      body: el(),
      forms: [form],
      activeElement: null,
      getElementById() { return null; },
      querySelectorAll(sel) {
        if (sel === "[data-tab-root]") return [root];
        if (sel === "[data-auto-search]") return [input];
        return [];
      },
    },
    window: {
      location: { pathname: "/live", search, href: "http://x/live" + search },
      localStorage: { getItem: () => null, setItem() {} },
      sessionStorage: {
        getItem: (k) => (k in sessionStore ? sessionStore[k] : null),
        setItem(k, v) { sessionStore[k] = v; },
        removeItem(k) { delete sessionStore[k]; },
      },
      history: { replaceState(_s, _t, url) { replaced.push(String(url)); } },
      clearTimeout() {},
      setTimeout(fn, delay) { timers.push({ fn, delay }); return timers.length; },
    },
    URL, URLSearchParams, JSON, console,
    setInterval() {},
  };
  sandbox.window.document = sandbox.document;
  vm.createContext(sandbox);
  vm.runInContext(source, sandbox);
  return {
    root, btnSesi, btnTujuan, panelSesi, panelTujuan,
    form, input, sessionStore, replaced, timers, sandbox,
  };
}

test("tab ARIA: aria-controls/tabpanel id + sub-tab dari ?sub=", () => {
  const w = makeWorld({ search: "?tab=aktif&sub=tujuan" });
  // ?sub=tujuan membuka panel Tujuan walau data-tab-awal sesi.
  assert.equal(w.panelTujuan.hidden, false);
  assert.equal(w.panelSesi.hidden, true);
  assert.equal(w.root.getAttribute("data-tab-aktif"), "tujuan");
  // ARIA terpasang dua arah.
  assert.ok(w.panelTujuan.id);
  assert.equal(w.btnTujuan.getAttribute("aria-controls"), w.panelTujuan.id);
  assert.equal(w.panelTujuan.getAttribute("role"), "tabpanel");
  assert.equal(w.panelTujuan.getAttribute("aria-labelledby"), w.btnTujuan.id);
  assert.equal(w.btnTujuan.getAttribute("aria-selected"), "true");
  assert.equal(w.btnSesi.getAttribute("aria-selected"), "false");
  // Klik Sesi menyinkronkan ?sub=sesi (tab lain dipertahankan).
  w.btnSesi.fire("click");
  assert.equal(w.panelSesi.hidden, false);
  assert.match(w.replaced[0], /sub=sesi/);
  assert.match(w.replaced[0], /tab=aktif/);
});

test("auto-search menyimpan penanda fokus sebelum submit", () => {
  const w = makeWorld();
  w.input.fire("input");
  assert.equal(w.timers.length, 1);
  assert.equal(w.timers[0].delay, 600);
  w.timers[0].fn();
  assert.equal(w.form.submitted, true);
  const mark = JSON.parse(w.sessionStore["gowan-auto-search-focus"]);
  assert.equal(mark.path, "/live");
  assert.equal(mark.formIndex, 0);
  assert.equal(mark.formAction, "/live");
  assert.equal(mark.inputName, "cari");
  assert.equal(mark.pos, 3);
});

test("fokus+kursor auto-search dipulihkan sesudah reload, sekali pakai", () => {
  const mark = JSON.stringify({
    path: "/live", formIndex: 0, formAction: "/live",
    inputId: "", inputName: "cari", pos: 3,
  });
  const w = makeWorld({ focusMark: mark });
  assert.equal(w.input.focused, true);
  assert.deepEqual(w.input.sel, [3, 3]);
  // Penanda terhapus: reload berikutnya tidak mencuri fokus.
  assert.equal(w.sessionStore["gowan-auto-search-focus"], undefined);
});

test("penanda fokus path lain tidak dipulihkan", () => {
  const mark = JSON.stringify({
    path: "/aset", formIndex: 0, formAction: "/live",
    inputId: "", inputName: "cari", pos: 3,
  });
  const w = makeWorld({ focusMark: mark });
  assert.equal(w.input.focused, false);
});
