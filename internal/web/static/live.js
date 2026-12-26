// GoWanStream halaman Live: status stream real-time via SSE satu
// koneksi (/live/events) + pilihan sumber video/playlist saling
// mengosongkan. Tanpa JS pun halaman jalan: status awal dirender
// server dan semua aksi form biasa; JS hanya memperbarui tampilan
// tanpa muat ulang dan menyambung lagi sendiri bila koneksi putus.
(function () {
  "use strict";

  // Pilih video tunggal mengosongkan pilihan playlist dan sebaliknya,
  // supaya sumber tidak dobel. Server tetap menolak sumber dobel
  // (validasi tidak bergantung JS ini).
  document.querySelectorAll("form[data-stream-form]").forEach(function (form) {
    var aset = form.querySelector('[data-source="aset"]');
    var playlist = form.querySelector('[data-source="playlist"]');
    if (!aset || !playlist) return;
    aset.addEventListener("change", function () {
      if (aset.value) playlist.value = "";
    });
    playlist.addEventListener("change", function () {
      if (playlist.value) aset.value = "";
    });
  });

  var rows = {};
  document.querySelectorAll("[data-stream]").forEach(function (row) {
    rows[row.getAttribute("data-stream")] = row;
  });
  if (Object.keys(rows).length === 0 || typeof EventSource === "undefined") {
    return;
  }

  var badgeClass = {
    live: "badge-ready",
    starting: "badge-proses",
    retrying: "badge-proses",
    stopping: "badge-proses",
    failed: "badge-belum",
    stopped: "",
  };

  function humanClock(totalSeconds) {
    var s = Math.max(0, Math.floor(totalSeconds || 0));
    var h = Math.floor(s / 3600);
    var m = Math.floor((s % 3600) / 60);
    var sec = s % 60;
    function pad(n) { return (n < 10 ? "0" : "") + n; }
    return h > 0 ? h + ":" + pad(m) + ":" + pad(sec) : m + ":" + pad(sec);
  }

  function metaText(st) {
    if (!st.active) return "";
    var parts = ["berjalan " + humanClock(st.uptimeSeconds)];
    if (st.bitrateKbps > 0) parts.push(Math.round(st.bitrateKbps) + " kbps");
    if (st.frame > 0) parts.push("frame " + st.frame);
    if (st.status === "retrying" && st.nextRetryAt) {
      var sisa = Math.max(0, Math.ceil((Date.parse(st.nextRetryAt) - Date.now()) / 1000));
      parts.push("percobaan berikutnya dalam " + sisa + " detik (retry ke-" + st.retryCount + ")");
    }
    return parts.join(" · ");
  }

  function applyStatus(st) {
    var row = rows[String(st.id)];
    if (!row) return; // stream baru dari tab lain: muat ulang menampilkannya
    if (row.classList) row.classList.toggle("is-live", !!st.active);
    var badge = row.querySelector("[data-status-badge]");
    if (badge) {
      badge.textContent = st.statusLabel;
      badge.className = "badge " + (badgeClass[st.status] || "");
    }
    var meta = row.querySelector("[data-meta]");
    if (meta) meta.textContent = metaText(st);
    var err = row.querySelector("[data-error]");
    if (err) {
      err.textContent = st.lastError || "";
      err.hidden = !st.lastError;
    }
    var log = row.querySelector("[data-log]");
    if (log && st.log) {
      var text = st.log.length ? st.log.join("\n") + "\n" : "";
      if (log.textContent !== text) log.textContent = text;
    }
    row.querySelectorAll("[data-action]").forEach(function (btn) {
      var action = btn.getAttribute("data-action");
      if (action === "start") btn.disabled = !!st.active;
      if (action === "stop") btn.disabled = !st.active;
      // Restart hanya saat aktif (starting/live/retrying/stopping);
      // saat berhenti/gagal yang aktif Start, bukan Restart.
      if (action === "restart") btn.disabled = !st.active;
    });
  }

  var source = null;
  var attempt = 0;
  var timer = null;

  function connect() {
    source = new EventSource("/live/events");
    source.addEventListener("status", function (e) {
      attempt = 0;
      var payload;
      try { payload = JSON.parse(e.data); } catch (_) { return; }
      (payload.streams || []).forEach(applyStatus);
    });
    source.onerror = function () {
      // EventSource bawaan menyambung lagi sendiri, tapi tanpa
      // batas jeda dan tetap mencoba saat sesi habis. Tutup dan
      // sambung ulang manual dengan jeda bertingkat 1..15 detik.
      if (source) source.close();
      source = null;
      if (timer) return;
      var delay = Math.min(1000 * Math.pow(2, attempt), 15000);
      attempt++;
      timer = setTimeout(function () {
        timer = null;
        connect();
      }, delay);
    };
  }
  connect();
})();
