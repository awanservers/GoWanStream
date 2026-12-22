// GoWanStream halaman Jadwal: tampilkan hanya field jenis jadwal
// yang dipilih (harian: jam + hari; sekali: tanggal + jam) di tiap
// form buat/edit. Tanpa JS semua field tetap tampil dan form tetap
// jalan; server hanya membaca field jenis yang dipilih.
(function () {
  "use strict";
  document.querySelectorAll("form").forEach(function (form) {
    var radios = form.querySelectorAll('input[name="jenis"]');
    var fields = form.querySelectorAll("[data-jenis-field]");
    if (!radios.length || !fields.length) return;
    function apply() {
      var selected = form.querySelector('input[name="jenis"]:checked');
      var kind = selected ? selected.value : "harian";
      fields.forEach(function (field) {
        field.hidden = field.getAttribute("data-jenis-field") !== kind;
      });
    }
    radios.forEach(function (radio) {
      radio.addEventListener("change", apply);
    });
    apply();
  });
})();
