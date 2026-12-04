// Budget Engine form helpers: add/remove plans, tiers and dependencies, and
// show only the fields that matter for each pricing mode. Forms still submit
// as plain HTML; this only manages the repeating rows.
(function () {
  function addFromTemplate(tplId, containerId, placeholder) {
    var tpl = document.getElementById(tplId);
    var box = document.getElementById(containerId);
    if (!tpl || !box) return;
    var n = parseInt(box.dataset.next || "0", 10);
    box.dataset.next = n + 1;
    var html = tpl.innerHTML.split(placeholder).join(String(n));
    var wrap = document.createElement("div");
    wrap.innerHTML = html.trim();
    var el = wrap.firstElementChild;
    box.appendChild(el);
    var first = el.querySelector("input:not([disabled])");
    if (first) first.focus();
  }

  function addTier(tiers) {
    var n = parseInt(tiers.dataset.next || "0", 10);
    tiers.dataset.next = n + 1;
    var p = tiers.dataset.prefix + ".t" + n;
    var row = document.createElement("div");
    row.className = "tier";
    row.innerHTML =
      'up to <input name="' + p + '.up_to" class="n" placeholder="∞ last tier"> → $ ' +
      '<input name="' + p + '.rate" class="n" placeholder="rate"> ' +
      '<button type="button" class="x" data-remove=".tier" title="remove tier">✕</button>';
    tiers.insertBefore(row, tiers.querySelector("[data-add-tier]"));
    row.querySelector("input").focus();
  }

  document.addEventListener("click", function (e) {
    var t = e.target.closest("button");
    if (!t) return;
    if (t.dataset.add === "offering") addFromTemplate("tpl-offering", "offerings", "__O__");
    else if (t.dataset.add === "dep") addFromTemplate("tpl-dep", "deps", "__D__");
    else if (t.hasAttribute("data-add-tier")) addTier(t.closest(".f-tiers"));
    else if (t.dataset.remove) {
      var target = t.closest(t.dataset.remove);
      if (target && (t.dataset.remove !== ".offering" || confirm("Remove this plan?"))) target.remove();
    }
  });

  document.addEventListener("change", function (e) {
    if (!e.target.classList.contains("mode-select")) return;
    var row = e.target.closest(".price-row");
    row.dataset.mode = e.target.value;
    if (e.target.value === "tiered") {
      var tiers = row.querySelector(".f-tiers");
      if (tiers && !tiers.querySelector(".tier")) addTier(tiers);
    }
  });
})();
