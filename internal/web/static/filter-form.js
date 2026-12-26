(function () {
  var form = document.querySelector("form[data-filter-form]");
  var source = form && form.querySelector("[name=block]");
  var preview = document.querySelector("[data-filter-preview]");
  if (!source || !preview) return;
  source.addEventListener("input", function () { preview.textContent = source.value; });
})();
