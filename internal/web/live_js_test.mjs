// Tes live.js asli (SSE status + reconnect + pilihan sumber) dengan
// DOM/EventSource minimal, tanpa dependensi baru. Jalankan:
//   node --test internal/web/live_js_test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import vm from "node:vm";

const here = dirname(fileURLToPath(import.meta.url));
const source = readFileSync(join(here, "static", "live.js"), "utf8");

function el(extra = {}) {
  return Object.assign(
    {
      textContent: "",
      className: "",
      hidden: false,
      disabled: false,
      value: "",
      listeners: {},
      addEventListener(type, fn) { this.listeners[type] = fn; },
      fire(type) { if (this.listeners[type]) this.listeners[type](); },
    },
    extra,
  );
}

function makeWorld({ withRow = true, search = "?tab=aktif",
  savedView = null, platformForm = null, ytForm = null,
  tabLiveAktif = null } = {}) {
  const badge = el({ className: "badge", textContent: "Berhenti" });
  const meta = el();
  const err = el({ hidden: true });
  const log = el();
  const buttons = ["start", "stop", "restart"].map((action) =>
    el({ getAttribute: (n) => (n === "data-action" ? action : null) }),
  );
  const byAction = Object.fromEntries(
    buttons.map((b) => [b.getAttribute("data-action"), b]),
  );
  const row = el({
    getAttribute: (n) => (n === "data-stream" ? "7" : null),
    querySelector(sel) {
      return {
        "[data-status-badge]": badge,
        "[data-meta]": meta,
        "[data-error]": err,
        "[data-log]": log,
      }[sel] || null;
    },
    querySelectorAll(sel) {
      assert.equal(sel, "[data-action]");
      return buttons;
    },
  });
  const aset = el();
  const playlist = el();
  const form = el({
    querySelector(sel) {
      return { '[data-source="aset"]': aset, '[data-source="playlist"]': playlist }[sel] || null;
    },
  });
  const sources = [];
  class FakeEventSource {
    constructor(url) {
      this.url = url;
      this.listeners = {};
      this.closed = false;
      sources.push(this);
    }
    addEventListener(type, fn) { this.listeners[type] = fn; }
    close() { this.closed = true; }
    emitStatus(payload) {
      this.listeners.status({ data: JSON.stringify(payload) });
    }
  }
  const timers = [];
  const replaced = [];
  const sandbox = {
    document: {
      querySelectorAll(sel) {
        if (sel === "form[data-stream-form]") return [form];
        if (sel === "form[data-platform-form]") {
          return platformForm ? [platformForm] : [];
        }
        if (sel === "form[data-yt-form]") {
          return ytForm ? [ytForm] : [];
        }
        if (sel === "[data-stream]") return withRow ? [row] : [];
        if (sel === ".live-tabs .tab-live.active") {
          return tabLiveAktif ? [tabLiveAktif] : [];
        }
        // Selector fitur fase streaming (modal/picker/platform/
        // timer) tidak ada di DOM minimal tes SSE ini.
        return [];
      },
      getElementById() { return null; },
    },
    window: {
      location: {
        search, pathname: "/live",
        replace(url) { replaced.push(url); },
      },
      localStorage: {
        getItem: (k) => (k === "gowan-live-view" ? savedView : null),
        setItem() {},
      },
    },
    URLSearchParams,
    EventSource: FakeEventSource,
    setTimeout(fn, delay) {
      timers.push({ fn, delay });
      return timers.length;
    },
    Date,
    JSON,
    console,
  };
  vm.createContext(sandbox);
  vm.runInContext(source, sandbox);
  return { badge, meta, err, log, byAction, aset, playlist, sources, timers, replaced };
}

test("event status live memperbarui badge, meta, tombol, log", () => {
  const w = makeWorld();
  assert.equal(w.sources.length, 1);
  assert.equal(w.sources[0].url, "/live/events");
  w.sources[0].emitStatus({
    streams: [{
      id: 7, status: "live", statusLabel: "LIVE", active: true,
      uptimeSeconds: 3725, bitrateKbps: 612.4, frame: 12345,
      retryCount: 0, lastError: "", log: ["mulai", "frame ok"],
    }],
  });
  assert.equal(w.badge.textContent, "LIVE");
  assert.equal(w.badge.className, "badge badge-live");
  assert.equal(w.meta.textContent, "berjalan 1:02:05 · 612 kbps · frame 12345");
  assert.equal(w.byAction.start.disabled, true);
  assert.equal(w.byAction.stop.disabled, false);
  assert.equal(w.byAction.restart.disabled, false);
  assert.equal(w.log.textContent, "mulai\nframe ok\n");
  assert.equal(w.err.hidden, true);
});

test("retrying menampilkan hitung mundur + alasan; berhenti mengaktifkan Start", () => {
  const w = makeWorld();
  w.sources[0].emitStatus({
    streams: [{
      id: 7, status: "retrying", statusLabel: "Mencoba lagi", active: true,
      uptimeSeconds: 65, bitrateKbps: 0, frame: 0, retryCount: 2,
      nextRetryAt: new Date(Date.now() + 4000).toISOString(),
      lastError: "koneksi RTMP putus", log: [],
    }],
  });
  assert.equal(w.badge.className, "badge badge-proses");
  assert.match(w.meta.textContent, /berjalan 1:05 · percobaan berikutnya dalam [34] detik \(retry ke-2\)/);
  assert.equal(w.err.textContent, "koneksi RTMP putus");
  assert.equal(w.err.hidden, false);

  w.sources[0].emitStatus({
    streams: [{
      id: 7, status: "stopped", statusLabel: "Berhenti", active: false,
      uptimeSeconds: 0, bitrateKbps: 0, frame: 0, retryCount: 0,
      lastError: "", log: [],
    }],
  });
  assert.equal(w.meta.textContent, "");
  assert.equal(w.byAction.start.disabled, false);
  assert.equal(w.byAction.stop.disabled, true);
  // Restart hanya saat aktif; saat berhenti ia bukan Start kedua.
  assert.equal(w.byAction.restart.disabled, true);

  // Gagal sama seperti berhenti: Start aktif, Restart nonaktif.
  w.sources[0].emitStatus({
    streams: [{
      id: 7, status: "failed", statusLabel: "Gagal", active: false,
      uptimeSeconds: 0, bitrateKbps: 0, frame: 0, retryCount: 0,
      lastError: "koneksi RTMP putus", log: [],
    }],
  });
  assert.equal(w.byAction.start.disabled, false);
  assert.equal(w.byAction.stop.disabled, true);
  assert.equal(w.byAction.restart.disabled, true);

  // Aktif (termasuk stopping): Restart aktif, Start nonaktif.
  for (const status of ["starting", "live", "retrying", "stopping"]) {
    w.sources[0].emitStatus({
      streams: [{
        id: 7, status, statusLabel: status, active: true,
        uptimeSeconds: 1, bitrateKbps: 0, frame: 0, retryCount: 0,
        lastError: "", log: [],
      }],
    });
    assert.equal(w.byAction.start.disabled, true, status);
    assert.equal(w.byAction.stop.disabled, false, status);
    assert.equal(w.byAction.restart.disabled, false, status);
  }
});

test("koneksi putus menyambung lagi dengan jeda bertingkat, reset sesudah event", () => {
  const w = makeWorld();
  // Putus pertama: tutup + jadwal 1 detik.
  w.sources[0].onerror();
  assert.equal(w.sources[0].closed, true);
  assert.equal(w.timers.length, 1);
  assert.equal(w.timers[0].delay, 1000);
  // onerror dobel tidak menjadwalkan dua kali.
  w.timers[0].fn();
  assert.equal(w.sources.length, 2);
  // Putus lagi tanpa event: jeda naik.
  w.sources[1].onerror();
  assert.equal(w.timers[1].delay, 2000);
  w.timers[1].fn();
  // Event masuk mereset hitungan jeda.
  w.sources[2].emitStatus({ streams: [] });
  w.sources[2].onerror();
  assert.equal(w.timers[2].delay, 1000);
});

test("pilihan sumber video/playlist saling mengosongkan", () => {
  const w = makeWorld();
  w.aset.value = "3";
  w.playlist.value = "9";
  w.aset.fire("change");
  assert.equal(w.playlist.value, "");
  w.playlist.value = "9";
  w.playlist.fire("change");
  assert.equal(w.aset.value, "");
});

test("tanpa baris stream tidak membuka koneksi SSE", () => {
  const w = makeWorld({ withRow: false });
  assert.equal(w.sources.length, 0);
});

test("tampilan list tersimpan dibaca tanpa membuang filter", () => {
  const w = makeWorld({
    search: "?tab=terjadwal&cari=abc&mode=loop-acak",
    savedView: "list",
  });
  assert.equal(w.replaced.length, 1);
  assert.match(w.replaced[0], /tampilan=list/);
  assert.match(w.replaced[0], /cari=abc/);
  assert.match(w.replaced[0], /mode=loop-acak/);
  assert.match(w.replaced[0], /tab=terjadwal/);
});

test("URL non-preset tidak ditimpa preset saat halaman dibuka", () => {
  const platform = el({ value: "youtube" });
  const url = el({ value: "rtmp://b.rtmp.youtube.com/live2" });
  const key = el();
  const platformForm = el({
    querySelector(sel) {
      return {
        "select[data-platform]": platform,
        "[data-platform-url]": url,
        'input[name="stream_key"]': key,
      }[sel] || null;
    },
  });
  makeWorld({ platformForm });
  assert.equal(platform.value, "custom");
  assert.equal(url.value, "rtmp://b.rtmp.youtube.com/live2");
  assert.equal(url.readOnly, false);
});

test("blok YouTube API hanya platform YouTube, key manual nonaktif saat API", () => {
  const section = el();
  const toggle = el({ checked: false });
  const channel = el();
  const block = el({
    hidden: true,
    querySelectorAll(sel) {
      return sel === "[data-yt-required]" ? [channel] : [];
    },
    querySelector() { return null; },
  });
  const platform = el({ value: "youtube" });
  const url = el({ value: "rtmp://a.rtmp.youtube.com/live2" });
  const key = el();
  const saved = el({ value: "", options: [], selectedIndex: 0 });
  const ytTabBtn = el();
  let tabAktif = "sumber";
  const tabRoot = el({
    getAttribute: (n) => (n === "data-tab-aktif" ? tabAktif : null),
    _activateTab(key) { tabAktif = key; },
  });
  const ytForm = el({
    querySelector(sel) {
      return {
        "[data-yt-section]": section,
        "[data-yt-toggle]": toggle,
        "[data-yt-block]": block,
        "select[data-platform]": platform,
        "[data-platform-url]": url,
        'input[name="stream_key"]': key,
        "[data-saved-dest]": saved,
        "[data-tab-root]": tabRoot,
        '[data-tab-btn="youtube"]': ytTabBtn,
      }[sel] || null;
    },
  });
  makeWorld({ ytForm });
  assert.equal(section.hidden, false);
  assert.equal(block.hidden, true);
  assert.equal(key.disabled, false);

  toggle.checked = true;
  toggle.fire("change");
  assert.equal(block.hidden, false);
  assert.equal(channel.required, true);
  assert.equal(key.disabled, true);
  assert.equal(platform.disabled, true);

  // Tab YouTube API aktif, lalu platform diganti Facebook:
  // tombol tab ikut sembunyi+nonaktif dan tab aktif pindah ke
  // Tujuan (bukan panel kosong).
  assert.equal(ytTabBtn.hidden, false);
  tabAktif = "youtube";
  platform.value = "facebook";
  platform.fire("change");
  assert.equal(section.hidden, true);
  assert.equal(toggle.checked, false);
  assert.equal(block.hidden, true);
  assert.equal(ytTabBtn.hidden, true);
  assert.equal(ytTabBtn.disabled, true);
  assert.equal(tabAktif, "tujuan");

  // Kembali YouTube: tombol tab tampil lagi.
  platform.value = "youtube";
  platform.fire("change");
  assert.equal(section.hidden, false);
  assert.equal(ytTabBtn.hidden, false);
  assert.equal(ytTabBtn.disabled, false);
});

test("tab Live aktif di luar layar digeser masuk bar tab", () => {
  // Tab Tujuan (ke-4) kanan-nya 120px di luar bar tab HP:
  // bar digeser 120px, halaman tidak ikut bergeser vertikal.
  const bar = el({
    scrollLeft: 0,
    getBoundingClientRect: () => ({ right: 374 }),
  });
  const tab = el({
    parentElement: bar,
    getBoundingClientRect: () => ({ right: 494 }),
  });
  makeWorld({ tabLiveAktif: tab });
  assert.equal(bar.scrollLeft, 120);
  // Tab aktif sudah terlihat: bar tidak digeser.
  const bar2 = el({
    scrollLeft: 0,
    getBoundingClientRect: () => ({ right: 374 }),
  });
  const tab2 = el({
    parentElement: bar2,
    getBoundingClientRect: () => ({ right: 360 }),
  });
  makeWorld({ tabLiveAktif: tab2 });
  assert.equal(bar2.scrollLeft, 0);
});
