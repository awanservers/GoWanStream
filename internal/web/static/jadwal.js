// GoWanStream form jadwal: tampilkan hanya field tipe jadwal yang
// dipilih (Setiap Hari / Sekali Jalan / Hari Tertentu), chip
// durasi + custom menit dengan estimasi berhenti, dan field
// multi-slot. Form lama jenis harian/sekali tetap didukung.
// Tanpa JS semua field tetap tampil dan form tetap jalan; server
// hanya membaca field tipe yang dipilih.
(function () {
  "use strict";
  document.querySelectorAll("form").forEach(function (form) {
    // Tipe baru (modal Jadwalkan/Edit/Jadwal Ulang).
    var tipeRadios = form.querySelectorAll("[data-tipe]");
    var tipeFields = form.querySelectorAll("[data-tipe-field]");
    function applyTipe() {
      var selected = form.querySelector("[data-tipe]:checked");
      var tipe = selected ? selected.value : "setiap-hari";
      tipeFields.forEach(function (field) {
        var kinds = (field.getAttribute("data-tipe-field") || "").split(" ");
        field.hidden = kinds.indexOf(tipe) < 0;
      });
    }
    if (tipeRadios.length && tipeFields.length) {
      tipeRadios.forEach(function (radio) {
        radio.addEventListener("change", applyTipe);
      });
      applyTipe();
    }

    // Jenis lama (form legacy): harian vs sekali.
    var radios = form.querySelectorAll('input[name="jenis"]');
    var fields = form.querySelectorAll("[data-jenis-field]");
    if (radios.length && fields.length && !tipeRadios.length) {
      function apply() {
        var selected = form.querySelector('input[name="jenis"]:checked');
        var kind = selected ? selected.value : "harian";
        fields.forEach(function (field) {
          field.hidden = field.getAttribute("data-jenis-field") !== kind;
        });
      }
      radios.forEach(function (radio) {
        radio.addEventListener("change", apply);
      });
      apply();
    }

    // Durasi chip/custom + estimasi berhenti dari jam mulai.
    var chips = form.querySelectorAll('input[name="durasi_chip"]');
    var customWrap = form.querySelector("[data-durasi-custom]");
    var customInput = form.querySelector('input[name="durasi_custom"]');
    var estimasi = form.querySelector("[data-estimasi-stop]");
    var jam = form.querySelector("[data-jam-mulai]");
    var tanggal = form.querySelector("[data-tanggal-mulai]");
    function durasiMenit() {
      var selected = form.querySelector('input[name="durasi_chip"]:checked');
      if (!selected) return 0;
      if (selected.value === "custom") {
        return parseInt(customInput && customInput.value, 10) || 0;
      }
      return parseInt(selected.value, 10) || 0;
    }
    // Estimasi berhenti dihitung di zona waktu aplikasi
    // (data-timezone pada elemen estimasi), bukan zona browser:
    // jam mulai adalah jam dinding zona aplikasi, durasi adalah
    // menit berlalu, hasil ditampilkan jam dinding zona aplikasi
    // juga (termasuk pergeseran DST zona itu).
    function bagianZona(date, tz) {
      var parts = new Intl.DateTimeFormat("en-CA", {
        timeZone: tz, hourCycle: "h23", year: "numeric",
        month: "2-digit", day: "2-digit", hour: "2-digit",
        minute: "2-digit", second: "2-digit",
      }).formatToParts(date);
      var out = {};
      parts.forEach(function (part) { out[part.type] = part.value; });
      return {
        tahun: parseInt(out.year, 10), bulan: parseInt(out.month, 10),
        tanggal: parseInt(out.day, 10), jam: parseInt(out.hour, 10) % 24,
        menit: parseInt(out.minute, 10),
        detik: parseInt(out.second, 10) || 0,
      };
    }
    function dindingKeInstant(b, tz) {
      var tebak = Date.UTC(b.tahun, b.bulan - 1, b.tanggal,
        b.jam, b.menit, b.detik || 0);
      for (var i = 0; i < 2; i++) {
        var diZona = bagianZona(new Date(tebak), tz);
        var dinding = Date.UTC(diZona.tahun, diZona.bulan - 1,
          diZona.tanggal, diZona.jam, diZona.menit, diZona.detik);
        var geser = dinding - tebak;
        var hasil = Date.UTC(b.tahun, b.bulan - 1, b.tanggal,
          b.jam, b.menit, b.detik || 0) - geser;
        if (hasil === tebak) break;
        tebak = hasil;
      }
      return tebak;
    }
    function applyDurasi() {
      var selected = form.querySelector('input[name="durasi_chip"]:checked');
      if (customWrap) {
        customWrap.hidden = !selected || selected.value !== "custom";
      }
      if (!estimasi) return;
      var menit = durasiMenit();
      var tipe = form.querySelector("[data-tipe]:checked");
      var tz = estimasi.getAttribute &&
        estimasi.getAttribute("data-timezone");
      var tzLabel = estimasi.getAttribute &&
        estimasi.getAttribute("data-tz-label");
      var mulai = null; // bagian jam dinding zona aplikasi
      if (tipe && tipe.value === "sekali" && tanggal && tanggal.value) {
        var m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(tanggal.value);
        if (m) {
          mulai = { tahun: +m[1], bulan: +m[2], tanggal: +m[3],
            jam: +m[4], menit: +m[5], detik: 0 };
        }
      } else if (jam && jam.value) {
        var jp = jam.value.split(":");
        var hariIni;
        try {
          hariIni = tz ? bagianZona(new Date(), tz) : null;
        } catch (_) { hariIni = null; }
        if (!hariIni) {
          var kini = new Date();
          hariIni = { tahun: kini.getFullYear(),
            bulan: kini.getMonth() + 1, tanggal: kini.getDate() };
        }
        mulai = { tahun: hariIni.tahun, bulan: hariIni.bulan,
          tanggal: hariIni.tanggal,
          jam: parseInt(jp[0], 10) || 0,
          menit: parseInt(jp[1], 10) || 0, detik: 0 };
      }
      if (!mulai || menit <= 0) {
        estimasi.textContent = "Estimasi berhenti: —";
        return;
      }
      var berhenti;
      try {
        if (!tz) throw new Error("tanpa zona");
        var stopMs = dindingKeInstant(mulai, tz) + menit * 60000;
        berhenti = bagianZona(new Date(stopMs), tz);
      } catch (_) {
        // Tanpa zona aplikasi/Intl: aritmetika jam dinding murni,
        // tetap tidak memakai zona browser.
        var d = new Date(Date.UTC(mulai.tahun, mulai.bulan - 1,
          mulai.tanggal, mulai.jam, mulai.menit) + menit * 60000);
        berhenti = { tahun: d.getUTCFullYear(), bulan: d.getUTCMonth() + 1,
          tanggal: d.getUTCDate(), jam: d.getUTCHours(),
          menit: d.getUTCMinutes() };
      }
      function pad(n) { return (n < 10 ? "0" : "") + n; }
      var label = pad(berhenti.jam) + "." + pad(berhenti.menit);
      if (tzLabel) label += " " + tzLabel;
      var bedaHari = Math.round((Date.UTC(berhenti.tahun,
        berhenti.bulan - 1, berhenti.tanggal) -
        Date.UTC(mulai.tahun, mulai.bulan - 1, mulai.tanggal)) / 86400000);
      if (bedaHari === 1) label += " (hari berikutnya)";
      else if (bedaHari > 1) label += " (+" + bedaHari + " hari)";
      estimasi.textContent = "Estimasi berhenti: " + label +
        " (durasi " + menit + " menit)";
    }
    if (chips.length) {
      chips.forEach(function (chip) {
        chip.addEventListener("change", applyDurasi);
      });
      [customInput, jam, tanggal].forEach(function (field) {
        if (field) field.addEventListener("input", applyDurasi);
        if (field) field.addEventListener("change", applyDurasi);
      });
      tipeRadios.forEach(function (radio) {
        radio.addEventListener("change", applyDurasi);
      });
      applyDurasi();
    }

    // Multi-slot: field jumlah + jeda hanya saat dicentang.
    var multi = form.querySelector("[data-multi-toggle]");
    var multiFields = form.querySelector("[data-multi-fields]");
    if (multi && multiFields) {
      function applyMulti() { multiFields.hidden = !multi.checked; }
      multi.addEventListener("change", applyMulti);
      applyMulti();
    }
  });
})();
