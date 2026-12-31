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
  // Dua bantuan (?) details.help + summary-nya.
  const docListeners = {};
  function makeHelp() {
    const summary = el({
      focused: false, focus() { this.focused = true; },
      _rect: { left: 100, right: 140, top: 100, bottom: 140, width: 40, height: 40 },
      getBoundingClientRect() { return this._rect; },
    });
    const body = el({
      style: {}, offsetHeight: 150,
      contains(target) { return target === body; },
    });
    const d = el({
      open: false, _dialogRect: null,
      querySelector(sel) {
        if (sel === "summary") return summary;
        if (sel === ".help-body") return body;
        return null;
      },
      contains(target) {
        return target === d || target === summary || target === body;
      },
      closest(sel) {
        if (sel !== "dialog" || !d._dialogRect) return null;
        return { getBoundingClientRect: () => d._dialogRect };
      },
    });
    d.summary = summary;
    d.body = body;
    return d;
  }
  const helpA = makeHelp();
  const helpB = makeHelp();
  const sandbox = {
    document: {
      body: el(),
      forms: [form],
      activeElement: null,
      getElementById() { return null; },
      querySelectorAll(sel) {
        if (sel === "[data-tab-root]") return [root];
        if (sel === "[data-auto-search]") return [input];
        if (sel === "details.help") return [helpA, helpB];
        return [];
      },
      addEventListener(type, fn) { docListeners[type] = fn; },
    },
    window: {
      innerWidth: 1280, innerHeight: 800,
      addEventListener() {},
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
    helpA, helpB, docListeners,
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

test("bantuan (?): Enter membuka, satu terbuka, Escape + klik luar menutup", () => {
  const w = makeWorld();
  // Tertutup default; Enter di summary membuka.
  assert.equal(w.helpA.open, false);
  let prevented = false;
  w.helpA.summary.fire("keydown", {
    key: "Enter", preventDefault() { prevented = true; },
  });
  assert.equal(prevented, true);
  assert.equal(w.helpA.open, true);
  w.helpA.fire("toggle");
  // Membuka bantuan kedua menutup pertama.
  w.helpB.open = true;
  w.helpB.fire("toggle");
  assert.equal(w.helpA.open, false);
  assert.equal(w.helpB.open, true);
  // Escape menutup + fokus kembali ke summary, dan
  // preventDefault supaya cancel <dialog> tidak ikut jalan
  // (modal di belakang bantuan tetap terbuka).
  let escPrevented = false;
  w.docListeners.keydown({
    key: "Escape", preventDefault() { escPrevented = true; },
  });
  assert.equal(escPrevented, true);
  assert.equal(w.helpB.open, false);
  assert.equal(w.helpB.summary.focused, true);
  // Escape tanpa bantuan terbuka tidak di-preventDefault:
  // dialog boleh tertutup seperti biasa.
  let esc2Prevented = false;
  w.docListeners.keydown({
    key: "Escape", preventDefault() { esc2Prevented = true; },
  });
  assert.equal(esc2Prevented, false);
  // Klik di luar menutup, klik di dalam tidak.
  w.helpA.open = true;
  w.docListeners.click({ target: w.helpA.summary });
  assert.equal(w.helpA.open, true);
  w.docListeners.click({ target: w.input });
  assert.equal(w.helpA.open, false);
});

test("bantuan di modal: flip rata-kanan, clamp ke dialog", () => {
  const w = makeWorld();
  // Ikon ? modal import desktop: dialog 320..960, ikon di
  // 713..753; popover 380px dari left ikon meluber 133px keluar
  // dialog, jadi harus flip rata-kanan ikon (753-380=373).
  w.helpA._dialogRect = { left: 320, right: 960, top: 157, bottom: 643, width: 640, height: 486 };
  w.helpA.summary._rect = { left: 713, right: 753, top: 267, bottom: 307, width: 40, height: 40 };
  w.helpA.body.offsetHeight = 197;
  let prevented = false;
  w.helpA.summary.fire("click", { preventDefault() { prevented = true; } });
  assert.equal(prevented, true);
  assert.equal(w.helpA.open, true);
  assert.equal(w.helpA.body.style.position, "fixed");
  assert.equal(w.helpA.body.style.left, "373px");
  assert.equal(w.helpA.body.style.top, "315px");
  assert.equal(w.helpA.body.style.width, "380px");
  // max-height dibatasi dasar dialog (643-16-315).
  assert.equal(w.helpA.body.style.maxHeight, "312px");
  // Tutup lewat klik lagi: gaya posisi dibersihkan.
  w.helpA.summary.fire("click", { preventDefault() {} });
  assert.equal(w.helpA.open, false);
  assert.equal(w.helpA.body.style.left, "");
  assert.equal(w.helpA.body.style.maxHeight, "");
});

test("bantuan HP dekat bawah: flip ke atas; layar pendek: max-height scroll", () => {
  const w = makeWorld();
  w.sandbox.window.innerWidth = 390;
  w.sandbox.window.innerHeight = 844;
  // Ikon dekat bawah layar (top 694): isi 147px tidak muat di
  // bawah (ruang 86px), muat di atas -> popover di atas ikon,
  // selebar layar minus margin, tidak meluber kanan/bawah.
  w.helpB.summary._rect = { left: 300, right: 340, top: 694, bottom: 734, width: 40, height: 40 };
  w.helpB.body.offsetHeight = 147;
  w.helpB.summary.fire("click", { preventDefault() {} });
  assert.equal(w.helpB.open, true);
  assert.equal(w.helpB.body.style.width, "358px");
  assert.equal(w.helpB.body.style.left, "16px");
  assert.equal(w.helpB.body.style.top, "539px"); // 694-8-147
  w.helpB.summary.fire("click", { preventDefault() {} });
  assert.equal(w.helpB.open, false);
  // Layar pendek 480px, isi 296px: tidak muat di atas (276px)
  // maupun bawah (116px) -> sisi atas yang lebih luas dipakai,
  // top di margin atas dan max-height 276px (isi discroll).
  w.sandbox.window.innerHeight = 480;
  w.helpB.summary._rect = { left: 200, right: 240, top: 300, bottom: 340, width: 40, height: 40 };
  w.helpB.body.offsetHeight = 296;
  w.helpB.summary.fire("click", { preventDefault() {} });
  assert.equal(w.helpB.body.style.top, "16px");
  assert.equal(w.helpB.body.style.maxHeight, "276px");
});
