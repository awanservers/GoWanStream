// GoWanStream halaman Live: tab Sesi Aktif/Terjadwal/Riwayat,
// modal manual/jadwalkan/folder, picker Manual Video berurutan,
// platform preset, timer kartu aktif, tampilan grid/list
// persisten, dan status stream real-time via SSE satu koneksi
// (/live/events). Tanpa JS pun inti halaman jalan: status awal
// dirender server dan aksi form biasa; JS memperbarui tampilan
// tanpa muat ulang dan menyambung lagi sendiri bila putus.
(function () {
  "use strict";

  // Modal generik: tombol data-open="<id dialog>", tutup data-close.
  document.querySelectorAll("[data-open]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      var dlg = document.getElementById(btn.getAttribute("data-open"));
      if (dlg && typeof dlg.showModal === "function" && !dlg.open) {
        dlg.showModal();
      }
    });
  });
  document.querySelectorAll("dialog.modal").forEach(function (dlg) {
    dlg.querySelectorAll("[data-close]").forEach(function (btn) {
      btn.addEventListener("click", function () { dlg.close(); });
    });
  });

  // Ingat tab + tampilan terakhir; URL tanpa tab/tampilan memakai
  // ingatan (filter lain di URL dipertahankan apa adanya).
  try {
    var params = new URLSearchParams(window.location.search);
    var tab = params.get("tab");
    var view = params.get("tampilan");
    if (tab) window.localStorage.setItem("gowan-live-tab", tab);
    if (view === "grid" || view === "list") {
      window.localStorage.setItem("gowan-live-view", view);
    }
    if (window.location.pathname === "/live") {
      var berubah = false;
      if (!tab) {
        var savedTab = window.localStorage.getItem("gowan-live-tab");
        if (savedTab && savedTab !== "aktif") {
          params.set("tab", savedTab);
          berubah = true;
        }
      }
      if (!view) {
        var savedView = window.localStorage.getItem("gowan-live-view");
        // Bawaan server grid; hanya list yang perlu dipasang.
        if (savedView === "list") {
          params.set("tampilan", "list");
          berubah = true;
        }
      }
      if (berubah) {
        window.location.replace("/live?" + params.toString());
        return;
      }
    }
  } catch (_) { /* localStorage tidak wajib */ }
  document.querySelectorAll("[data-view-link]").forEach(function (link) {
    link.addEventListener("click", function () {
      try {
        window.localStorage.setItem(
          "gowan-live-view", link.getAttribute("data-view-link"));
      } catch (_) {}
    });
  });

  // Tab aktif di luar layar (HP sempit/count besar): geser bar
  // tab horizontal saja sampai tab aktif terlihat, tanpa
  // menggeser halaman vertikal seperti scrollIntoView.
  var tabAktifLive = document.querySelectorAll(
    ".live-tabs .tab-live.active")[0];
  if (tabAktifLive && tabAktifLive.parentElement) {
    var barTabLive = tabAktifLive.parentElement;
    var lebihKanan = tabAktifLive.getBoundingClientRect().right -
      barTabLive.getBoundingClientRect().right;
    if (lebihKanan > 0) barTabLive.scrollLeft += lebihKanan;
  }

  // Filter mode/sort langsung menerapkan (tanpa tombol Terapkan).
  document.querySelectorAll("[data-auto-submit]").forEach(function (sel) {
    sel.addEventListener("change", function () {
      if (sel.form) sel.form.submit();
    });
  });

  // Masukkan ke Folder: isi jenis/id/nama modal generik.
  document.querySelectorAll("[data-pindah-folder]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      var dlg = document.getElementById("modal-pindah-folder");
      if (!dlg) return;
      var jenis = dlg.querySelector("[data-pindah-jenis]");
      var id = dlg.querySelector("[data-pindah-id]");
      var nama = dlg.querySelector("[data-pindah-nama]");
      if (jenis) jenis.value = btn.getAttribute("data-jenis") || "";
      if (id) id.value = btn.getAttribute("data-id") || "";
      if (nama) {
        nama.textContent = "Pilih folder untuk “" +
          (btn.getAttribute("data-nama") || "") + "”.";
      }
      if (typeof dlg.showModal === "function" && !dlg.open) dlg.showModal();
    });
  });

  // Platform preset: URL YouTube/Facebook terisi otomatis dan
  // terkunci; Custom bebas. Tujuan tersimpan terpilih menonaktifkan
  // platform/URL/key (yang dipakai tujuan itu).
  var presetURL = {
    youtube: "rtmp://a.rtmp.youtube.com/live2",
    facebook: "rtmps://live-api-s.facebook.com:443/rtmp/",
  };
  document.querySelectorAll("form[data-platform-form]").forEach(function (form) {
    // select[...] wajib: option tujuan tersimpan juga ber-
    // data-platform dan mendahului select-nya di DOM.
    var platform = form.querySelector("select[data-platform]");
    var url = form.querySelector("[data-platform-url]");
    var key = form.querySelector('input[name="stream_key"]');
    var saved = form.querySelector("[data-saved-dest]");
    function apply(awal) {
      var useSaved = saved && saved.value;
      [platform, url, key].forEach(function (field) {
        if (field) field.disabled = !!useSaved;
      });
      if (!platform || !url) return;
      // URL lama non-preset (mis. server cadangan) diperlakukan
      // Custom: jangan ditimpa URL preset diam-diam saat halaman
      // dibuka/rename. Hanya URL persis preset yang preset.
      if (awal && presetURL[platform.value] && url.value &&
          url.value !== presetURL[platform.value]) {
        platform.value = "custom";
      }
      if (presetURL[platform.value]) {
        url.value = presetURL[platform.value];
        url.readOnly = true;
      } else {
        url.readOnly = false;
      }
    }
    if (platform) {
      platform.addEventListener("change", function () { apply(false); });
    }
    if (saved) {
      saved.addEventListener("change", function () { apply(false); });
    }
    apply(true);
  });

  // Blok YouTube API modal manual/jadwal/edit: hanya platform
  // YouTube. Checkbox aktif menampilkan isian API dan menonaktifkan
  // tujuan tersimpan/platform/URL/stream key manual (key dibuat
  // YouTube tiap run). Platform bukan YouTube menyembunyikan blok
  // dan melepas centangnya. Tanpa checkbox perilaku tahap 1 persis.
  document.querySelectorAll("form[data-yt-form]").forEach(function (form) {
    var section = form.querySelector("[data-yt-section]");
    var toggle = form.querySelector("[data-yt-toggle]");
    var block = form.querySelector("[data-yt-block]");
    if (!section || !toggle || !block) return;
    var platform = form.querySelector("select[data-platform]");
    var url = form.querySelector("[data-platform-url]");
    var key = form.querySelector('input[name="stream_key"]');
    var saved = form.querySelector("[data-saved-dest]");
    var required = block.querySelectorAll("[data-yt-required]");
    // Tombol tab YouTube API modal: ikut sembunyi saat section
    // disembunyikan (platform Facebook/Custom), supaya tab-nya
    // tidak membuka panel kosong.
    var tabRoot = form.querySelector("[data-tab-root]");
    var ytTabBtn = form.querySelector('[data-tab-btn="youtube"]');
    var adsToggle = block.querySelector("[data-yt-ads-toggle]");
    var adsInterval = block.querySelector("[data-yt-ads-interval]");
    var title = block.querySelector("[data-yt-title]");
    var titleCount = block.querySelector("[data-yt-title-count]");
    function platformIsYouTube() {
      if (saved && saved.value) {
        var opt = saved.options[saved.selectedIndex];
        return opt && opt.getAttribute("data-platform") === "youtube";
      }
      return !platform || platform.value === "youtube";
    }
    function applyYT() {
      var show = platformIsYouTube();
      section.hidden = !show;
      if (ytTabBtn) {
        ytTabBtn.hidden = !show;
        ytTabBtn.disabled = !show;
      }
      if (!show && tabRoot && tabRoot._activateTab &&
          tabRoot.getAttribute("data-tab-aktif") === "youtube") {
        tabRoot._activateTab("tujuan", false);
      }
      if (!show) toggle.checked = false;
      var on = show && toggle.checked;
      block.hidden = !on;
      required.forEach(function (field) { field.required = on; });
      [platform, url, key, saved].forEach(function (field) {
        if (field) field.disabled = on || !!(saved && saved.value && field !== saved);
      });
      if (adsInterval && adsToggle) {
        adsInterval.disabled = !adsToggle.checked;
      }
      if (title && titleCount) {
        titleCount.textContent = title.value.length + "/100";
      }
    }
    toggle.addEventListener("change", applyYT);
    if (platform) platform.addEventListener("change", applyYT);
    if (saved) saved.addEventListener("change", applyYT);
    if (adsToggle) adsToggle.addEventListener("change", applyYT);
    if (title) title.addEventListener("input", applyYT);
    applyYT();
  });

  // Modal manual: sumber Manual Video vs Gunakan Playlist, filter
  // folder/search picker, panel urutan naik/turun/hapus. Urutan
  // panel menjadi urutan checkbox video_id yang dikirim: checkbox
  // dipindah mengikuti panel (tanpa JS urutan DOM picker berlaku).
  document.querySelectorAll("form[data-manual-form]").forEach(function (form) {
    var panels = form.querySelectorAll("[data-sumber-panel]");
    function applySumber() {
      var selected = form.querySelector('input[name="sumber"]:checked');
      var value = selected ? selected.value : "manual";
      panels.forEach(function (panel) {
        panel.hidden = panel.getAttribute("data-sumber-panel") !== value;
      });
    }
    form.querySelectorAll("[data-sumber]").forEach(function (radio) {
      radio.addEventListener("change", applySumber);
    });
    applySumber();

    var rows = Array.prototype.slice.call(
      form.querySelectorAll(".picker-row"));
    var folderFilter = form.querySelector("[data-filter-folder]");
    var searchFilter = form.querySelector("[data-filter-search]");
    function applyFilter() {
      var folder = folderFilter ? folderFilter.value : "";
      var text = searchFilter ? searchFilter.value.toLowerCase() : "";
      rows.forEach(function (row) {
        var okFolder = !folder ||
          row.getAttribute("data-folder") === folder;
        var okText = !text ||
          (row.getAttribute("data-name") || "").toLowerCase()
            .indexOf(text) >= 0;
        row.hidden = !(okFolder && okText);
      });
    }
    if (folderFilter) folderFilter.addEventListener("change", applyFilter);
    if (searchFilter) searchFilter.addEventListener("input", applyFilter);

    var orderPanel = form.querySelector("[data-order-panel]");
    var orderList = form.querySelector("[data-order-list]");
    var order = []; // id video terpilih berurutan
    function renderOrder() {
      if (!orderPanel || !orderList) return;
      orderPanel.hidden = order.length === 0;
      orderList.innerHTML = "";
      order.forEach(function (id, idx) {
        var row = rows.filter(function (r) {
          return r.getAttribute("data-id") === String(id);
        })[0];
        var li = document.createElement("li");
        li.className = "order-row";
        var name = document.createElement("span");
        name.className = "order-name";
        name.textContent = (idx + 1) + ". " +
          (row ? row.getAttribute("data-name") : id);
        li.appendChild(name);
        [["Naik", -1], ["Turun", 1], ["Hapus", 0]].forEach(function (spec) {
          var btn = document.createElement("button");
          btn.type = "button";
          btn.className = "btn btn-ghost btn-sm";
          btn.textContent = spec[0];
          btn.addEventListener("click", function () {
            if (spec[1] === 0) {
              order.splice(idx, 1);
              var box = row && row.querySelector("[data-pick-video]");
              if (box) box.checked = false;
            } else {
              var j = idx + spec[1];
              if (j < 0 || j >= order.length) return;
              var tmp = order[idx];
              order[idx] = order[j];
              order[j] = tmp;
            }
            syncOrder();
          });
          li.appendChild(btn);
        });
        orderList.appendChild(li);
      });
    }
    // Samakan urutan kirim: baris picker terpilih dipindah ke akhir
    // daftar sesuai urutan panel, jadi video_id terkirim berurutan.
    function syncOrder() {
      var list = form.querySelector(".picker-list");
      if (list) {
        order.forEach(function (id) {
          var row = rows.filter(function (r) {
            return r.getAttribute("data-id") === String(id);
          })[0];
          if (row) list.appendChild(row);
        });
      }
      renderOrder();
    }
    form.querySelectorAll("[data-pick-video]").forEach(function (box) {
      box.addEventListener("change", function () {
        var id = box.value;
        var at = order.indexOf(id);
        if (box.checked && at < 0) order.push(id);
        if (!box.checked && at >= 0) order.splice(at, 1);
        syncOrder();
      });
    });
  });

  // Timer kartu aktif berdetak dari data-timer (detik sejak mulai).
  function clockText(total) {
    var s = Math.max(0, Math.floor(total || 0));
    var h = Math.floor(s / 3600);
    var m = Math.floor((s % 3600) / 60);
    var sec = s % 60;
    function pad(n) { return (n < 10 ? "0" : "") + n; }
    return h > 0 ? h + ":" + pad(m) + ":" + pad(sec) : m + ":" + pad(sec);
  }
  var timers = document.querySelectorAll("[data-timer]");
  if (timers.length && typeof setInterval !== "undefined") {
    var tick = function () {
      timers.forEach(function (el) {
        var base = parseInt(el.getAttribute("data-timer"), 10) || 0;
        var started = parseInt(el.getAttribute("data-timer-start"), 10);
        if (!started) {
          started = Date.now();
          el.setAttribute("data-timer-start", String(started));
        }
        el.textContent = clockText(base + (Date.now() - started) / 1000);
      });
    };
    tick();
    setInterval(tick, 1000);
  }

  // Pilih video tunggal mengosongkan pilihan playlist dan sebaliknya.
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
    live: "badge-live",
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
    var ytWrap = row.querySelector("[data-yt-video-wrap]");
    var ytLink = row.querySelector("[data-yt-video]");
    if (ytWrap && ytLink && st.youtubeVideoId) {
      ytLink.href = "https://www.youtube.com/watch?v=" + st.youtubeVideoId;
      ytLink.textContent = "tonton video " + st.youtubeVideoId;
      ytWrap.hidden = false;
    }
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
