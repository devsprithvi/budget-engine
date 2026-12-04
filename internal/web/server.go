// Package web serves the Budget Engine UI from templates embedded in the binary.
package web

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"sort"
	gosync "sync"
	"time"

	"budgetengine/internal/catalog"
	"budgetengine/internal/editor"
	"budgetengine/internal/format"
	"budgetengine/internal/store"
	"budgetengine/internal/ui"
)

type Server struct {
	st    *store.Store
	ed    *editor.Editor
	sync  func() error
	pages map[string]*template.Template
	mu    gosync.Mutex

	// static is set while exporting the read-only site: write controls are
	// hidden and the calculator runs in the browser.
	static    bool
	generated string
}

// New builds the UI server. root is the project root holding the CUE files
// the forms edit; sync re-loads them into the database.
func New(st *store.Store, root string, sync func() error) *Server {
	s := &Server{st: st, ed: editor.New(root), sync: sync, pages: map[string]*template.Template{}}
	for _, p := range []string{"dashboard", "category", "product", "calc", "api",
		"manage", "product_form", "requirement_form", "category_form", "denominator_form"} {
		s.pages[p] = template.Must(template.New("").Funcs(ui.Funcs()).ParseFS(ui.FS, "templates/layout.html", "templates/"+p+".html"))
	}
	return s
}

func (s *Server) ListenAndServe(addr string) error {
	return (&http.Server{Addr: addr, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}).ListenAndServe()
}

// Handler returns the UI and API routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.registerAPI(mux)
	mux.HandleFunc("GET /api", s.apiDocs)
	mux.Handle("GET /static/", http.FileServerFS(ui.FS))
	mux.HandleFunc("GET /{$}", s.dashboard)
	mux.HandleFunc("GET /category/{id}", s.category)
	mux.HandleFunc("GET /category/{id}/export.csv", s.exportCSV)
	mux.HandleFunc("GET /product/{id}", s.product)
	mux.HandleFunc("GET /calc", s.calc)
	mux.HandleFunc("POST /sync", s.resync)

	mux.HandleFunc("GET /manage", s.manage)
	mux.HandleFunc("GET /products/new", s.productNew)
	mux.HandleFunc("POST /products/new", s.productSave)
	mux.HandleFunc("GET /product/{id}/edit", s.productEdit)
	mux.HandleFunc("POST /product/{id}/edit", s.productSave)
	mux.HandleFunc("POST /product/{id}/delete", s.productDelete)
	mux.HandleFunc("GET /requirements/new", s.requirementNew)
	mux.HandleFunc("POST /requirements/new", s.requirementSave)
	mux.HandleFunc("GET /requirement/{id}/edit", s.requirementEdit)
	mux.HandleFunc("POST /requirement/{id}/edit", s.requirementSave)
	mux.HandleFunc("POST /requirement/{id}/delete", s.requirementDelete)
	mux.HandleFunc("GET /categories/new", s.categoryNew)
	mux.HandleFunc("POST /categories/new", s.categorySave)
	mux.HandleFunc("GET /category/{id}/edit", s.categoryEdit)
	mux.HandleFunc("POST /category/{id}/edit", s.categorySave)
	mux.HandleFunc("POST /category/{id}/delete", s.categoryDelete)
	mux.HandleFunc("GET /denominators/new", s.denominatorNew)
	mux.HandleFunc("POST /denominators/new", s.denominatorSave)
	mux.HandleFunc("GET /denominator/{key}/edit", s.denominatorEdit)
	mux.HandleFunc("POST /denominator/{key}/edit", s.denominatorSave)
	mux.HandleFunc("POST /denominator/{key}/delete", s.denominatorDelete)
	return mux
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, page string, data map[string]any) {
	data["Static"] = s.static
	data["Generated"] = s.generated
	data["Flash"] = r.URL.Query().Get("flash")
	if e := r.URL.Query().Get("error"); e != "" {
		data["FlashError"] = e
	}
	var buf bytes.Buffer
	if err := s.pages[page].ExecuteTemplate(&buf, "layout", data); err != nil {
		log.Printf("render %s: %v", page, err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}

func (s *Server) load(w http.ResponseWriter) (*catalog.Catalog, bool) {
	c, err := s.st.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return nil, false
	}
	return c, true
}

// ---------------------------------------------------------------- dashboard

type categoryStat struct {
	Category     catalog.Category
	Products     int
	Offerings    int
	Cells        int
	Unknown      int
	Coverage     float64
	Requirements int
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	var stats []categoryStat
	for _, cat := range c.SortedCategories() {
		st := categoryStat{Category: cat, Requirements: len(c.RequirementsIn(cat.ID))}
		for _, p := range c.ProductsIn(cat.ID) {
			st.Products++
			st.Offerings += len(p.Offerings)
		}
		st.Cells, st.Unknown = catalog.Coverage(c, cat.ID)
		if st.Cells > 0 {
			st.Coverage = float64(st.Cells-st.Unknown) / float64(st.Cells)
		}
		stats = append(stats, st)
	}
	last, _ := s.st.LastSync()
	issues := catalog.Check(c, time.Now())
	s.render(w, r, "dashboard", map[string]any{
		"Title":        "Overview",
		"Stats":        stats,
		"Requirements": c.RequirementsIn(""),
		"Categories":   c.Categories,
		"Issues":       issues,
		"LastSync":     last,
		"SyncError":    r.URL.Query().Get("sync_error"),
		"Synced":       r.URL.Query().Has("synced"),
	})
}

func (s *Server) resync(w http.ResponseWriter, r *http.Request) {
	if err := s.sync(); err != nil {
		http.Redirect(w, r, "/?sync_error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/?synced", http.StatusSeeOther)
}

// ---------------------------------------------------------------- category matrix

type matrixRow struct {
	Product  catalog.Product
	Offering catalog.Offering
	Cells    []catalog.Price
}

func matrix(c *catalog.Catalog, catID string) ([]catalog.Denominator, []matrixRow) {
	denoms := c.DenominatorsOf(catID)
	var rows []matrixRow
	for _, p := range c.ProductsIn(catID) {
		for _, o := range p.SortedOfferings() {
			row := matrixRow{Product: p, Offering: o}
			for _, d := range denoms {
				pr, ok := o.Denominators[d.Key]
				if !ok {
					pr = catalog.Price{Mode: catalog.ModeUnknown}
				}
				row.Cells = append(row.Cells, pr)
			}
			rows = append(rows, row)
		}
	}
	return denoms, rows
}

func (s *Server) category(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	cat, found := c.Categories[r.PathValue("id")]
	if !found {
		http.NotFound(w, r)
		return
	}
	denoms, rows := matrix(c, cat.ID)
	s.render(w, r, "category", map[string]any{
		"Title":        cat.Name,
		"Category":     cat,
		"Denoms":       denoms,
		"Rows":         rows,
		"Requirements": c.RequirementsIn(cat.ID),
	})
}

func (s *Server) exportCSV(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	cat, found := c.Categories[r.PathValue("id")]
	if !found {
		http.NotFound(w, r)
		return
	}
	denoms, rows := matrix(c, cat.ID)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-pricing.csv"`, cat.ID))
	cw := csv.NewWriter(w)
	head := []string{"product", "vendor", "plan", "base_monthly_usd", "status", "last_verified"}
	for _, d := range denoms {
		head = append(head, d.Key)
	}
	cw.Write(head)
	for _, row := range rows {
		rec := []string{row.Product.Name, row.Product.Vendor, row.Offering.Name,
			fmt.Sprint(row.Offering.BaseMonthlyUSD), row.Product.Status, row.Product.LastVerified}
		for i, pr := range row.Cells {
			rec = append(rec, format.Price(pr, denoms[i].Unit))
		}
		cw.Write(rec)
	}
	cw.Flush()
}

// ---------------------------------------------------------------- product

type historyEntry struct {
	store.Snapshot
	Changes []string
}

func (s *Server) product(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	p, found := c.Products[r.PathValue("id")]
	if !found {
		http.NotFound(w, r)
		return
	}
	snaps, err := s.st.History(p.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	units := map[string]string{}
	for k, d := range c.Denominators {
		units[k] = d.Unit
	}
	var hist []historyEntry
	prev := map[string]catalog.Offering{}
	for _, sn := range snaps {
		e := historyEntry{Snapshot: sn}
		if old, ok := prev[sn.OfferingID]; ok {
			e.Changes = diffOffering(old, sn.Offering, units)
		} else {
			e.Changes = []string{"first recorded"}
		}
		prev[sn.OfferingID] = sn.Offering
		hist = append(hist, e)
	}
	// newest first for display
	sort.SliceStable(hist, func(i, j int) bool { return hist[i].FirstSeen > hist[j].FirstSeen })

	s.render(w, r, "product", map[string]any{
		"Title":    p.Name,
		"Product":  p,
		"Category": c.Categories[p.Category],
		"Denoms":   c.DenominatorsOf(p.Category),
		"History":  hist,
		"Products": c.Products,
	})
}

func diffOffering(a, b catalog.Offering, units map[string]string) []string {
	var out []string
	if a.BaseMonthlyUSD != b.BaseMonthlyUSD {
		out = append(out, fmt.Sprintf("base %s → %s", format.Money(a.BaseMonthlyUSD), format.Money(b.BaseMonthlyUSD)))
	}
	keys := map[string]bool{}
	for k := range a.Denominators {
		keys[k] = true
	}
	for k := range b.Denominators {
		keys[k] = true
	}
	var sorted []string
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	for _, k := range sorted {
		pa, pb := format.Price(a.Denominators[k], units[k]), format.Price(b.Denominators[k], units[k])
		if pa != pb {
			out = append(out, fmt.Sprintf("%s: %s → %s", k, pa, pb))
		}
	}
	if len(out) == 0 {
		out = []string{"notes / metadata changed"}
	}
	return out
}

// ---------------------------------------------------------------- calculator

func (s *Server) calc(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	s.render(w, r, "calc", ui.CalcData(c, r.URL.Query()))
}