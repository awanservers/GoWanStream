// GoWanStream halaman Koleksi + Live/Jadwal: konfirmasi hapus,
// modal buat/edit koleksi dengan pemilih aset + panel urutan
// terpilih (naik/turun/hapus), modal grup nama, modal judul.
// Urutan terpilih mengikuti urutan centang; server menerima id
// berurutan lewat hidden input video_id/audio_id.
(function () {
  "use strict";

  // Inti urutan terpilih (murni, dites playlist_js_test.mjs).
  function createOrder() {
    var ids = [];
    return {
      list: function () { return ids.slice(); },
      // Dobel DIPERTAHANKAN: playlist lama bisa berisi item yang
      // sama berkali-kali, edit lewat modal tidak boleh diam-diam
      // menyusutkannya jadi satu.
      set: function (next) {
        ids = [];
        (next || []).forEach(function (id) {
          if (id === null || id === undefined) return;
          id = String(id);
          if (id) ids.push(id);
        });
      },
      toggle: function (id, on) {
        id = String(id);
        if (on) {
          if (ids.indexOf(id) < 0) ids.push(id);
        } else {
          // Lepas centang membuang semua kemunculan item itu.
          ids = ids.filter(function (x) { return x !== id; });
        }
      },
      move: function (id, dir) {
        return this.moveAt(ids.indexOf(String(id)), dir);
      },
      moveAt: function (i, dir) {
        var j = i + dir;
        if (i < 0 || j < 0 || j >= ids.length) return false;
        var tmp = ids[i]; ids[i] = ids[j]; ids[j] = tmp;
        return true;
      },
      remove: function (id) {
        var i = ids.indexOf(String(id));
        if (i >= 0) ids.splice(i, 1);
      },
      removeAt: function (i) {
        if (i >= 0 && i < ids.length) ids.splice(i, 1);
      },
      clear: function () { ids = []; }
    };
  }
  if (typeof globalThis !== "undefined") {
    globalThis.KoleksiOrder = { createOrder: createOrder };
  }

  if (typeof document === "undefined") return;

  // Konfirmasi hapus (form data-confirm) — juga dipakai Live/Jadwal.
  document.querySelectorAll("form[data-confirm]").forEach(function (form) {
    form.addEventListener("submit", function (e) {
      if (!window.confirm(form.getAttribute("data-confirm"))) e.preventDefault();
    });
  });

  // Sort koleksi langsung terapkan.
  document.querySelectorAll("[data-auto-submit]").forEach(function (sel) {
    sel.addEventListener("change", function () {
      if (sel.form) sel.form.submit();
    });
  });

  function openDialog(dlg) {
    if (!dlg) return;
    if (typeof dlg.showModal === "function") {
      if (!dlg.open) dlg.showModal();
    } else {
      dlg.setAttribute("open", "");
    }
  }
  function closeDialog(dlg) {
    if (!dlg) return;
    if (typeof dlg.close === "function" && dlg.open) dlg.close();
    else dlg.removeAttribute("open");
  }
  document.querySelectorAll("dialog.modal").forEach(function (dlg) {
    dlg.querySelectorAll("[data-close]").forEach(function (btn) {
      btn.addEventListener("click", function () { closeDialog(dlg); });
    });
  });

  // ---------- pemilih aset satu sisi ----------
  function initPicker(section, fieldName) {
    if (!section) return null;
    var order = createOrder();
    var rows = Array.prototype.slice.call(section.querySelectorAll(".picker-row"));
    var byId = {};
    rows.forEach(function (row) { byId[row.getAttribute("data-id")] = row; });
    var listEl = section.querySelector("[data-order-list]");
    var countEl = section.querySelector("[data-order-count]");
    var emptyEl = section.querySelector("[data-order-empty]");
    var hiddenEl = section.querySelector("[data-hidden-inputs]");

    function render() {
      var ids = order.list();
      if (countEl) countEl.textContent = String(ids.length);
      if (emptyEl) emptyEl.hidden = ids.length > 0;
      if (listEl) {
        listEl.innerHTML = "";
        ids.forEach(function (id, i) {
          var row = byId[id];
          var li = document.createElement("li");
          li.className = "order-row";
          var num = document.createElement("span");
          num.className = "order-num";
          num.textContent = String(i + 1);
          var name = document.createElement("span");
          name.className = "order-name";
          name.textContent = row ? row.getAttribute("data-name") : id;
          name.title = name.textContent;
          var btns = document.createElement("span");
          btns.className = "order-btns";
          [["↑", -1, "Naikkan"], ["↓", 1, "Turunkan"]].forEach(function (cfg) {
            var b = document.createElement("button");
            b.type = "button";
            b.textContent = cfg[0];
            b.title = cfg[2];
            b.setAttribute("aria-label", cfg[2] + " " + name.textContent);
            b.disabled = (cfg[1] < 0 && i === 0) || (cfg[1] > 0 && i === ids.length - 1);
            b.addEventListener("click", function () {
              order.moveAt(i, cfg[1]);
              render();
            });
            btns.appendChild(b);
          });
          var del = document.createElement("button");
          del.type = "button";
          del.textContent = "×";
          del.title = "Hapus dari pilihan";
          del.setAttribute("aria-label", "Hapus " + name.textContent + " dari pilihan");
          del.addEventListener("click", function () {
            order.removeAt(i);
            syncChecks();
            render();
          });
          btns.appendChild(del);
          li.appendChild(num);
          li.appendChild(name);
          li.appendChild(btns);
          listEl.appendChild(li);
        });
      }
      if (hiddenEl) {
        hiddenEl.innerHTML = "";
        ids.forEach(function (id) {
          var input = document.createElement("input");
          input.type = "hidden";
          input.name = fieldName;
          input.value = id;
          hiddenEl.appendChild(input);
        });
      }
    }
    function syncChecks() {
      var ids = order.list();
      rows.forEach(function (row) {
        var box = row.querySelector("[data-pick]");
        if (box) box.checked = ids.indexOf(row.getAttribute("data-id")) >= 0;
      });
    }
    rows.forEach(function (row) {
      var box = row.querySelector("[data-pick]");
      if (!box) return;
      box.addEventListener("change", function () {
        order.toggle(row.getAttribute("data-id"), box.checked);
        render();
      });
    });

    // Filter folder/search/status.
    var folderSel = section.querySelector("[data-filter-folder]");
    var searchInput = section.querySelector("[data-filter-search]");
    var statusSel = section.querySelector("[data-filter-status]");
    function applyFilter() {
      var folder = folderSel ? folderSel.value : "";
      var q = searchInput ? searchInput.value.toLowerCase() : "";
      var status = statusSel ? statusSel.value : "";
      rows.forEach(function (row) {
        var show = true;
        if (folder !== "" && row.getAttribute("data-folder") !== folder) show = false;
        if (q && row.getAttribute("data-name").toLowerCase().indexOf(q) < 0) show = false;
        if (status === "sedang" && row.getAttribute("data-used") !== "1") show = false;
        if (status === "belum" && row.getAttribute("data-used") === "1") show = false;
        row.hidden = !show;
      });
    }
    [folderSel, statusSel].forEach(function (el) {
      if (el) el.addEventListener("change", applyFilter);
    });
    if (searchInput) searchInput.addEventListener("input", applyFilter);

    var allBox = section.querySelector("[data-pilih-semua]");
    if (allBox) {
      allBox.addEventListener("change", function () {
        rows.forEach(function (row) {
          if (row.hidden) return;
          order.toggle(row.getAttribute("data-id"), allBox.checked);
        });
        syncChecks();
        render();
      });
    }

    render();
    return {
      // Filter kembali bersih tiap modal dibuka ulang, supaya
      // sisa pencarian/filter sesi modal sebelumnya tidak
      // menyembunyikan item tanpa disadari.
      resetFilters: function () {
        if (folderSel) folderSel.value = "";
        if (searchInput) searchInput.value = "";
        if (statusSel) statusSel.value = "";
        if (allBox) allBox.checked = false;
        applyFilter();
      },
      set: function (ids) {
        order.set(ids);
        syncChecks();
        render();
      },
      clear: function () {
        order.clear();
        if (allBox) allBox.checked = false;
        syncChecks();
        render();
      }
    };
  }

  // ---------- modal koleksi video/muxing ----------
  var modal = document.getElementById("modal-koleksi");
  var form = document.getElementById("form-koleksi");
  var kind = modal ? modal.getAttribute("data-kind") : "";
  var isPickerKind = kind === "video" || kind === "muxing";
  var videoPicker = null, audioPicker = null;
  if (modal && isPickerKind) {
    videoPicker = initPicker(modal.querySelector('[data-picker="video"]'), "video_id");
    audioPicker = initPicker(modal.querySelector('[data-picker="audio"]'), "audio_id");
  }
  var modalTitle = document.getElementById("modal-koleksi-title");
  var modalSubmit = document.getElementById("modal-koleksi-submit");
  var nameInput = document.getElementById("koleksi-nama");

  function openCreate() {
    if (kind === "judul" || kind === "thumbnail") {
      openNameModal(null);
      return;
    }
    if (!modal || !form) return;
    form.action = "/playlist/buat";
    if (nameInput) nameInput.value = "";
    if (videoPicker) { videoPicker.resetFilters(); videoPicker.clear(); }
    if (audioPicker) { audioPicker.resetFilters(); audioPicker.clear(); }
    if (modalTitle) modalTitle.textContent = kind === "muxing" ? "Buat Muxing Playlist" : "Buat Video Playlist";
    if (modalSubmit) modalSubmit.textContent = kind === "muxing" ? "SIMPAN MUXING" : "SIMPAN PLAYLIST";
    openDialog(modal);
    if (nameInput) nameInput.focus();
  }
  function openEdit(card) {
    if (!modal || !form || !card) return;
    form.action = "/playlist/" + card.getAttribute("data-id") + "/ubah";
    if (nameInput) nameInput.value = card.getAttribute("data-name") || "";
    var vids = (card.getAttribute("data-video-ids") || "").split(",").filter(Boolean);
    var auds = (card.getAttribute("data-audio-ids") || "").split(",").filter(Boolean);
    if (videoPicker) { videoPicker.resetFilters(); videoPicker.set(vids); }
    if (audioPicker) { audioPicker.resetFilters(); audioPicker.set(auds); }
    if (modalTitle) modalTitle.textContent = kind === "muxing" ? "Edit Muxing Playlist" : "Edit Video Playlist";
    if (modalSubmit) modalSubmit.textContent = "SIMPAN PERUBAHAN";
    openDialog(modal);
  }
  document.querySelectorAll("[data-open-buat]").forEach(function (btn) {
    btn.addEventListener("click", openCreate);
  });
  document.querySelectorAll("[data-collection]").forEach(function (card) {
    var editBtn = card.querySelector("[data-edit]");
    if (editBtn) editBtn.addEventListener("click", function () { openEdit(card); });
    var renameBtn = card.querySelector("[data-rename]");
    if (renameBtn) renameBtn.addEventListener("click", function () { openNameModal(card); });
  });

  // ---------- modal nama grup judul/thumbnail ----------
  var nameModal = document.getElementById("modal-nama");
  var nameForm = document.getElementById("form-nama");
  var groupName = document.getElementById("grup-nama");
  var nameTitle = document.getElementById("modal-nama-title");
  var nameSubmit = document.getElementById("modal-nama-submit");
  function openNameModal(card) {
    if (!nameModal || !nameForm) return;
    var label = kind === "judul" ? "Grup Judul" : "Grup Thumbnail";
    if (card) {
      nameForm.action = "/playlist/" + card.getAttribute("data-id") + "/ubah";
      if (groupName) groupName.value = card.getAttribute("data-name") || "";
      if (nameTitle) nameTitle.textContent = "Ganti Nama " + label;
      if (nameSubmit) nameSubmit.textContent = "SIMPAN PERUBAHAN";
    } else {
      nameForm.action = "/playlist/buat";
      if (groupName) groupName.value = "";
      if (nameTitle) nameTitle.textContent = "Buat " + label;
      if (nameSubmit) nameSubmit.textContent = "SIMPAN";
    }
    openDialog(nameModal);
    if (groupName) groupName.focus();
  }

  // ---------- modal judul ----------
  var judulModal = document.getElementById("modal-judul");
  var judulForm = document.getElementById("form-judul");
  var judulTitle = document.getElementById("modal-judul-title");
  var judulText = document.getElementById("judul-teks");
  var judulDesc = document.getElementById("judul-deskripsi");
  var judulTag = document.getElementById("judul-tag");
  var charCount = judulModal ? judulModal.querySelector("[data-char-count]") : null;
  function updateCount() {
    if (charCount && judulText) {
      charCount.textContent = String(judulText.value.length) + "/100";
    }
  }
  if (judulText) judulText.addEventListener("input", updateCount);
  function openJudul(btn) {
    if (!judulModal || !judulForm) return;
    var base = judulForm.getAttribute("data-base") || judulForm.action;
    judulForm.setAttribute("data-base", base);
    if (btn) {
      judulForm.action = base + "/" + btn.getAttribute("data-id") + "/ubah";
      if (judulTitle) judulTitle.textContent = "Edit Judul";
      if (judulText) judulText.value = btn.getAttribute("data-judul") || "";
      if (judulDesc) judulDesc.value = btn.getAttribute("data-deskripsi") || "";
      if (judulTag) judulTag.value = btn.getAttribute("data-tag") || "";
    } else {
      judulForm.action = base;
      if (judulTitle) judulTitle.textContent = "Tambah Judul";
      if (judulText) judulText.value = "";
      if (judulDesc) judulDesc.value = "";
      if (judulTag) judulTag.value = "";
    }
    updateCount();
    openDialog(judulModal);
    if (judulText) judulText.focus();
  }
  document.querySelectorAll("[data-open-judul-baru]").forEach(function (btn) {
    btn.addEventListener("click", function () { openJudul(null); });
  });
  document.querySelectorAll("[data-edit-judul]").forEach(function (btn) {
    btn.addEventListener("click", function () { openJudul(btn); });
  });

  // Buka modal otomatis dari ?modal= (tautan dalam/screenshot).
  var openParam = modal ? modal.getAttribute("data-open") : "";
  if (openParam === "baru") {
    openCreate();
  } else if (openParam && openParam.indexOf("edit-") === 0) {
    var id = openParam.slice(5);
    var card = document.querySelector('[data-collection][data-id="' + id + '"]');
    if (card) {
      if (kind === "judul" || kind === "thumbnail") openNameModal(card);
      else openEdit(card);
    }
  } else if (openParam === "judul-baru") {
    openJudul(null);
  }
})();
