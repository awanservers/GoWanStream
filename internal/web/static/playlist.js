// GoWanStream halaman Playlist + Live: konfirmasi hapus dan
// seret-untuk-mengurutkan item playlist. Tanpa JS pun semua jalan:
// urutan diatur tombol naik/turun (form biasa).
(function () {
  "use strict";
  var script = document.currentScript;
  var csrf = script ? script.getAttribute("data-csrf") : "";

  // Konfirmasi hapus (form data-confirm).
  document.querySelectorAll("form[data-confirm]").forEach(function (form) {
    form.addEventListener("submit", function (e) {
      if (!window.confirm(form.getAttribute("data-confirm"))) e.preventDefault();
    });
  });

  // Drag item playlist: baris diseret, urutan baru dikirim sekali
  // saat dilepas. Dragover menggeser DOM langsung, jadi urutan asal
  // disimpan saat dragstart: drag batal (dragend tanpa drop, mis.
  // Esc atau lepas di luar baris) memulihkan urutan asal + nomor
  // posisi tanpa reload, dan kirim yang gagal juga memulihkan lalu
  // memberi pesan + muat ulang supaya tampilan tidak bohong
  // (respons hilang bisa berarti server sudah menyimpan).
  document.querySelectorAll(".playlist-items").forEach(function (list) {
    var dragged = null;
    var originalOrder = null; // baris sesuai urutan sebelum seret
    var dropped = false;      // drop terjadi; dragend sesudahnya jangan memulihkan
    var saving = false;       // kirim urutan sedang jalan; seret baru ditahan

    function rows() {
      return Array.prototype.slice.call(list.querySelectorAll("li[data-item]"));
    }
    function renumber() {
      rows().forEach(function (r, i) {
        var pos = r.querySelector(".item-pos");
        if (pos) pos.textContent = String(i + 1);
      });
    }
    function restoreOriginal() {
      if (!originalOrder) return;
      originalOrder.forEach(function (r) { list.appendChild(r); });
      renumber();
    }

    rows().forEach(function (row) {
      row.addEventListener("dragstart", function (e) {
        // Seret dari tombol/form bukan untuk mengurutkan.
        if (saving || e.target.closest("form, button, select, input, a, details")) {
          e.preventDefault();
          return;
        }
        dragged = row;
        dropped = false;
        originalOrder = rows();
        row.classList.add("dragging");
        e.dataTransfer.effectAllowed = "move";
        try { e.dataTransfer.setData("text/plain", row.getAttribute("data-item")); } catch (_) {}
      });
      row.addEventListener("dragend", function () {
        row.classList.remove("dragging");
        // Batal: tidak ada drop, server tidak berubah, jadi
        // kembalikan tampilan ke urutan asal. Sesudah drop,
        // hasil kirim yang menentukan (sukses tetap, gagal
        // memulihkan di catch), bukan dragend ini.
        if (dragged && !dropped) restoreOriginal();
        if (!dropped) originalOrder = null;
        dragged = null;
      });
      row.addEventListener("dragover", function (e) {
        if (!dragged || dragged === row) return;
        e.preventDefault();
        e.dataTransfer.dropEffect = "move";
        var rect = row.getBoundingClientRect();
        var after = e.clientY > rect.top + rect.height / 2;
        list.insertBefore(dragged, after ? row.nextSibling : row);
      });
      row.addEventListener("drop", function (e) {
        e.preventDefault();
        if (!dragged || dropped) return;
        dropped = true;
        saving = true;
        var body = new URLSearchParams();
        body.append("csrf_token", csrf);
        rows().forEach(function (r) {
          body.append("item_id", r.getAttribute("data-item"));
        });
        fetch("/playlist/" + list.getAttribute("data-playlist") + "/urutan", {
          method: "POST",
          headers: { "Content-Type": "application/x-www-form-urlencoded" },
          body: body.toString(),
          credentials: "same-origin"
        }).then(function (resp) {
          if (!resp.ok) throw new Error("gagal");
          // Nomor posisi ikut urutan baru tanpa muat ulang.
          renumber();
        }).catch(function () {
          restoreOriginal();
          window.alert("Urutan gagal disimpan. Halaman dimuat ulang supaya urutan kembali sesuai yang tersimpan di server.");
          window.location.reload();
        }).then(function () {
          saving = false;
          originalOrder = null;
          dropped = false;
        });
      });
    });
  });
})();
