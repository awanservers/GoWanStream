// File Media (fase aset panel acuan): modal upload/import/folder/
// preview/rename/pindah, checkbox bulk, drag file ke folder /
// breadcrumb, pilihan view+sort persisten, polling status import,
// dan upload chunked dengan resume di balik modal upload.
//
// Upload: offset server yang menentukan; chunk ditolak 409 berisi
// offset benar, klien menyesuaikan. Sesi disimpan di localStorage
// per file (nama+ukuran+mtime) supaya seret file yang sama sesudah
// koneksi putus / halaman ditutup melanjutkan dari titik terakhir.
// Sesi yang sudah complete menyimpan aset_id di server sampai
// kedaluwarsa (24 jam): respons complete yang hilang, atau file
// yang sama diseret lagi, mengambil aset yang sudah jadi dari
// status sesi — bukan upload ulang penuh / aset dobel.
(function () {
  "use strict";
  var script = document.currentScript;
  var csrf = script.getAttribute("data-csrf");
  var jenis = script.getAttribute("data-jenis");

  function storageGet(k) {
    try { return window.localStorage.getItem(k); } catch (e) { return null; }
  }
  function storageSet(k, v) {
    try { window.localStorage.setItem(k, v); } catch (e) { /* abaikan */ }
  }
  function storageRemove(k) {
    try { window.localStorage.removeItem(k); } catch (e) { /* abaikan */ }
  }

  // ---------- view/sort persisten ----------
  // Pilihan di URL disimpan; kunjungan tanpa parameter tampilan/urut
  // memakai pilihan terakhir (satu kali replace, tanpa loop karena
  // sesudahnya parameternya ada).
  (function persistViewSort() {
    var url;
    try { url = new URL(window.location.href); } catch (e) { return; }
    var viewParam = url.searchParams.get("tampilan");
    var sortParam = url.searchParams.get("urut");
    if (viewParam) storageSet("gowan-aset-view", viewParam);
    if (sortParam) storageSet("gowan-aset-sort", sortParam);
    var changed = false;
    if (!viewParam) {
      var savedView = storageGet("gowan-aset-view");
      if (savedView && savedView !== script.getAttribute("data-view")) {
        url.searchParams.set("tampilan", savedView);
        changed = true;
      }
    }
    if (!sortParam) {
      var savedSort = storageGet("gowan-aset-sort");
      if (savedSort && savedSort !== script.getAttribute("data-sort")) {
        url.searchParams.set("urut", savedSort);
        changed = true;
      }
    }
    if (changed && window.location.replace) {
      window.location.replace(url.href);
    }
  })();

  // Urut berubah = simpan + kirim form filter (search ikut).
  var urut = document.getElementById("aset-urut");
  var filterForm = document.getElementById("aset-filter-form");
  if (urut && filterForm) {
    urut.addEventListener("change", function () {
      storageSet("gowan-aset-sort", urut.value);
      filterForm.submit();
    });
  }
  document.querySelectorAll("[data-view-link]").forEach(function (a) {
    a.addEventListener("click", function () {
      storageSet("gowan-aset-view", a.getAttribute("data-view-link"));
    });
  });

  // Binding per elemen hanya sekali: kartu chunk load-more yang
  // ditempel belakangan di-binding lewat bindCards(root) tanpa
  // menggandakan listener kartu lama.
  function onceSet() {
    var seen = new WeakSet();
    return function (el) {
      if (seen.has(el)) return false;
      seen.add(el);
      return true;
    };
  }
  var onceConfirm = onceSet();
  var onceOpen = onceSet();
  var onceCheck = onceSet();
  var onceDrag = onceSet();

  // ---------- konfirmasi hapus ----------
  function bindConfirm(root) {
    root.querySelectorAll("form[data-confirm]").forEach(function (form) {
      if (!onceConfirm(form)) return;
      form.addEventListener("submit", function (e) {
        if (!window.confirm(form.getAttribute("data-confirm"))) e.preventDefault();
      });
    });
    root.querySelectorAll("[data-confirm-submit]").forEach(function (btn) {
      if (!onceConfirm(btn)) return;
      btn.addEventListener("click", function (e) {
        if (!window.confirm(btn.getAttribute("data-confirm-submit"))) e.preventDefault();
      });
    });
  }
  bindConfirm(document);

  // ---------- modal ----------
  function openModal(id) {
    var dlg = document.getElementById(id);
    if (!dlg) return null;
    if (typeof dlg.showModal === "function") {
      if (!dlg.open) dlg.showModal();
    } else {
      dlg.setAttribute("open", "");
    }
    return dlg;
  }
  function bindOpen(root, attr, modalID, after) {
    root.querySelectorAll("[" + attr + "]").forEach(function (btn) {
      if (!onceOpen(btn)) return;
      btn.addEventListener("click", function () {
        var dlg = openModal(modalID);
        if (dlg && after) after(btn, dlg);
      });
    });
  }
  bindOpen(document, "data-open-upload", "modal-upload");
  bindOpen(document, "data-open-import", "modal-import", function () {
    var input = document.getElementById("import-link");
    if (input) input.focus();
  });
  bindOpen(document, "data-open-folder-baru", "modal-folder-baru", function () {
    var input = document.getElementById("folder-baru-nama");
    if (input) input.focus();
  });
  bindOpen(document, "data-rename-folder", "modal-folder-rename", function (btn) {
    var form = document.getElementById("folder-rename-form");
    var input = document.getElementById("folder-rename-nama");
    if (form) form.action = "/aset/folder/" + btn.getAttribute("data-id") + "/rename";
    if (input) { input.value = btn.getAttribute("data-nama") || ""; input.focus(); }
  });
  function afterRenameAsset(btn) {
    var form = document.getElementById("rename-form");
    var input = document.getElementById("rename-nama");
    var ext = document.getElementById("rename-ext");
    if (form) form.action = "/aset/" + btn.getAttribute("data-id") + "/rename";
    if (input) { input.value = btn.getAttribute("data-base") || ""; input.focus(); input.select(); }
    if (ext) ext.textContent = btn.getAttribute("data-ext") || "";
  }
  function afterPindahAsset(btn) {
    var form = document.getElementById("pindah-form");
    var select = document.getElementById("pindah-folder");
    var nama = document.getElementById("pindah-nama");
    if (form) form.action = "/aset/" + btn.getAttribute("data-id") + "/pindah";
    if (select) select.value = btn.getAttribute("data-folder-id") || "0";
    if (nama) nama.textContent = btn.getAttribute("data-nama") || "";
  }
  function afterPreview(btn) {
    var id = btn.getAttribute("data-id");
    var title = document.getElementById("preview-title");
    var body = document.getElementById("preview-body");
    var dl = document.getElementById("preview-download");
    if (title) title.textContent = btn.getAttribute("data-nama") || "Preview";
    if (dl) dl.href = "/aset/" + id + "/file?unduh=1";
    if (!body) return;
    body.innerHTML = "";
    var src = "/aset/" + id + "/file";
    var el;
    if (jenis === "video") {
      el = document.createElement("video");
      el.controls = true;
      el.autoplay = true;
      el.src = src;
    } else if (jenis === "audio") {
      el = document.createElement("audio");
      el.controls = true;
      el.autoplay = true;
      el.src = src;
    } else {
      el = document.createElement("img");
      el.alt = btn.getAttribute("data-nama") || "";
      el.src = src;
    }
    body.appendChild(el);
  }
  bindOpen(document, "data-rename-asset", "modal-rename", afterRenameAsset);
  bindOpen(document, "data-pindah-asset", "modal-pindah", afterPindahAsset);
  bindOpen(document, "data-preview", "modal-preview", afterPreview);
  document.querySelectorAll("dialog.modal").forEach(function (dlg) {
    dlg.querySelectorAll("[data-close]").forEach(function (btn) {
      btn.addEventListener("click", function () { dlg.close(); });
    });
    dlg.addEventListener("click", function (e) {
      if (e.target === dlg) dlg.close();
    });
    dlg.addEventListener("close", function () {
      // Hentikan player preview saat modal ditutup.
      var body = document.getElementById("preview-body");
      if (dlg.id === "modal-preview" && body) body.innerHTML = "";
    });
  });

  // ---------- checkbox bulk ----------
  var bulkForm = document.getElementById("bulk-form");
  var bulkCount = document.getElementById("bulk-count");
  var bulkIDs = document.getElementById("bulk-ids");
  function checkedBoxes() {
    return Array.prototype.slice.call(
      document.querySelectorAll(".aset-check-input:checked"));
  }
  function refreshBulk() {
    if (!bulkForm) return;
    var boxes = checkedBoxes();
    bulkForm.hidden = boxes.length === 0;
    if (bulkCount) bulkCount.textContent = boxes.length + " terpilih";
    if (bulkIDs) {
      bulkIDs.innerHTML = "";
      boxes.forEach(function (box) {
        var input = document.createElement("input");
        input.type = "hidden";
        input.name = "ids";
        input.value = box.value;
        bulkIDs.appendChild(input);
      });
    }
  }
  function bindCheckboxes(root) {
    root.querySelectorAll(".aset-check-input").forEach(function (box) {
      if (!onceCheck(box)) return;
      box.addEventListener("change", refreshBulk);
      // Klik checkbox jangan memulai drag kartu.
      box.addEventListener("mousedown", function (e) { e.stopPropagation(); });
    });
  }
  bindCheckboxes(document);
  var bulkClear = document.getElementById("bulk-clear");
  if (bulkClear) {
    bulkClear.addEventListener("click", function () {
      checkedBoxes().forEach(function (box) { box.checked = false; });
      refreshBulk();
    });
  }

  // ---------- drag file ke folder / breadcrumb ----------
  var dragAssetID = null;
  function bindDragCards(root) {
    root.querySelectorAll('.aset-card[draggable="true"]').forEach(function (card) {
      if (!onceDrag(card)) return;
      card.addEventListener("dragstart", function (e) {
        // Drag hanya dari badan kartu, bukan tombol/checkbox/link.
        if (e.target.closest && e.target.closest("button, input, a, select, label")) {
          e.preventDefault();
          return;
        }
        dragAssetID = card.getAttribute("data-asset-id");
        card.classList.add("dragging");
        if (e.dataTransfer) {
          e.dataTransfer.effectAllowed = "move";
          try { e.dataTransfer.setData("text/plain", dragAssetID); } catch (err) { /* abaikan */ }
        }
      });
      card.addEventListener("dragend", function () {
        dragAssetID = null;
        card.classList.remove("dragging");
        document.querySelectorAll(".drop-over").forEach(function (el) {
          el.classList.remove("drop-over");
        });
      });
    });
  }
  bindDragCards(document);

  // Semua binding kartu dalam satu root (awal: document; chunk
  // load-more: daftar sesudah kartu baru ditempel).
  function bindCards(root) {
    bindConfirm(root);
    bindOpen(root, "data-rename-asset", "modal-rename", afterRenameAsset);
    bindOpen(root, "data-pindah-asset", "modal-pindah", afterPindahAsset);
    bindOpen(root, "data-preview", "modal-preview", afterPreview);
    bindCheckboxes(root);
    bindDragCards(root);
  }
  document.querySelectorAll("[data-drop-folder]").forEach(function (target) {
    target.addEventListener("dragover", function (e) {
      if (!dragAssetID) return;
      e.preventDefault();
      if (e.dataTransfer) e.dataTransfer.dropEffect = "move";
      target.classList.add("drop-over");
    });
    target.addEventListener("dragleave", function () {
      target.classList.remove("drop-over");
    });
    target.addEventListener("drop", function (e) {
      e.preventDefault();
      target.classList.remove("drop-over");
      var assetID = dragAssetID;
      if (!assetID && e.dataTransfer) {
        try { assetID = e.dataTransfer.getData("text/plain"); } catch (err) { /* abaikan */ }
      }
      if (!assetID) return;
      var folderID = target.getAttribute("data-drop-folder");
      var card = document.querySelector(
        '.aset-card[data-asset-id="' + assetID + '"]');
      if (card && card.getAttribute("data-folder-id") === folderID) return;
      var body = new URLSearchParams();
      body.set("csrf_token", csrf);
      body.set("jenis", jenis);
      body.set("folder_id", folderID);
      // Pertahankan konteks halaman di redirect server.
      var here = new URL(window.location.href);
      ["folder", "cari", "urut", "tampilan"].forEach(function (k) {
        if (here.searchParams.get(k)) body.set(k, here.searchParams.get(k));
      });
      fetch("/aset/" + assetID + "/pindah", {
        method: "POST",
        headers: { "Content-Type": "application/x-www-form-urlencoded" },
        body: body.toString(),
      }).then(function (resp) {
        // Redirect server membawa pesan/galat; tampilkan apa adanya.
        window.location.assign(resp.url || window.location.href);
      }, function () {
        window.alert("Gagal memindah file. Periksa koneksi lalu coba lagi, " +
          "atau pakai tombol Pindah di kartu file.");
      });
    });
  });

  // ---------- load-more offset + append ----------
  // Klik Tampilkan Lebih Banyak mengambil chunk berikutnya
  // (mulai=60, 120, ... tanpa cap total) sebagai fragmen kartu dan
  // menempelkannya ke daftar; pilihan checkbox yang sudah dicentang
  // tidak hilang. Tanpa JS / fetch gagal, link-nya tetap membuka
  // chunk itu sebagai halaman penuh.
  var loadMore = document.getElementById("load-more");
  var asetList = document.getElementById("aset-list");
  if (loadMore && asetList) {
    var loadingMore = false;
    loadMore.addEventListener("click", function (e) {
      e.preventDefault();
      if (loadingMore) return;
      loadingMore = true;
      loadMore.setAttribute("aria-disabled", "true");
      var href = loadMore.getAttribute("href");
      var sep = href.indexOf("?") === -1 ? "?" : "&";
      fetch(href + sep + "fragmen=1").then(function (resp) {
        if (!resp.ok) throw new Error("chunk gagal");
        var hasMore = resp.headers.get("X-Aset-Has-More") === "1";
        var next = resp.headers.get("X-Aset-Next-Mulai");
        var shown = resp.headers.get("X-Aset-Shown");
        var total = resp.headers.get("X-Aset-Total");
        return resp.text().then(function (html) {
          asetList.insertAdjacentHTML("beforeend", html);
          bindCards(asetList);
          loadingMore = false;
          loadMore.removeAttribute("aria-disabled");
          if (!hasMore || !next) {
            loadMore.remove();
            return;
          }
          var url = new URL(href, window.location.href);
          url.searchParams.set("mulai", next);
          loadMore.setAttribute("href", url.pathname + url.search);
          var count = loadMore.querySelector(".load-more-count");
          if (count && shown && total) {
            count.textContent = "(" + shown + " dari " + total + ")";
          }
        });
      }, function () {
        window.location.assign(href);
      });
    });
  }

  // ---------- polling status import ----------
  // Poll terus selama masih ada job antre/jalan, tanpa batas waktu:
  // import folder Drive besar bisa jauh melewati 10 menit dan
  // statusnya tidak boleh berhenti terpantau di tengah jalan.
  // Jeda membesar bertahap (backoff) supaya tidak membebani server.
  // API mengembalikan semua job aktif, bukan hanya 5 terakhir.
  var importStatus = document.getElementById("import-status");
  if (importStatus && importStatus.getAttribute("data-active") === "1") {
    var polls = 0;
    var pollDelay = function () {
      if (polls < 20) return 3000;
      if (polls < 60) return 5000;
      return 10000;
    };
    var pollImport = function () {
      polls++;
      fetch("/api/aset/import").then(function (resp) {
        return resp.json();
      }).then(function (data) {
        var active = (data.import || []).some(function (j) {
          return j.status === "antre" || j.status === "jalan";
        });
        if (!active) {
          var url = new URL(window.location.href);
          url.searchParams.delete("pesan");
          url.searchParams.delete("galat");
          window.location.assign(url.href);
          return;
        }
        setTimeout(pollImport, pollDelay());
      }, function () { setTimeout(pollImport, Math.max(pollDelay(), 5000)); });
    };
    setTimeout(pollImport, 3000);
  }

  // ---------- upload modal (chunked resume) ----------
  var dropzone = document.getElementById("dropzone");
  var input = document.getElementById("file-input");
  var list = document.getElementById("upload-list");
  var folderSelect = document.getElementById("upload-folder");
  var mulaiBtn = document.getElementById("mulai-upload");
  if (!dropzone || !input || !list) return;

  var formats = (script.getAttribute("data-formats") || "")
    .split(",").map(function (s) { return s.trim().toLowerCase(); })
    .filter(Boolean);

  dropzone.addEventListener("click", function () { input.click(); });
  dropzone.addEventListener("keydown", function (e) {
    if (e.key === "Enter" || e.key === " ") { e.preventDefault(); input.click(); }
  });
  ["dragenter", "dragover"].forEach(function (ev) {
    dropzone.addEventListener(ev, function (e) {
      e.preventDefault();
      dropzone.classList.add("dragging");
    });
  });
  ["dragleave", "drop"].forEach(function (ev) {
    dropzone.addEventListener(ev, function (e) {
      e.preventDefault();
      dropzone.classList.remove("dragging");
    });
  });
  dropzone.addEventListener("drop", function (e) {
    enqueue(e.dataTransfer.files);
  });
  input.addEventListener("change", function () {
    enqueue(input.files);
    input.value = "";
  });
  if (mulaiBtn) {
    mulaiBtn.addEventListener("click", function () { runQueue(); });
  }

  var queue = [];
  var running = false;

  function enqueue(files) {
    Array.prototype.forEach.call(files, function (file) {
      var item = makeItem(file);
      var ext = "." + (file.name.split(".").pop() || "").toLowerCase();
      if (formats.length && formats.indexOf(ext) === -1) {
        item.li.classList.add("upload-error");
        item.status.textContent = "Format " + ext + " tidak diterima di tab ini. " +
          "Yang diterima: " + formats.join(", ").toUpperCase() + ".";
        return;
      }
      item.status.textContent = "Siap diupload. Tekan MULAI UPLOAD.";
      queue.push({ file: file, item: item });
    });
  }

  function makeItem(file) {
    var li = document.createElement("li");
    li.className = "upload-item";
    var name = document.createElement("div");
    name.className = "upload-name";
    name.textContent = file.name;
    name.title = file.name;
    var barWrap = document.createElement("div");
    barWrap.className = "upload-bar";
    var bar = document.createElement("div");
    bar.className = "upload-bar-fill";
    barWrap.appendChild(bar);
    var status = document.createElement("div");
    status.className = "upload-status";
    status.textContent = "Menunggu…";
    li.appendChild(name);
    li.appendChild(barWrap);
    li.appendChild(status);
    list.appendChild(li);
    return { li: li, bar: bar, status: status };
  }

  function setProgress(item, done, total, text) {
    var pct = total > 0 ? Math.floor((done / total) * 100) : 0;
    item.bar.style.width = pct + "%";
    item.status.textContent = text || (pct + "%");
  }

  function runQueue() {
    if (running) return;
    var next = queue.shift();
    if (!next) return;
    running = true;
    if (mulaiBtn) mulaiBtn.disabled = true;
    uploadFile(next.file, next.item).then(function () {
      running = false;
      if (queue.length === 0 && mulaiBtn) mulaiBtn.disabled = false;
      runQueue();
    });
  }

  function storageKey(file) {
    return "gowan-upload:" + jenis + ":" + file.name + ":" + file.size + ":" + file.lastModified;
  }

  function api(method, path, body, headers) {
    var h = { "X-CSRF-Token": csrf };
    if (headers) {
      for (var k in headers) h[k] = headers[k];
    }
    return fetch(path, { method: method, headers: h, body: body }).then(function (resp) {
      return resp.json().catch(function () { return {}; }).then(function (data) {
        return { status: resp.status, data: data };
      });
    });
  }

  function sleep(ms) {
    return new Promise(function (resolve) { setTimeout(resolve, ms); });
  }

  // initOrResume: pakai sesi tersimpan bila masih hidup di server,
  // selain itu buat sesi baru.
  function initOrResume(file) {
    var key = storageKey(file);
    var saved = storageGet(key);
    var fresh = function () {
      var folderID = folderSelect && folderSelect.value
        ? parseInt(folderSelect.value, 10) : null;
      return api("POST", "/api/aset/upload/init",
        JSON.stringify({ jenis: jenis, nama: file.name, ukuran: file.size, folder_id: folderID }),
        { "Content-Type": "application/json" }).then(function (r) {
        if (r.status !== 200) throw new Error(r.data.error || "Upload ditolak server.");
        storageSet(key, r.data.id);
        return r.data;
      });
    };
    if (!saved) return fresh();
    return api("GET", "/api/aset/upload/" + saved).then(function (r) {
      if (r.status === 200 && r.data.selesai && !r.data.aset_id) {
        storageRemove(key);
        return fresh();
      }
      if (r.status === 200 && r.data.ukuran === file.size) return r.data;
      storageRemove(key);
      return fresh();
    }, fresh);
  }

  function uploadFile(file, item) {
    var key = storageKey(file);
    setProgress(item, 0, file.size, "Mulai…");
    return initOrResume(file).then(function (sess) {
      if (sess.aset_id) {
        setProgress(item, file.size, file.size, "Sudah terupload, memeriksa isi file…");
        return waitProbe(sess.aset_id, item, key);
      }
      var offset = sess.offset;
      var chunkSize = sess.chunk || 4 * 1024 * 1024;
      if (offset > 0) {
        setProgress(item, offset, file.size,
          "Melanjutkan dari " + Math.floor((offset / file.size) * 100) + "%…");
      }
      var failures = 0;

      function sendChunk() {
        if (offset >= file.size) return complete();
        var end = Math.min(offset + chunkSize, file.size);
        var slice = file.slice(offset, end);
        return api("POST", "/api/aset/upload/" + sess.id + "/chunk", slice,
          { "X-Upload-Offset": String(offset) }).then(function (r) {
          if (r.status === 200) {
            offset = r.data.offset;
            failures = 0;
            setProgress(item, offset, file.size);
            return sendChunk();
          }
          if (r.status === 409 && typeof r.data.offset === "number") {
            if (r.data.offset > offset) failures = 0;
            offset = r.data.offset;
            return sendChunk();
          }
          throw new Error(r.data.error || "Chunk ditolak server.");
        }, function () {
          failures++;
          if (failures > 10) {
            throw new Error("Koneksi putus terus. Seret file yang sama lagi untuk melanjutkan upload.");
          }
          setProgress(item, offset, file.size, "Koneksi putus, mencoba lanjut…");
          return sleep(2000).then(function () {
            return api("GET", "/api/aset/upload/" + sess.id).then(function (r) {
              if (r.status === 200 && typeof r.data.offset === "number") {
                if (r.data.offset > offset) failures = 0;
                offset = r.data.offset;
                setProgress(item, offset, file.size);
              }
              return sendChunk();
            }, sendChunk);
          });
        });
      }

      var completeFailures = 0;
      function complete() {
        setProgress(item, file.size, file.size, "Selesai upload, memeriksa isi file…");
        return api("POST", "/api/aset/upload/" + sess.id + "/complete").then(function (r) {
          if (r.status === 409 && typeof r.data.offset === "number") {
            offset = r.data.offset;
            return sendChunk();
          }
          if (r.status === 200 && r.data.aset_id) return waitProbe(r.data.aset_id, item, key);
          if (r.status >= 500) return retryComplete();
          if (r.status === 404) {
            throw new Error("Upload sudah ditutup tapi asetnya tidak ada lagi " +
              "(dihapus atau ditolak pemeriksaan). Muat ulang halaman; alasannya tampil di daftar aset.");
          }
          throw new Error(r.data.error || "Upload gagal ditutup.");
        }, retryComplete);
      }

      function retryComplete() {
        completeFailures++;
        if (completeFailures > 10) {
          throw new Error("Koneksi putus saat menutup upload. Seret file yang sama lagi; " +
            "upload tidak diulang dari awal.");
        }
        setProgress(item, file.size, file.size, "Koneksi putus, memeriksa status upload…");
        return sleep(2000).then(function () {
          return api("GET", "/api/aset/upload/" + sess.id).then(function (r) {
            if (r.status === 200 && r.data.aset_id) return waitProbe(r.data.aset_id, item, key);
            if (r.status === 200 && typeof r.data.offset === "number" && r.data.offset < file.size) {
              offset = r.data.offset;
              return sendChunk();
            }
            return complete();
          }, complete);
        });
      }

      return sendChunk();
    }).catch(function (err) {
      item.li.classList.add("upload-error");
      item.status.textContent = err.message;
    });
  }

  // waitProbe menunggu hasil probe asinkron lalu memuat ulang halaman
  // supaya badge/pemberitahuan penolakan tampil. Batas 10 menit.
  function waitProbe(assetID, item, key) {
    var deadline = Date.now() + 10 * 60 * 1000;
    function poll() {
      return api("GET", "/api/aset/" + assetID).then(function (r) {
        if (r.status === 404) {
          if (key) storageRemove(key);
          item.li.classList.add("upload-error");
          item.status.textContent = "File ditolak sesudah diperiksa. Alasannya tampil di atas daftar aset.";
          return sleep(1200).then(reload);
        }
        if (r.data.probe_status === "memproses" && r.data.alasan) {
          item.li.classList.add("upload-error");
          item.status.textContent = r.data.alasan;
          return sleep(1200).then(reload);
        }
        if (r.data.probe_status === "selesai") {
          item.status.textContent = r.data.readiness === "ready"
            ? "Selesai. READY."
            : "Selesai. BELUM READY: " + (r.data.alasan || "");
          return sleep(800).then(reload);
        }
        if (Date.now() > deadline) {
          item.status.textContent = "Masih diperiksa. Muat ulang halaman sebentar lagi.";
          return null;
        }
        return sleep(1500).then(poll);
      }, function () {
        if (Date.now() > deadline) return null;
        return sleep(3000).then(poll);
      });
    }
    function reload() {
      if (queue.length !== 0) return;
      var url = new URL(window.location.href);
      url.searchParams.delete("galat");
      url.searchParams.delete("pesan");
      if (url.href === window.location.href) window.location.reload();
      else window.location.assign(url.href);
    }
    return poll();
  }
})();
