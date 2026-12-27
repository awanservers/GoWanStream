// Tes jadwal.js asli (chip durasi + estimasi berhenti zona
// aplikasi) dengan DOM minimal. Jalankan:
//   node --test internal/web/jadwal_js_test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import vm from "node:vm";

const here = dirname(fileURLToPath(import.meta.url));
const source = readFileSync(join(here, "static", "jadwal.js"), "utf8");

function el(extra = {}) {
  return Object.assign(
    {
      textContent: "",
      hidden: false,
      value: "",
      checked: false,
      listeners: {},
      addEventListener(type, fn) { this.listeners[type] = fn; },
      getAttribute() { return null; },
    },
    extra,
  );
}

function makeForm({ tipe = "setiap-hari", jam = "23:30", tanggal = "",
  chip = "120", custom = "", tz = "Asia/Jakarta", tzLabel = "WIB" } = {}) {
  const tipeRadio = el({ value: tipe, checked: true });
  const chipRadio = el({ value: chip, checked: true });
  const customWrap = el();
  const customInput = el({ value: custom });
  const estimasi = el({
    getAttribute(name) {
      if (name === "data-timezone") return tz;
      if (name === "data-tz-label") return tzLabel;
      return null;
    },
  });
  const jamInput = el({ value: jam });
  const tanggalInput = el({ value: tanggal });
  const form = el({
    querySelectorAll(sel) {
      if (sel === "[data-tipe]") return [tipeRadio];
      if (sel === 'input[name="durasi_chip"]') return [chipRadio];
      return [];
    },
    querySelector(sel) {
      return {
        "[data-tipe]:checked": tipeRadio,
        'input[name="durasi_chip"]:checked': chipRadio,
        "[data-durasi-custom]": customWrap,
        'input[name="durasi_custom"]': customInput,
        "[data-estimasi-stop]": estimasi,
        "[data-jam-mulai]": jamInput,
        "[data-tanggal-mulai]": tanggalInput,
      }[sel] || null;
    },
  });
  const sandbox = {
    document: { querySelectorAll: (sel) => (sel === "form" ? [form] : []) },
    Date,
    Intl,
    console,
  };
  vm.createContext(sandbox);
  vm.runInContext(source, sandbox);
  return { estimasi, customWrap };
}

test("estimasi harian menyeberang tengah malam zona aplikasi", () => {
  const w = makeForm();
  assert.equal(w.estimasi.textContent,
    "Estimasi berhenti: 01.30 WIB (hari berikutnya) (durasi 120 menit)");
});

test("estimasi sekali mengikuti DST zona aplikasi, bukan browser", () => {
  // 8 Mar 2026 di America/New_York jam 02.00 melompat ke 03.00:
  // mulai 00.30 + 120 menit berlalu = 03.30 EDT, bukan 02.30.
  const w = makeForm({
    tipe: "sekali", tanggal: "2026-03-08T00:30",
    tz: "America/New_York", tzLabel: "EDT",
  });
  assert.equal(w.estimasi.textContent,
    "Estimasi berhenti: 03.30 EDT (durasi 120 menit)");
});

test("chip custom menampilkan field menit dan estimasi custom", () => {
  const w = makeForm({ chip: "custom", custom: "90", jam: "19:00" });
  assert.equal(w.customWrap.hidden, false);
  assert.equal(w.estimasi.textContent,
    "Estimasi berhenti: 20.30 WIB (durasi 90 menit)");
});
