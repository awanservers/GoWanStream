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
