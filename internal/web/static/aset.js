// Upload aset chunked dengan resume (Task 4).
// Offset server yang menentukan: chunk ditolak 409 berisi offset
// benar, klien menyesuaikan. Sesi upload disimpan di localStorage
// per file (nama+ukuran+mtime) supaya seret file yang sama sesudah
// koneksi putus / halaman ditutup melanjutkan dari titik terakhir.
// Sesi yang sudah complete menyimpan aset_id di server sampai
// kedaluwarsa (24 jam): respons complete yang hilang, atau file yang
// sama diseret lagi, mengambil aset yang sudah jadi dari status sesi
// — bukan upload ulang penuh / aset dobel. Kunci localStorage karena
// itu dipertahankan sesudah complete, dan baru dibuang bila sesi
// kedaluwarsa di server atau file ditolak probe.
(function () {
  "use strict";
  var script = document.currentScript;
  var csrf = script.getAttribute("data-csrf");
  var jenis = script.getAttribute("data-jenis");
  var dropzone = document.getElementById("dropzone");
  var input = document.getElementById("file-input");
  var list = document.getElementById("upload-list");
  var folderSelect = document.getElementById("upload-folder");
  if (!dropzone || !input || !list) return;

  // Konfirmasi hapus (form data-confirm).
  document.querySelectorAll("form[data-confirm]").forEach(function (form) {
    form.addEventListener("submit", function (e) {
      if (!window.confirm(form.getAttribute("data-confirm"))) e.preventDefault();
    });
  });

  dropzone.addEventListener("click", function () { input.click(); });
  var uploadBtn = document.getElementById("upload-btn");
  if (uploadBtn) uploadBtn.addEventListener("click", function () { input.click(); });

  // Cari + urut daftar aset (tampilan saja, data tetap dari server).
  var cari = document.getElementById("aset-cari");
  var urut = document.getElementById("aset-urut");
  var asetList = document.getElementById("aset-list");
  if (asetList && (cari || urut)) {
    // rows = urutan awal dari server; "Urutan bawaan" memulihkannya.
    var rows = Array.prototype.slice.call(asetList.querySelectorAll(".asset-row"));
    var kosong = document.getElementById("aset-kosong");
    var applyFilter = function () {
      var q = cari ? cari.value.toLowerCase() : "";
      var tampil = 0;
      rows.forEach(function (row) {
        var nama = (row.getAttribute("data-name") || "").toLowerCase();
        var cocok = !q || nama.indexOf(q) !== -1;
        row.style.display = cocok ? "" : "none";
        if (cocok) tampil++;
      });
      if (kosong) kosong.hidden = tampil !== 0;
      var urutan = rows;
      if (urut && urut.value) {
        urutan = rows.slice().sort(function (a, b) {
          var cmp = (a.getAttribute("data-name") || "").localeCompare(
            b.getAttribute("data-name") || "", "id");
          return urut.value === "za" ? -cmp : cmp;
        });
      }
      urutan.forEach(function (row) { asetList.appendChild(row); });
    };
    if (cari) cari.addEventListener("input", applyFilter);
    if (urut) urut.addEventListener("change", applyFilter);
  }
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

  var queue = [];
  var running = false;

  function enqueue(files) {
    Array.prototype.forEach.call(files, function (file) {
      var item = makeItem(file);
      queue.push({ file: file, item: item });
    });
    runQueue();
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
    uploadFile(next.file, next.item).then(function () {
      running = false;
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
    var saved = null;
    try { saved = window.localStorage.getItem(key); } catch (e) { /* abaikan */ }
    var fresh = function () {
      var folderID = folderSelect && folderSelect.value
        ? parseInt(folderSelect.value, 10) : null;
      return api("POST", "/api/aset/upload/init",
        JSON.stringify({ jenis: jenis, nama: file.name, ukuran: file.size, folder_id: folderID }),
        { "Content-Type": "application/json" }).then(function (r) {
        if (r.status !== 200) throw new Error(r.data.error || "Upload ditolak server.");
        try { window.localStorage.setItem(key, r.data.id); } catch (e) { /* abaikan */ }
        return r.data;
      });
    };
    if (!saved) return fresh();
    return api("GET", "/api/aset/upload/" + saved).then(function (r) {
      // Sesi selesai tapi asetnya sudah dihapus/ditolak probe:
      // mulai upload baru, bukan error.
      if (r.status === 200 && r.data.selesai && !r.data.aset_id) {
        try { window.localStorage.removeItem(key); } catch (e) { /* abaikan */ }
        return fresh();
      }
      // Sesi hidup (belum selesai, atau sudah complete ber-aset_id).
      if (r.status === 200 && r.data.ukuran === file.size) return r.data;
      try { window.localStorage.removeItem(key); } catch (e) { /* abaikan */ }
      return fresh();
    }, fresh);
  }

  function uploadFile(file, item) {
    var key = storageKey(file);
    setProgress(item, 0, file.size, "Mulai…");
    return initOrResume(file).then(function (sess) {
      if (sess.aset_id) {
        // File yang sama sudah selesai diupload sebelumnya.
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
            // Offset server yang benar; sesuaikan lalu lanjut.
            // Offset yang maju berarti koneksi sebenarnya jalan:
            // hitungan kegagalan direset.
            if (r.data.offset > offset) failures = 0;
            offset = r.data.offset;
            return sendChunk();
          }
          throw new Error(r.data.error || "Chunk ditolak server.");
        }, function () {
          // Koneksi putus: tanya offset server lalu resume.
          failures++;
          if (failures > 10) {
            throw new Error("Koneksi putus terus. Seret file yang sama lagi untuk melanjutkan upload.");
          }
          setProgress(item, offset, file.size, "Koneksi putus, mencoba lanjut…");
          return sleep(2000).then(function () {
            return api("GET", "/api/aset/upload/" + sess.id).then(function (r) {
              if (r.status === 200 && typeof r.data.offset === "number") {
                // Chunk yang responsnya hilang ternyata sampai:
                // offset maju = kemajuan, bukan kegagalan beruntun.
                // Uplink lambat yang tiap chunk-nya putus di respons
                // tapi datanya sampai tidak boleh menyerah.
                if (r.data.offset > offset) failures = 0;
                offset = r.data.offset;
                setProgress(item, offset, file.size);
              }
              return sendChunk();
            }, sendChunk);
          });
        });
      }

      // complete idempotent di server: retry aman. Respons yang
      // hilang di jaringan dicek lewat status sesi (aset_id), bukan
      // langsung menyerah / upload ulang.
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
  // supaya badge/pemberitahuan penolakan tampil. Batas 10 menit;
  // lewat itu user bisa muat ulang sendiri (status MEMPROSES tampil).
  function waitProbe(assetID, item, key) {
    var deadline = Date.now() + 10 * 60 * 1000;
    function poll() {
      return api("GET", "/api/aset/" + assetID).then(function (r) {
        if (r.status === 404) {
          // Ditolak probe: sesi selesai tidak mengembalikan aset
          // lagi, kunci resume dibuang supaya seret ulang = upload baru.
          if (key) { try { window.localStorage.removeItem(key); } catch (e) { /* abaikan */ } }
          item.li.classList.add("upload-error");
          item.status.textContent = "File ditolak sesudah diperiksa. Alasannya tampil di atas daftar aset.";
          return sleep(1200).then(reload);
        }
        if (r.data.probe_status === "memproses" && r.data.alasan) {
          // Gagal probe transien (mis. ffmpeg belum terpasang): aset
          // dipertahankan; muat ulang supaya alasan + tombol Periksa
          // ulang tampil di daftar aset.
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
      // Buang banner galat/pesan lama dari URL: reload polos akan
      // menampilkan lagi pesan aksi sebelumnya di atas hasil upload.
      // Filter jenis/folder dipertahankan.
      var url = new URL(window.location.href);
      url.searchParams.delete("galat");
      url.searchParams.delete("pesan");
      if (url.href === window.location.href) window.location.reload();
      else window.location.assign(url.href);
    }
    return poll();
  }
})();
