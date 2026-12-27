// GoWanStream shell gaya panel acuan: tombol Kecilkan melipat
// sidebar jadi ikon saja (persisten localStorage) dan pill jam
// topbar berdetak tiap detik di zona waktu aplikasi.
(function () {
  "use strict";

  var KEY = "gowanstream-sidebar-kecil";
  try {
    if (window.localStorage.getItem(KEY) === "1") {
      document.body.classList.add("sidebar-collapsed");
    }
  } catch (_) { /* localStorage mati: sidebar tetap terbuka */ }

  var toggle = document.getElementById("sidebar-toggle");
  if (toggle) {
    var sync = function () {
      var kecil = document.body.classList.contains("sidebar-collapsed");
      toggle.setAttribute("aria-expanded", kecil ? "false" : "true");
      toggle.title = kecil ? "Besarkan menu" : "Kecilkan menu";
    };
    sync();
    toggle.addEventListener("click", function () {
      var kecil = document.body.classList.toggle("sidebar-collapsed");
      try {
        window.localStorage.setItem(KEY, kecil ? "1" : "0");
      } catch (_) { /* abaikan */ }
      sync();
    });
  }

  document.querySelectorAll("[data-disk-fill]").forEach(function (el) {
    var pct = parseInt(el.getAttribute("data-disk-fill"), 10);
    if (!isNaN(pct)) el.style.width = Math.max(0, Math.min(100, pct)) + "%";
  });

  // Tab tampilan generik: akar [data-tab-root] berisi tombol
  // [data-tab-btn="kunci"] dan panel [data-tab-panel="kunci"].
  // Semua panel tetap di DOM (form/POST lama utuh), panel nonaktif
  // disembunyikan supaya halaman/modal tidak memanjang ke bawah.
  // Akar ber-data-tab-url menyinkronkan ?tab= di URL;
  // data-tab-url-param="sub" menyinkronkan parameter itu (sub-tab).
  // Field wajib yang tidak valid di panel tersembunyi membuka
  // panelnya dulu (event invalid), jadi submit tidak pernah macet
  // diam-diam. ARIA: tombol aria-controls panel, panel role
  // tabpanel + aria-labelledby tombol (id dibuat bila belum ada).
  document.querySelectorAll("[data-tab-root]").forEach(function (root, rootIdx) {
    var btns = Array.prototype.slice.call(root.querySelectorAll("[data-tab-btn]"));
    var panels = Array.prototype.slice.call(root.querySelectorAll("[data-tab-panel]"));
    if (btns.length === 0 || panels.length === 0) return;
    var urlParam = root.getAttribute("data-tab-url-param") ||
      (root.hasAttribute("data-tab-url") ? "tab" : "");
    btns.forEach(function (b) {
      var key = b.getAttribute("data-tab-btn");
      var panel = null;
      panels.forEach(function (pp) {
        if (pp.getAttribute("data-tab-panel") === key) panel = pp;
      });
      if (!panel) return;
      if (!panel.id) panel.id = "tab-panel-" + rootIdx + "-" + key;
      if (!b.id) b.id = "tab-btn-" + rootIdx + "-" + key;
      b.setAttribute("aria-controls", panel.id);
      panel.setAttribute("role", "tabpanel");
      panel.setAttribute("aria-labelledby", b.id);
    });
    var activate = function (key, updateURL) {
      var found = false;
      panels.forEach(function (p) {
        var on = p.getAttribute("data-tab-panel") === key;
        p.hidden = !on;
        if (on) found = true;
      });
      if (!found) return;
      btns.forEach(function (b) {
        var on = b.getAttribute("data-tab-btn") === key;
        b.classList.toggle("active", on);
        b.setAttribute("aria-selected", on ? "true" : "false");
      });
      root.setAttribute("data-tab-aktif", key);
      if (updateURL && urlParam) {
        try {
          var url = new URL(window.location.href);
          url.searchParams.set(urlParam, key);
          window.history.replaceState(null, "", url);
        } catch (_) { /* URL tidak bisa diubah: tab tetap jalan */ }
      }
    };
    root._activateTab = activate;
    btns.forEach(function (b) {
      b.addEventListener("click", function () {
        activate(b.getAttribute("data-tab-btn"), true);
      });
    });
    root.addEventListener("invalid", function (ev) {
      var panel = ev.target.closest ? ev.target.closest("[data-tab-panel]") : null;
      if (panel && panel.hidden) {
        activate(panel.getAttribute("data-tab-panel"), false);
      }
    }, true);
    var awal = root.getAttribute("data-tab-awal") || "";
    if (urlParam) {
      var dariURL = new URLSearchParams(window.location.search).get(urlParam);
      if (dariURL) awal = dariURL;
    }
    var kunciAwal = panels.some(function (p) {
      return p.getAttribute("data-tab-panel") === awal;
    }) ? awal : panels[0].getAttribute("data-tab-panel");
    activate(kunciAwal, false);
  });

  // Filter pencarian auto-apply: berhenti mengetik sebentar, form
  // terkirim sendiri (tanpa tombol Cari/Terapkan). Reload-nya
  // membuang fokus, jadi penanda form+input+posisi kursor disimpan
  // di sessionStorage sebelum kirim dan dipulihkan sesudah halaman
  // baru tampil (sekali pakai, hanya path yang sama).
  var FOCUS_KEY = "gowan-auto-search-focus";
  var simpanFokus = function (input) {
    try {
      var form = input.form;
      var forms = document.forms ?
        Array.prototype.slice.call(document.forms) : [];
      window.sessionStorage.setItem(FOCUS_KEY, JSON.stringify({
        path: window.location.pathname,
        formIndex: form ? forms.indexOf(form) : -1,
        formAction: form ? (form.getAttribute("action") || "") : "",
        inputId: input.id || "",
        inputName: input.name || "",
        pos: typeof input.selectionStart === "number" ?
          input.selectionStart : null,
      }));
    } catch (_) { /* sessionStorage mati: fokus tidak dipulihkan */ }
  };
  var pulihkanFokus = function () {
    var raw = null;
    try {
      raw = window.sessionStorage.getItem(FOCUS_KEY);
      if (raw) window.sessionStorage.removeItem(FOCUS_KEY);
    } catch (_) { return; }
    if (!raw) return;
    var mark;
    try { mark = JSON.parse(raw); } catch (_) { return; }
    if (!mark || mark.path !== window.location.pathname) return;
    var target = null;
    document.querySelectorAll("[data-auto-search]").forEach(function (input) {
      if (target) return;
      if (mark.inputId && input.id === mark.inputId) { target = input; return; }
      var form = input.form;
      var forms = document.forms ?
        Array.prototype.slice.call(document.forms) : [];
      if (input.name === mark.inputName && form &&
          forms.indexOf(form) === mark.formIndex &&
          (form.getAttribute("action") || "") === mark.formAction) {
        target = input;
      }
    });
    if (!target) return;
    target.focus();
    if (typeof mark.pos === "number" && target.setSelectionRange) {
      var pos = Math.min(mark.pos, (target.value || "").length);
      try { target.setSelectionRange(pos, pos); } catch (_) { /* abaikan */ }
    }
  };
  pulihkanFokus();
  document.querySelectorAll("[data-auto-search]").forEach(function (input) {
    var timer = null;
    input.addEventListener("input", function () {
      window.clearTimeout(timer);
      timer = window.setTimeout(function () {
        if (input.form) {
          simpanFokus(input);
          input.form.submit();
        }
      }, 600);
    });
    // Enter di kotak cari: submit biasa juga memulihkan fokus.
    if (input.form) {
      input.form.addEventListener("submit", function () {
        if (document.activeElement === input) simpanFokus(input);
      });
    }
  });

  var clocks = document.querySelectorAll("[data-clock]");
  if (clocks.length === 0) return;
  var tz = clocks[0].getAttribute("data-tz") || "Asia/Jakarta";
  var fmt = null;
  try {
    fmt = new Intl.DateTimeFormat("id-ID", {
      timeZone: tz,
      day: "2-digit", month: "short", year: "numeric",
      hour: "2-digit", minute: "2-digit", second: "2-digit",
      hourCycle: "h23",
    });
  } catch (_) {
    fmt = new Intl.DateTimeFormat("id-ID", {
      day: "2-digit", month: "short", year: "numeric",
      hour: "2-digit", minute: "2-digit", second: "2-digit",
      hourCycle: "h23",
    });
  }
  var tick = function () {
    var text = fmt.format(new Date()).replace(/\./g, ":");
    clocks.forEach(function (el) { el.textContent = text; });
  };
  tick();
  setInterval(tick, 1000);
})();
