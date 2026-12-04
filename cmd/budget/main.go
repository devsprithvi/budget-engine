// Command budget is the Budget Engine CLI: vet and sync the CUE pricing
// catalog into SQLite, price requirements, and serve the web UI.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"budgetengine/internal/catalog"
	"budgetengine/internal/engine"
	"budgetengine/internal/format"
	"budgetengine/internal/store"
	"budgetengine/internal/web"
)

const usage = `budget: pricing catalog + cost engine

Usage:
  budget vet      [-root .]                 validate the CUE catalog, list issues
  budget sync     [-root .] [-db budget.db] validate, then load the catalog into SQLite
  budget calc     [-db budget.db] -req ID | -category ID [-u key=qty ...] [-budget USD]
  budget serve    [-root .] [-db budget.db] [-addr :8080] [-sync=true]
  budget export   [-root .] [-db budget.db] [-out dist] [-base /] [-wasm=true] [-serve 127.0.0.1:8090]
                  write a read-only static site (GitHub Pages); -base is the URL path it's served under
  budget scaffold [-root .] -category ID -id ID -name NAME [-vendor V] [-hosting H] [-url URL]

Quantities accept suffixes: 1.5k, 3M, 2B.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmds := map[string]func([]string) error{
		"vet": cmdVet, "sync": cmdSync, "calc": cmdCalc, "serve": cmdServe, "scaffold": cmdScaffold, "export": cmdExport,
	}
	run, ok := cmds[os.Args[1]]
	if !ok {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err := run(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func cmdVet(args []string) error {
	fs := flag.NewFlagSet("vet", flag.ExitOnError)
	root := fs.String("root", ".", "project root containing schema/, catalog/, requirements/")
	fs.Parse(args)
	c, hash, err := catalog.Load(*root)
	if err != nil {
		return err
	}
	return report(c, hash)
}

func report(c *catalog.Catalog, hash string) error {
	issues := catalog.Check(c, time.Now())
	errs := 0
	for _, i := range issues {
		fmt.Println(i)
		if i.Level == "error" {
			errs++
		}
	}
	offerings := 0
	for _, p := range c.Products {
		offerings += len(p.Offerings)
	}
	fmt.Printf("\ncatalog %s: %d categories, %d products, %d offerings, %d requirements; %d errors, %d warnings\n",
		hash, len(c.Categories), len(c.Products), offerings, len(c.Requirements), errs, len(issues)-errs)
	if errs > 0 {
		return errors.New("catalog has errors")
	}
	return nil
}

func syncCatalog(root, dbPath string, quiet bool) error {
	c, hash, err := catalog.Load(root)
	if err != nil {
		return err
	}
	if !quiet {
		if err := report(c, hash); err != nil {
			return err
		}
	} else {
		for _, i := range catalog.Check(c, time.Now()) {
			if i.Level == "error" {
				return fmt.Errorf("catalog has errors, run `budget vet`: %s", i)
			}
		}
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	res, err := st.Sync(c, hash)
	if err != nil {
		return err
	}
	fmt.Printf("synced %d products / %d offerings into %s", res.Products, res.Offerings, dbPath)
	if len(res.Changed) > 0 {
		fmt.Printf("; new or changed pricing: %s", strings.Join(res.Changed, ", "))
	}
	fmt.Println()
	return nil
}

func cmdSync(args []string) error {
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	root := fs.String("root", ".", "project root")
	db := fs.String("db", "budget.db", "SQLite database path")
	fs.Parse(args)
	return syncCatalog(*root, *db, false)
}

type kvFlags map[string]string

func (k kvFlags) String() string { return "" }
func (k kvFlags) Set(s string) error {
	key, val, ok := strings.Cut(s, "=")
	if !ok {
		return fmt.Errorf("want key=qty, got %q", s)
	}
	k[strings.TrimSpace(key)] = val
	return nil
}

func cmdCalc(args []string) error {
	fs := flag.NewFlagSet("calc", flag.ExitOnError)
	db := fs.String("db", "budget.db", "SQLite database path")
	req := fs.String("req", "", "requirement id to price")
	category := fs.String("category", "", "category to price ad-hoc usage against")
	budgetStr := fs.String("budget", "", "monthly budget in USD (overrides requirement)")
	sets := kvFlags{}
	fs.Var(sets, "u", "usage override key=qty (repeatable)")
	fs.Parse(args)

	st, err := store.Open(*db)
	if err != nil {
		return err
	}
	defer st.Close()
	c, err := st.Load()
	if err != nil {
		return err
	}
	if len(c.Categories) == 0 {
		return errors.New("database is empty: run `budget sync` first")
	}

	usage := map[string]float64{}
	var budget *float64
	cat := *category
	if *req != "" {
		r, ok := c.Requirements[*req]
		if !ok {
			return fmt.Errorf("unknown requirement %q", *req)
		}
		cat, budget = r.Category, r.MaxMonthlyUSD
		for k, v := range r.Usage {
			usage[k] = v
		}
		fmt.Printf("%s: %s\n", r.ID, r.Name)
	}
	if _, ok := c.Categories[cat]; !ok {
		return fmt.Errorf("pass -req or a valid -category (have: %s)", strings.Join(categoryIDs(c), ", "))
	}
	for k, v := range sets {
		q, err := format.ParseQty(v)
		if err != nil {
			return fmt.Errorf("-u %s: %w", k, err)
		}
		usage[k] = q
	}
	if *budgetStr != "" {
		b, err := format.ParseQty(*budgetStr)
		if err != nil {
			return err
		}
		budget = &b
	}

	var parts []string
	for _, d := range c.DenominatorsOf(cat) {
		if v, ok := usage[d.Key]; ok {
			parts = append(parts, fmt.Sprintf("%s=%s", d.Key, format.Qty(v)))
		} else {
			parts = append(parts, d.Key+"=(skip)")
		}
	}
	fmt.Printf("category %s · usage %s", cat, strings.Join(parts, " "))
	if budget != nil {
		fmt.Printf(" · budget %s", format.Money(*budget))
	}
	fmt.Println()
	fmt.Println()

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "#\tPRODUCT\tPLAN\tBASE\tVARIABLE\tTOTAL/MO\tSTATUS")
	for i, q := range engine.Compare(c, cat, usage, budget) {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", i+1, q.ProductName, q.OfferingName,
			format.Money(q.Base), format.Money(q.Variable), format.Money(q.Total), statusText(q))
	}
	return tw.Flush()
}

func statusText(q engine.Quote) string {
	var s []string
	if q.Feasible {
		s = append(s, "fits")
	} else {
		s = append(s, "DOES NOT FIT")
	}
	if q.OverBudget {
		s = append(s, "over budget")
	}
	if q.Status != "verified" {
		s = append(s, q.Status)
	}
	out := strings.Join(s, ", ")
	if len(q.Issues) > 0 {
		out += " (" + strings.Join(q.Issues, "; ") + ")"
	}
	return out
}

func categoryIDs(c *catalog.Catalog) []string {
	var ids []string
	for _, cat := range c.SortedCategories() {
		ids = append(ids, cat.ID)
	}
	return ids
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	root := fs.String("root", ".", "project root")
	db := fs.String("db", "budget.db", "SQLite database path")
	addr := fs.String("addr", "127.0.0.1:8080", "listen address")
	doSync := fs.Bool("sync", true, "sync the CUE catalog into the database at startup")
	fs.Parse(args)

	if *doSync {
		if err := syncCatalog(*root, *db, true); err != nil {
			return err
		}
	}
	st, err := store.Open(*db)
	if err != nil {
		return err
	}
	defer st.Close()
	srv := web.New(st, *root, func() error { return syncCatalog(*root, *db, true) })
	fmt.Printf("Budget Engine on http://%s\n", *addr)
	return srv.ListenAndServe(*addr)
}

func cmdExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	root := fs.String("root", ".", "project root")
	db := fs.String("db", "budget.db", "SQLite database path (its snapshots become the price history)")
	out := fs.String("out", "dist", "output directory")
	base := fs.String("base", "/", `URL path the site is served under, e.g. "/budget-engine/" for a GitHub project page`)
	wasm := fs.Bool("wasm", true, "build the in-browser calculator (needs the Go toolchain)")
	serve := fs.String("serve", "", "after exporting, preview the static site on this address, e.g. 127.0.0.1:8090")
	fs.Parse(args)

	// Only clear a directory that is empty or was written by a previous export.
	if entries, err := os.ReadDir(*out); err == nil && len(entries) > 0 {
		if _, err := os.Stat(filepath.Join(*out, ".nojekyll")); err != nil {
			return fmt.Errorf("%s is not empty and was not created by budget export; choose another -out", *out)
		}
		if err := os.RemoveAll(*out); err != nil {
			return err
		}
	}
	if err := syncCatalog(*root, *db, true); err != nil {
		return err
	}
	st, err := store.Open(*db)
	if err != nil {
		return err
	}
	defer st.Close()
	n, err := web.New(st, *root, func() error { return nil }).Export(*out, *base)
	if err != nil {
		return err
	}
	if *wasm {
		if err := buildWASM(*out); err != nil {
			return fmt.Errorf("in-browser calculator: %w (use -wasm=false to skip)", err)
		}
		n += 2
	}
	fmt.Printf("exported %d files to %s (base %s)\n", n, *out, *base)
	if *serve == "" {
		return nil
	}
	// Preview the export the way GitHub Pages serves it: files only, under base.
	prefix := "/" + strings.Trim(*base, "/")
	mux := http.NewServeMux()
	mux.Handle(strings.TrimSuffix(prefix, "/")+"/", http.StripPrefix(strings.TrimSuffix(prefix, "/"), http.FileServer(http.Dir(*out))))
	if prefix != "/" {
		mux.Handle("/{$}", http.RedirectHandler(prefix+"/", http.StatusFound))
	}
	fmt.Printf("previewing static site on http://%s%s/\n", *serve, strings.TrimSuffix(prefix, "/"))
	return (&http.Server{Addr: *serve, Handler: mux, ReadHeaderTimeout: 10 * time.Second}).ListenAndServe()
}

// buildWASM compiles cmd/wasm into out/static/budget.wasm and copies Go's
// wasm_exec.js loader next to it.
func buildWASM(out string) error {
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", filepath.Join(out, "static", "budget.wasm"), "./cmd/wasm")
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return err
	}
	for _, rel := range []string{"lib/wasm/wasm_exec.js", "misc/wasm/wasm_exec.js"} {
		if b, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(goroot)), rel)); err == nil {
			return os.WriteFile(filepath.Join(out, "static", "wasm_exec.js"), b, 0o644)
		}
	}
	return errors.New("wasm_exec.js not found in GOROOT")
}

func cmdScaffold(args []string) error {
	fs := flag.NewFlagSet("scaffold", flag.ExitOnError)
	root := fs.String("root", ".", "project root")
	category := fs.String("category", "", "category id")
	id := fs.String("id", "", "product id, e.g. launchdarkly")
	name := fs.String("name", "", "display name")
	vendor := fs.String("vendor", "", "vendor (defaults to name)")
	hosting := fs.String("hosting", "managed", "managed | cloud_provider | self_hosted | open_source")
	url := fs.String("url", "", "pricing page URL")
	fs.Parse(args)
	if *category == "" || *id == "" || *name == "" {
		return errors.New("-category, -id and -name are required")
	}
	if *vendor == "" {
		*vendor = *name
	}
	c, _, err := catalog.Load(*root)
	if err != nil {
		return err
	}
	src, err := catalog.ScaffoldProduct(c, *category, *id, *name, *vendor, *hosting, *url)
	if err != nil {
		return err
	}
	dir := filepath.Join(*root, "catalog", "products", *category)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, strings.ReplaceAll(*id, "-", "_")+".cue")
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists", path)
	}
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		return err
	}
	fmt.Println("wrote", path)
	return nil
}
