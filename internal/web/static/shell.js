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

  // Bantuan (?) keterangan panjang: <details class="help"> dibuka
  // klik/tap/Enter; di sini ditambah: hanya satu terbuka, Escape
  // menutup + fokus kembali ke ikonnya, klik di luar menutup.
  // Posisi popover dihitung saat dibuka (fixed, di-clamp ke
  // viewport dan ke dialog bila di dalam modal, flip rata-kanan
  // atau ke atas bila tidak muat, max-height + scroll bila isi
  // lebih tinggi dari ruang yang ada) supaya tidak meluber
  // keluar dialog/layar. Tanpa JS pun details tetap bisa
  // dibuka/tutup dengan posisi CSS bawaan.
  var helps = Array.prototype.slice.call(
    document.querySelectorAll("details.help"));
  var clearHelpPos = function (d) {
    var body = d.querySelector(".help-body");
    if (!body || !body.style) return;
    body.style.position = "";
    body.style.left = "";
    body.style.right = "";
    body.style.top = "";
    body.style.bottom = "";
    body.style.width = "";
    body.style.maxHeight = "";
  };
  var positionHelp = function (d) {
    var summary = d.querySelector("summary");
    var body = d.querySelector(".help-body");
    if (!summary || !body || !body.style ||
        typeof summary.getBoundingClientRect !== "function" ||
        typeof window.innerWidth !== "number" ||
        typeof window.innerHeight !== "number") return;
    var margin = 16, gap = 8;
    var vw = window.innerWidth, vh = window.innerHeight;
    var minLeft = margin, maxRight = vw - margin;
    var minTop = margin, maxBottom = vh - margin;
    // Di dalam modal: clamp ke kotak dialog, bukan cuma viewport,
    // supaya popover tidak meluber keluar dialog.
    var dlg = d.closest ? d.closest("dialog") : null;
    if (dlg && typeof dlg.getBoundingClientRect === "function") {
      var dr = dlg.getBoundingClientRect();
      if (dr.width > 0 && dr.height > 0) {
        minLeft = Math.max(margin, dr.left + margin);
        maxRight = Math.min(vw - margin, dr.right - margin);
        minTop = Math.max(margin, dr.top + margin);
        maxBottom = Math.min(vh - margin, dr.bottom - margin);
        if (maxRight - minLeft < 160 || maxBottom - minTop < 96) {
          minLeft = margin; maxRight = vw - margin;
          minTop = margin; maxBottom = vh - margin;
        }
      }
    }
    var s = summary.getBoundingClientRect();
    var width = Math.min(380, maxRight - minLeft);
    body.style.position = "fixed";
    body.style.right = "auto";
    body.style.bottom = "auto";
    body.style.width = width + "px";
    body.style.maxHeight = "";
    body.style.left = minLeft + "px";
    body.style.top = (s.bottom + gap) + "px";
    var h = body.offsetHeight || 0;
    // Kiri: sejajar ikon; tidak muat ke kanan -> flip rata-kanan
    // ikon, lalu clamp ke batas.
    var left = s.left;
    if (left + width > maxRight) left = s.right - width;
    left = Math.max(minLeft, Math.min(left, maxRight - width));
    // Vertikal: di bawah ikon bila muat, flip ke atas bila muat
    // di atas, selain itu sisi yang lebih luas + scroll isi.
    var below = maxBottom - (s.bottom + gap);
    var above = s.top - gap - minTop;
    var top, maxH;
    if (h <= below) {
      top = s.bottom + gap; maxH = below;
    } else if (h <= above) {
      top = s.top - gap - h; maxH = above;
    } else if (below >= above) {
      top = s.bottom + gap; maxH = below;
    } else {
      top = minTop; maxH = above;
    }
    maxH = Math.max(48, maxH);
    // Clamp memakai tinggi yang benar-benar tampil (isi bisa
    // lebih pendek dari ruang max-height yang tersedia).
    top = Math.max(minTop, Math.min(top, maxBottom - Math.min(h, maxH)));
    body.style.left = left + "px";
    body.style.top = top + "px";
    body.style.maxHeight = maxH + "px";
  };
  var setHelpOpen = function (d, open) {
    if (open) {
      helps.forEach(function (other) {
        if (other !== d && other.open) {
          other.open = false;
          clearHelpPos(other);
        }
      });
      d.open = true;
      positionHelp(d);
    } else {
      d.open = false;
      clearHelpPos(d);
    }
  };
  helps.forEach(function (d) {
    var summary = d.querySelector("summary");
    if (summary) {
      // Klik/Enter/Space ditangani sendiri (bukan toggle bawaan)
      // supaya posisi popover terpasang sinkron sebelum tampil.
      summary.addEventListener("click", function (ev) {
        ev.preventDefault();
        setHelpOpen(d, !d.open);
      });
      summary.addEventListener("keydown", function (ev) {
        if (ev.key === "Enter" || ev.key === " ") {
          ev.preventDefault();
          setHelpOpen(d, !d.open);
        }
      });
    }
    d.addEventListener("toggle", function () {
      if (!d.open) {
        clearHelpPos(d);
        return;
      }
      helps.forEach(function (other) {
        if (other !== d && other.open) other.open = false;
      });
      positionHelp(d);
    });
  });
  // Popover fixed mengikuti ikonnya saat halaman/dialog digulir
  // atau layar berubah ukuran; gulir di dalam popover sendiri
  // tidak memicu reposisi (isi yang sedang dibaca tidak lompat).
  var repositionOpenHelp = function (ev) {
    helps.forEach(function (d) {
      if (!d.open) return;
      var body = d.querySelector(".help-body");
      if (ev && ev.target && body && body.contains &&
          (ev.target === body || body.contains(ev.target))) return;
      positionHelp(d);
    });
  };
  if (typeof window.addEventListener === "function") {
    window.addEventListener("resize", repositionOpenHelp);
    window.addEventListener("scroll", repositionOpenHelp, true);
  }
  document.addEventListener("keydown", function (ev) {
    if (ev.key !== "Escape") return;
    var terbuka = helps.filter(function (d) { return d.open; });
    if (terbuka.length === 0) return;
    // Bantuan terbuka: Escape hanya menutup bantuan. preventDefault
    // menghentikan cancel bawaan <dialog> supaya modal di
    // belakangnya tetap terbuka dan isian/draft tidak hilang.
    ev.preventDefault();
    terbuka.forEach(function (d) {
      d.open = false;
      clearHelpPos(d);
    });
    var summary = terbuka[0].querySelector("summary");
    if (summary) summary.focus();
  });
  document.addEventListener("click", function (ev) {
    helps.forEach(function (d) {
      if (d.open && !d.contains(ev.target)) d.open = false;
    });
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
