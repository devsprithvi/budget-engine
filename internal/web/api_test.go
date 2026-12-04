package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"budgetengine/internal/catalog"
	"budgetengine/internal/store"
)

// The OpenAPI document is the contract: every route must be documented and
// every documented operation must exist.
func TestSpecMatchesRoutes(t *testing.T) {
	sp, err := loadSpec()
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]bool{}
	for _, rt := range apiRoutes {
		key := strings.ToLower(rt.Method) + " " + rt.Path
		routes[key] = true
		if _, ok := sp.Paths[rt.Path][strings.ToLower(rt.Method)]; !ok {
			t.Errorf("route %s %s is not documented in openapi.json", rt.Method, rt.Path)
		}
	}
	for p, ops := range sp.Paths {
		for m, op := range ops {
			if !routes[m+" "+p] {
				t.Errorf("openapi.json documents %s %s but no route serves it", strings.ToUpper(m), p)
			}
			if op.Summary == "" {
				t.Errorf("%s %s has no summary", strings.ToUpper(m), p)
			}
		}
	}
}

// newTestServer copies the project's CUE sources into a temp dir and serves
// them, so writes never touch the real catalog.
func newTestServer(t *testing.T) (*httptest.Server, *Server) {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"schema", "catalog", "requirements"} {
		src := filepath.Join("..", "..", dir)
		filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(filepath.Join("..", ".."), p)
			b, _ := os.ReadFile(p)
			os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755)
			return os.WriteFile(filepath.Join(root, rel), b, 0o644)
		})
	}
	st, err := store.Open(filepath.Join(root, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sync := func() error {
		c, hash, err := catalog.Load(root)
		if err != nil {
			return err
		}
		_, err = st.Sync(c, hash)
		return err
	}
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	srv := New(st, root, sync)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, srv
}

func call(t *testing.T, ts *httptest.Server, method, path, body string) (int, map[string]any, string) {
	t.Helper()
	req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var m map[string]any
	json.Unmarshal(raw, &m)
	return res.StatusCode, m, string(raw)
}

func TestAPIEndToEnd(t *testing.T) {
	ts, _ := newTestServer(t)

	if code, m, _ := call(t, ts, "GET", "/api/v1", ""); code != 200 || m["about"] == "" || len(m["endpoints"].([]any)) < 20 {
		t.Fatalf("index: %d %v", code, m)
	}
	if code, m, _ := call(t, ts, "GET", "/api/v1/categories/cache/matrix", ""); code != 200 || len(m["rows"].([]any)) == 0 {
		t.Fatalf("matrix: %d", code)
	}

	// Partial usage: unspecified denominators are reported, not treated as 0.
	code, m, raw := call(t, ts, "POST", "/api/v1/quote", `{"category":"cache","usage":{"storage_gb":0.5},"multipliers":[1,10]}`)
	if code != 200 {
		t.Fatalf("quote: %d %s", code, raw)
	}
	if ne := m["not_evaluated"].([]any); len(ne) == 0 {
		t.Errorf("quote: expected not_evaluated denominators, got none")
	}
	if m["scale"] == nil {
		t.Errorf("quote: scale missing")
	}
	if code, _, _ := call(t, ts, "POST", "/api/v1/quote", `{"category":"cache","usage":{"storgae_gb":1}}`); code != 400 {
		t.Errorf("quote with typo key: want 400, got %d", code)
	}
	if code, _, _ := call(t, ts, "POST", "/api/v1/quote", `{"category":"cache","usag":{}}`); code != 400 {
		t.Errorf("quote with unknown field: want 400, got %d", code)
	}

	// Create a product, then break it: 422 and nothing written.
	prod := `{"name":"Test KV","category":"cache","hosting":"managed","pricing_url":"https://example.com/pricing",
	  "last_verified":"2026-12-04","offerings":{"payg":{"name":"PAYG","base_monthly_usd":0,"denominators":{
	  "storage_gb":{"mode":"metered","rate_usd":0.25},"requests":{"mode":"metered","rate_usd":0.2,"per":100000},
	  "bandwidth_gb":{"mode":"unknown"},"ops_per_sec":{"mode":"cap","limit":1000},"connections":{"mode":"unlimited"}}}}}`
	if code, m, raw := call(t, ts, "PUT", "/api/v1/products/test-kv", prod); code != 201 || m["status"] != "draft" || m["vendor"] != "Test KV" {
		t.Fatalf("create product: %d %s", code, raw)
	}
	if code, _, _ := call(t, ts, "PUT", "/api/v1/products/test-kv", prod); code != 200 {
		t.Errorf("replace product: want 200, got %d", code)
	}
	broken := strings.Replace(prod, `"connections":{"mode":"unlimited"}`, `"connectionz":{"mode":"unlimited"}`, 1)
	if code, _, raw := call(t, ts, "PUT", "/api/v1/products/test-kv", broken); code != 422 {
		t.Errorf("invalid product: want 422, got %d %s", code, raw)
	}
	if _, m, _ := call(t, ts, "GET", "/api/v1/products/test-kv", ""); m["offerings"].(map[string]any)["payg"].(map[string]any)["denominators"].(map[string]any)["connections"] == nil {
		t.Errorf("rollback: original product should be intact")
	}
	if code, _, _ := call(t, ts, "GET", "/api/v1/products/test-kv/history", ""); code != 200 {
		t.Errorf("history: %d", code)
	}

	// Requirements accept partial usage but reject foreign keys.
	if code, _, raw := call(t, ts, "PUT", "/api/v1/requirements/test-req", `{"name":"t","category":"cache","usage":{"requests":1000}}`); code != 201 {
		t.Errorf("partial requirement: want 201, got %d %s", code, raw)
	}
	if code, _, _ := call(t, ts, "PUT", "/api/v1/requirements/test-req", `{"name":"t","category":"cache","usage":{"mau":1}}`); code != 422 {
		t.Errorf("foreign usage key: want 422, got %d", code)
	}

	// Deletes: dependency blockers and not-found.
	if code, _, _ := call(t, ts, "DELETE", "/api/v1/categories/cache", ""); code != 409 {
		t.Errorf("delete used category: want 409, got %d", code)
	}
	if code, _, _ := call(t, ts, "DELETE", "/api/v1/products/test-kv", ""); code != 204 {
		t.Errorf("delete product: want 204, got %d", code)
	}
	if code, _, _ := call(t, ts, "DELETE", "/api/v1/products/test-kv", ""); code != 404 {
		t.Errorf("delete again: want 404, got %d", code)
	}
	if code, _, _ := call(t, ts, "GET", "/api/v1/nope", ""); code != 404 {
		t.Errorf("unknown endpoint: want 404, got %d", code)
	}
}

func TestExport(t *testing.T) {
	_, srv := newTestServer(t)
	out := t.TempDir()
	n, err := srv.Export(out, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"index.html", "calc/index.html", "api/index.html", ".nojekyll", "static/app.css", "static/calc-static.js",
		"category/cache/index.html", "category/cache/export.csv", "product/upstash-redis/index.html",
		"api/v1/index.json", "api/v1/openapi.json", "api/v1/catalog.json", "api/v1/categories/cache/matrix.json",
		"api/v1/categories/cache/matrix.csv", "api/v1/products/upstash-redis/history.json", "api/v1/denominators/storage_gb.json"} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	page, _ := os.ReadFile(filepath.Join(out, "category", "cache", "index.html"))
	for _, want := range []string{`href="/repo/static/app.css"`, `href="/repo/calc/?category=cache"`, `class="static"`} {
		if !strings.Contains(string(page), want) {
			t.Errorf("category page missing %s", want)
		}
	}
	if strings.Contains(string(page), `href="/category/`) {
		t.Errorf("category page has a link without the base path")
	}
	if srv.static {
		t.Errorf("server left in static mode after export")
	}
	t.Logf("exported %d files", n)
}