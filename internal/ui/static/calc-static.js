// Static site only: the calculator page is exported without results. When
// the URL carries a query (category, req, u_*, budget), load the Go cost
// engine compiled to WebAssembly plus the catalog JSON, and render the same
// calculator template the live server uses.
(async () => {
  const query = location.search;
  if (!query) return; // plain category picker, already in the page

  const main = document.querySelector("main");
  // Asset URLs in this page were already rewritten for the site's base path.
  const script = document.querySelector('script[src$="static/calc-static.js"]');
  const base = script.getAttribute("src").replace(/static\/calc-static\.js$/, "");
  const status = document.createElement("p");
  status.className = "muted calc-loading";
  status.textContent = "Calculating in your browser…";
  main.prepend(status);

  try {
    const go = new Go();
    const [wasm, catalog] = await Promise.all([
      fetch(base + "static/budget.wasm").then((r) => r.arrayBuffer()),
      fetch(base + "api/v1/catalog.json").then((r) => r.text()),
    ]);
    const { instance } = await WebAssembly.instantiate(wasm, go.importObject);
    go.run(instance); // registers window.budgetCalc
    main.innerHTML = window.budgetCalc(catalog, query, base);
  } catch (err) {
    status.className = "alert err";
    status.textContent = "Could not run the calculator: " + err;
  }
})();
