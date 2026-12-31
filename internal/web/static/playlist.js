// GoWanStream halaman Koleksi + Live/Jadwal: konfirmasi hapus,
// modal buat/edit playlist wizard ber-tab (Pilih [Video] -> Lanjut
// -> Urutan ber-count -> Simpan; muxing tab Pilih dua kolom Video
// dan Audio; naik/turun/hapus di tab Urutan), modal grup
// nama, modal judul. Semua tab satu form: panel tersembunyi tetap
// di DOM, jadi checkbox/urutan/hidden input tidak hilang saat
// pindah tab dan Simpan mengirim semua field. Urutan terpilih
// mengikuti urutan centang; server menerima id berurutan lewat
// hidden input video_id/audio_id.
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
  // Label badge count tab Urutan: video "n", muxing
  // "n video • m audio" (murni, dites playlist_js_test.mjs).
  function urutanLabel(kind, videoCount, audioCount) {
    if (kind === "muxing") {
      return videoCount + " video • " + audioCount + " audio";
    }
    return String(videoCount);
  }

  // Validasi pilihan kosong sebelum Lanjut/Simpan (murni): pesan
  // sama dengan validasi server, plus sisi kosong yang harus
  // difokuskan di tab Pilih. Server tetap memvalidasi ulang; ini
  // hanya supaya modal tidak tertutup dan pilihan user tidak
  // hilang karena redirect galat.
  function validateSelection(kind, videoCount, audioCount) {
    if (!videoCount) {
      return {
        ok: false, tab: "pilih", side: "video",
        message: kind === "muxing"
          ? "Pilih minimal satu video untuk sisi video muxing."
          : "Pilih minimal satu video dulu."
      };
    }
    if (kind === "muxing" && !audioCount) {
      return {
        ok: false, tab: "pilih", side: "audio",
        message: "Pilih minimal satu audio untuk sisi audio muxing."
      };
    }
    return { ok: true, tab: "", side: "", message: "" };
  }
  // Kaki wizard per tab (murni): tab Pilih hanya Lanjut, tab
  // Urutan hanya Simpan; Batal selalu tampil di kedua tab.
  function wizardFoot(tab) {
    return { lanjut: tab !== "urutan", simpan: tab === "urutan" };
  }

  if (typeof globalThis !== "undefined") {
    globalThis.KoleksiOrder = {
      createOrder: createOrder,
      urutanLabel: urutanLabel,
      validateSelection: validateSelection,
      wizardFoot: wizardFoot
    };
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
  // Panel urutan sisi ini ada di tab Urutan (orderScope = modal),
  // bukan di dalam section pemilih; hidden input tetap di section
  // pemilih supaya ikut terkirim walau panelnya tersembunyi.
  function initPicker(section, fieldName, side, orderScope, onChange) {
    if (!section) return null;
    var order = createOrder();
    var rows = Array.prototype.slice.call(section.querySelectorAll(".picker-row"));
    var byId = {};
    rows.forEach(function (row) { byId[row.getAttribute("data-id")] = row; });
    var scope = orderScope || section;
    var listEl = scope.querySelector('[data-order-list="' + side + '"]');
    var countEl = scope.querySelector('[data-order-count="' + side + '"]');
    var emptyEl = scope.querySelector('[data-order-empty="' + side + '"]');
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
      if (onChange) onChange(ids.length);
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
      },
      count: function () { return order.list().length; }
    };
  }

  // ---------- modal playlist video/muxing ber-tab ----------
  var modal = document.getElementById("modal-koleksi");
  var form = document.getElementById("form-koleksi");
  // Jenis halaman: dari modal playlist, atau (judul/thumbnail,
  // modal playlist tidak dirender) hidden jenis modal nama.
  var jenisInput = document.querySelector('#form-nama input[name="jenis"]');
  var kind = modal ? modal.getAttribute("data-kind")
    : (jenisInput ? jenisInput.value : "");
  var isPickerKind = kind === "video" || kind === "muxing";
  var tabRoot = modal ? modal.querySelector("[data-tab-root]") : null;
  var urutanCount = modal ? modal.querySelector("[data-urutan-count]") : null;
  var modalError = modal ? modal.querySelector("[data-modal-error]") : null;
  var lanjutBtn = modal ? modal.querySelector("[data-wizard-lanjut]") : null;
  var modalSubmit = document.getElementById("modal-koleksi-submit");
  var videoPicker = null, audioPicker = null;

  function pickerCount(picker) { return picker ? picker.count() : 0; }
  // Badge count tab Urutan berubah langsung tiap pilih/hapus;
  // pesan kosong hilang begitu pilihan sudah lengkap.
  function syncUrutanCount() {
    if (urutanCount) {
      urutanCount.textContent = urutanLabel(kind,
        pickerCount(videoPicker), pickerCount(audioPicker));
    }
    if (modalError && !modalError.hidden &&
        validateSelection(kind, pickerCount(videoPicker),
          pickerCount(audioPicker)).ok) {
      modalError.hidden = true;
      modalError.textContent = "";
      tandaiKolomKosong("");
    }
  }
  function activatePlaylistTab(key) {
    if (!tabRoot) return;
    if (tabRoot._activateTab) { tabRoot._activateTab(key, false); return; }
    // shell.js belum jalan (mis. buka otomatis ?modal=): samakan
    // keadaan panel/tombol persis pola tab generik.
    tabRoot.querySelectorAll("[data-tab-panel]").forEach(function (p) {
      p.hidden = p.getAttribute("data-tab-panel") !== key;
    });
    tabRoot.querySelectorAll("[data-tab-btn]").forEach(function (b) {
      var on = b.getAttribute("data-tab-btn") === key;
      b.classList.toggle("active", on);
      b.setAttribute("aria-selected", on ? "true" : "false");
    });
    tabRoot.setAttribute("data-tab-aktif", key);
  }
  // Kaki wizard mengikuti tab aktif: Pilih = Batal + Lanjut,
  // Urutan = Batal + Simpan (Simpan tidak tampil di tab Pilih).
  function syncWizardFoot(tab) {
    var foot = wizardFoot(tab);
    if (lanjutBtn) lanjutBtn.hidden = !foot.lanjut;
    if (modalSubmit) modalSubmit.hidden = !foot.simpan;
  }
  // Penanda error di kolom yang kosong ("" = bersihkan semua).
  function tandaiKolomKosong(side) {
    if (!modal) return;
    modal.querySelectorAll("[data-picker]").forEach(function (sec) {
      sec.classList.toggle("picker-kosong",
        sec.getAttribute("data-picker") === side);
    });
  }
  function fokusKolomKosong(side) {
    if (!modal) return;
    var sec = modal.querySelector('[data-picker="' + side + '"]');
    if (!sec) return;
    // Checkbox pertama kolom itu: langsung bisa dicentang; daftar
    // kosong jatuh ke kotak cari kolomnya.
    var target = sec.querySelector("[data-pick]") ||
      sec.querySelector("[data-filter-search]");
    if (target && target.focus) target.focus();
  }
  // Validasi gagal: pesan jelas di modal, tetap/kembali ke tab
  // Pilih, kolom kosong ditandai + difokuskan (di HP fokus juga
  // menggulir kolom audio yang di bawah ke layar).
  function gagalValidasi(hasil) {
    if (modalError) {
      modalError.textContent = hasil.message;
      modalError.hidden = false;
    }
    activatePlaylistTab("pilih");
    syncWizardFoot("pilih");
    tandaiKolomKosong(hasil.side);
    fokusKolomKosong(hasil.side);
  }
  // Lanjut (dan klik tab Urutan, setara): hanya pindah bila
  // pilihan lengkap, supaya tidak bisa loncat ke Simpan kosong.
  function lanjutKeUrutan() {
    var hasil = validateSelection(kind, pickerCount(videoPicker),
      pickerCount(audioPicker));
    if (!hasil.ok) { gagalValidasi(hasil); return; }
    if (modalError) { modalError.hidden = true; modalError.textContent = ""; }
    tandaiKolomKosong("");
    activatePlaylistTab("urutan");
    syncWizardFoot("urutan");
    var tabBtn = tabRoot ?
      tabRoot.querySelector('[data-tab-btn="urutan"]') : null;
    if (tabBtn && tabBtn.focus) tabBtn.focus();
  }
  function resetModalState() {
    if (modalError) { modalError.hidden = true; modalError.textContent = ""; }
    tandaiKolomKosong("");
    activatePlaylistTab("pilih");
    syncWizardFoot("pilih");
  }
  if (modal && isPickerKind) {
    videoPicker = initPicker(modal.querySelector('[data-picker="video"]'),
      "video_id", "video", modal, syncUrutanCount);
    audioPicker = initPicker(modal.querySelector('[data-picker="audio"]'),
      "audio_id", "audio", modal, syncUrutanCount);
    syncUrutanCount();
  }
  // Simpan tanpa video/audio (mis. semua dihapus di tab Urutan):
  // jangan submit (redirect galat server akan menutup modal +
  // membuang pilihan); pesan di modal + kembali ke tab Pilih
  // dengan kolom kosong terfokus. Nama kosong tetap validasi
  // bawaan browser (field-nya selalu terlihat di atas tab).
  if (form && isPickerKind) {
    form.addEventListener("submit", function (e) {
      // Enter di input tab Pilih (nama/cari) memicu submit implisit:
      // perlakukan setara Lanjut, jangan loncat simpan melewati
      // tab Urutan. Submit asli hanya dari tab Urutan.
      if (!tabRoot || tabRoot.getAttribute("data-tab-aktif") !== "urutan") {
        e.preventDefault();
        lanjutKeUrutan();
        return;
      }
      var hasil = validateSelection(kind, pickerCount(videoPicker),
        pickerCount(audioPicker));
      if (hasil.ok) return;
      e.preventDefault();
      gagalValidasi(hasil);
    });
  }
  if (lanjutBtn && isPickerKind) {
    lanjutBtn.addEventListener("click", lanjutKeUrutan);
  }
  // Klik tab manual dijaga alurnya: tab Urutan setara tombol
  // Lanjut (validasi sama), tab Pilih selalu boleh kembali.
  // Capture di akar tab mendahului handler tab generik shell.js,
  // jadi aktivasi tanpa validasi tidak pernah terjadi.
  if (tabRoot && isPickerKind) {
    tabRoot.addEventListener("click", function (e) {
      var btn = e.target.closest ? e.target.closest("[data-tab-btn]") : null;
      if (!btn || !tabRoot.contains(btn)) return;
      e.stopPropagation();
      if (btn.getAttribute("data-tab-btn") === "urutan") {
        lanjutKeUrutan();
      } else {
        activatePlaylistTab("pilih");
        syncWizardFoot("pilih");
      }
    }, true);
  }
  var modalTitle = document.getElementById("modal-koleksi-title");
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
    resetModalState();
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
    resetModalState();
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
  // Halaman judul/thumbnail tidak merender modal playlist, jadi
  // penandanya dibaca dari modal nama.
  var openParamEl = modal || nameModal;
  var openParam = openParamEl ? openParamEl.getAttribute("data-open") : "";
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
