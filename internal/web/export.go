package web

import (
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"budgetengine/internal/ui"
)

// Export writes a read-only copy of the site into out, for static hosting
// such as GitHub Pages under base (e.g. "/budget-engine/", or "/" for a
// root domain). Pages and API responses are produced by the real handlers,
// so the static site cannot drift from the live one:
//
//	<route>/index.html                 every page (overview, categories, products, calculator, API docs)
//	category/<id>/export.csv           CSV per category
//	api/v1/<path>.json                 every GET endpoint (index.json for /api/v1)
//	api/v1/categories/<id>/matrix.csv  matrix as CSV
//	static/                            CSS and JS; the caller adds budget.wasm + wasm_exec.js
//
// It returns the number of files written.
func (s *Server) Export(out, base string) (int, error) {
	if !strings.HasPrefix(base, "/") {
		base = "/" + base
	}
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}
	c, err := s.st.Load()
	if err != nil {
		return 0, err
	}
	s.static, s.generated = true, time.Now().UTC().Format("2006-01-02 15:04 UTC")
	defer func() { s.static, s.generated = false, "" }()
	h := s.Handler()

	n := 0
	write := func(rel string, b []byte) error {
		p := filepath.Join(out, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		n++
		return os.WriteFile(p, b, 0o644)
	}
	get := func(url string) ([]byte, error) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		if rec.Code != http.StatusOK {
			return nil, fmt.Errorf("export GET %s: status %d: %s", url, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
		return rec.Body.Bytes(), nil
	}

	// Pages.
	pages := []string{"/", "/calc", "/api"}
	for _, cat := range c.SortedCategories() {
		pages = append(pages, "/category/"+cat.ID)
	}
	for _, id := range sortedKeys(c.Products) {
		pages = append(pages, "/product/"+id)
	}
	for _, pg := range pages {
		b, err := get(pg)
		if err != nil {
			return n, err
		}
		if err := write(strings.TrimPrefix(pg+"/index.html", "/"), []byte(ui.Rewrite(string(b), base))); err != nil {
			return n, err
		}
	}
	for _, cat := range c.SortedCategories() {
		b, err := get("/category/" + cat.ID + "/export.csv")
		if err != nil {
			return n, err
		}
		if err := write("category/"+cat.ID+"/export.csv", b); err != nil {
			return n, err
		}
	}

	// API: every GET route, with path parameters expanded.
	ids := map[string][]string{
		"/categories/":   sortedKeys(c.Categories),
		"/products/":     sortedKeys(c.Products),
		"/requirements/": sortedKeys(c.Requirements),
		"/denominators/": sortedKeys(c.Denominators),
	}
	for _, rt := range apiRoutes {
		if rt.Method != http.MethodGet {
			continue
		}
		paths := []string{rt.Path}
		if i := strings.Index(rt.Path, "{"); i >= 0 {
			prefix := rt.Path[:i]
			param := rt.Path[i : strings.Index(rt.Path, "}")+1]
			paths = nil
			for _, id := range ids[prefix] {
				paths = append(paths, strings.Replace(rt.Path, param, id, 1))
			}
		}
		for _, p := range paths {
			b, err := get(apiBase + p)
			if err != nil {
				return n, err
			}
			file := p + ".json"
			switch {
			case p == "/":
				file = "/index.json"
			case strings.HasSuffix(p, ".json"):
				file = p
			}
			if err := write("api/v1"+file, b); err != nil {
				return n, err
			}
			if strings.HasSuffix(p, "/matrix") {
				csv, err := get(apiBase + p + "?format=csv")
				if err != nil {
					return n, err
				}
				if err := write("api/v1"+p+".csv", csv); err != nil {
					return n, err
				}
			}
		}
	}

	// Static assets, and .nojekyll so GitHub Pages serves files as they are.
	err = fs.WalkDir(ui.FS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := ui.FS.ReadFile(p)
		if err != nil {
			return err
		}
		return write(p, b)
	})
	if err != nil {
		return n, err
	}
	return n, write(".nojekyll", nil)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
