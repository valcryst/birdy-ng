(function () {
  var form = document.querySelector("form[data-filter-form]");
  if (!form) return;
  var nameInput = form.querySelector("[name=name]");
  var body = form.querySelector("[name=body]");
  var source = form.querySelector("[name=block]");
  var preview = document.querySelector("[data-filter-preview]");
  if ((!body && !source) || !preview) return;

  function block() {
    if (source) return source.value;
    var name = nameInput && nameInput.value.trim()
      ? nameInput.value.trim()
      : preview.getAttribute("data-name") || "";
    var text = body.value.replace(/^\n+/, "").replace(/\s+$/, "");
    // A source header always separates "filter" from the name, so an empty value means none.
    var before = preview.getAttribute("data-before-name");
    var after = before ? preview.getAttribute("data-after-name") : " ";
    var head = "filter" + (before || " ") + name + after + "{";
    return text ? head + "\n" + text + "\n}" : head + "\n}";
  }

  function render() {
    preview.textContent = block();
  }

  form.addEventListener("input", render);
  form.addEventListener("change", render);
})();
