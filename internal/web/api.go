package web

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"budgetengine/internal/catalog"
	"budgetengine/internal/editor"
	"budgetengine/internal/engine"
	"budgetengine/internal/format"
)

// REST API under /api/v1. It reads from the synced SQLite database and writes
// through the same CUE edit/validate/rollback/sync path as the web forms. The
// embedded OpenAPI document is the contract and explains what the data means.

//go:embed api/openapi.json
var openapiJSON []byte

const apiBase = "/api/v1"

type apiRoute struct {
	Method, Path string // Path is relative to apiBase, as in the spec
	handler      func(*Server, http.ResponseWriter, *http.Request)
}

var apiRoutes = []apiRoute{
	{"GET", "/", (*Server).apiIndex},
	{"GET", "/openapi.json", (*Server).apiSpec},
	{"GET", "/catalog", (*Server).apiCatalog},
	{"GET", "/categories/{id}/matrix", (*Server).apiMatrix},
	{"GET", "/products", (*Server).apiListProducts},
	{"GET", "/products/{id}", (*Server).apiGetProduct},
	{"PUT", "/products/{id}", (*Server).apiPutProduct},
	{"DELETE", "/products/{id}", apiDelete(editor.Products, "id")},
	{"GET", "/products/{id}/history", (*Server).apiHistory},
	{"GET", "/categories", (*Server).apiListCategories},
	{"GET", "/categories/{id}", (*Server).apiGetCategory},
	{"PUT", "/categories/{id}", (*Server).apiPutCategory},
	{"DELETE", "/categories/{id}", apiDelete(editor.Categories, "id")},
	{"GET", "/denominators", (*Server).apiListDenominators},
	{"GET", "/denominators/{key}", (*Server).apiGetDenominator},
	{"PUT", "/denominators/{key}", (*Server).apiPutDenominator},
	{"DELETE", "/denominators/{key}", apiDelete(editor.Denominators, "key")},
	{"GET", "/requirements", (*Server).apiListRequirements},
	{"GET", "/requirements/{id}", (*Server).apiGetRequirement},
	{"PUT", "/requirements/{id}", (*Server).apiPutRequirement},
	{"DELETE", "/requirements/{id}", apiDelete(editor.Requirements, "id")},
	{"POST", "/quote", (*Server).apiQuote},
}

func (s *Server) registerAPI(mux *http.ServeMux) {
	for _, rt := range apiRoutes {
		h := rt.handler
		pattern := rt.Method + " " + apiBase + rt.Path
		if rt.Path == "/" {
			pattern += "{$}"
			mux.HandleFunc(rt.Method+" "+apiBase, func(w http.ResponseWriter, r *http.Request) { h(s, w, r) })
		}
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) { h(s, w, r) })
	}
	mux.HandleFunc(apiBase+"/", func(w http.ResponseWriter, r *http.Request) {
		apiErr(w, http.StatusNotFound, fmt.Sprintf("no endpoint %s %s; GET %s lists them all", r.Method, r.URL.Path, apiBase))
	})
}

// ---------------------------------------------------------------- helpers

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	enc.Encode(v)
}

func apiErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// decode reads one JSON value, rejecting unknown fields so a typo is an error
// rather than silently ignored data.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		msg := "invalid JSON: " + err.Error()
		if errors.Is(err, io.EOF) {
			msg = "request body is empty"
		}
		apiErr(w, http.StatusBadRequest, msg)
		return false
	}
	if dec.More() {
		apiErr(w, http.StatusBadRequest, "request body has data after the JSON value")
		return false
	}
	return true
}

func (s *Server) apiLoad(w http.ResponseWriter) (*catalog.Catalog, bool) {
	c, err := s.st.Load()
	if err != nil {
		apiErr(w, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	return c, true
}

// idRe (shared with the forms) validates product, offering, category and
// requirement ids; keyRe validates denominator keys.
var keyRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func validID(w http.ResponseWriter, re *regexp.Regexp, id string) bool {
	if !re.MatchString(id) {
		apiErr(w, http.StatusBadRequest, fmt.Sprintf("invalid id %q: must match %s", id, re))
		return false
	}
	return true
}

func csvSet(v string) map[string]bool {
	if v == "" {
		return nil
	}
	m := map[string]bool{}
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			m[s] = true
		}
	}
	return m
}

func listSet(l []string) map[string]bool {
	if len(l) == 0 {
		return nil
	}
	m := map[string]bool{}
	for _, s := range l {
		m[s] = true
	}
	return m
}

// match reports whether v passes an optional filter set.
func match(set map[string]bool, v string) bool { return set == nil || set[v] }

// ---------------------------------------------------------------- spec / index

type specOp struct {
	Tags        []string `json:"tags"`
	Summary     string   `json:"summary"`
	Description string   `json:"description"`
	Parameters  []struct {
		Ref         string `json:"$ref"`
		Name        string `json:"name"`
		In          string `json:"in"`
		Description string `json:"description"`
	} `json:"parameters"`
	RequestBody *struct {
		Content map[string]struct {
			Schema struct {
				Ref string `json:"$ref"`
			} `json:"schema"`
		} `json:"content"`
	} `json:"requestBody"`
}

type spec struct {
	Info struct {
		Title       string `json:"title"`
		Version     string `json:"version"`
		Description string `json:"description"`
		Workflow    string `json:"x-research-workflow"`
	} `json:"info"`
	Tags []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"tags"`
	Paths      map[string]map[string]specOp `json:"paths"`
	Components struct {
		Parameters map[string]struct {
			Name        string `json:"name"`
			In          string `json:"in"`
			Description string `json:"description"`
		} `json:"parameters"`
		Schemas map[string]struct {
			Example json.RawMessage `json:"example"`
		} `json:"schemas"`
	} `json:"components"`
}

var methodOrder = map[string]int{"get": 0, "post": 1, "put": 2, "delete": 3}

func loadSpec() (*spec, error) {
	var sp spec
	if err := json.Unmarshal(openapiJSON, &sp); err != nil {
		return nil, fmt.Errorf("embedded openapi.json: %w", err)
	}
	return &sp, nil
}

type endpoint struct {
	Method  string `json:"method"`
	Path    string `json:"path"`
	Summary string `json:"summary"`
}

func (sp *spec) endpoints() []endpoint {
	var out []endpoint
	for p, ops := range sp.Paths {
		for m, op := range ops {
			out = append(out, endpoint{strings.ToUpper(m), apiBase + p, op.Summary})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return methodOrder[strings.ToLower(out[i].Method)] < methodOrder[strings.ToLower(out[j].Method)]
	})
	return out
}

func (s *Server) apiSpec(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Write(openapiJSON)
}

func (s *Server) apiIndex(w http.ResponseWriter, r *http.Request) {
	sp, err := loadSpec()
	if err != nil {
		apiErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	offerings := 0
	for _, p := range c.Products {
		offerings += len(p.Offerings)
	}
	last, _ := s.st.LastSync()
	idx := map[string]any{
		"name":              sp.Info.Title,
		"version":           sp.Info.Version,
		"about":             sp.Info.Description,
		"research_workflow": sp.Info.Workflow,
		"counts": map[string]int{
			"denominators": len(c.Denominators), "categories": len(c.Categories),
			"products": len(c.Products), "offerings": offerings, "requirements": len(c.Requirements),
		},
		"last_sync": last,
		"openapi":   apiBase + "/openapi.json",
		"docs":      "/api",
		"endpoints": sp.endpoints(),
	}
	if s.static {
		idx["static_snapshot"] = map[string]any{
			"generated": s.generated,
			"note": "This is a read-only snapshot published from the CUE files in the repository. " +
				"Every GET endpoint is a file: append .json to its path (this index is /api/v1/index.json; " +
				"matrices are also available as .csv). PUT, DELETE and POST /quote need the local app (budget serve); " +
				"the site's Calculator page runs the same quote engine in the browser.",
		}
		idx["openapi"] = "openapi.json"
		idx["docs"] = "../../api/"
	}
	writeJSON(w, http.StatusOK, idx)
}

// ---------------------------------------------------------------- reads

func (s *Server) apiCatalog(w http.ResponseWriter, r *http.Request) {
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	last, _ := s.st.LastSync()
	writeJSON(w, http.StatusOK, map[string]any{
		"denominators": c.Denominators, "categories": c.Categories,
		"products": c.Products, "requirements": c.Requirements, "last_sync": last,
	})
}

type matrixPrice struct {
	catalog.Price
	Summary string `json:"summary"`
}

type apiMatrixRow struct {
	ProductID      string                 `json:"product_id"`
	ProductName    string                 `json:"product_name"`
	Vendor         string                 `json:"vendor"`
	Hosting        string                 `json:"hosting"`
	ResearchStatus string                 `json:"research_status"`
	LastVerified   string                 `json:"last_verified"`
	PricingURL     string                 `json:"pricing_url"`
	OfferingID     string                 `json:"offering_id"`
	OfferingName   string                 `json:"offering_name"`
	BaseMonthlyUSD float64                `json:"base_monthly_usd"`
	MinMonthlyUSD  *float64               `json:"min_monthly_usd,omitempty"`
	Billing        string                 `json:"billing"`
	Prices         map[string]matrixPrice `json:"prices"`
}

func (s *Server) apiMatrix(w http.ResponseWriter, r *http.Request) {
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	cat, found := c.Categories[r.PathValue("id")]
	if !found {
		apiErr(w, http.StatusNotFound, fmt.Sprintf("category %q not found", r.PathValue("id")))
		return
	}
	switch r.URL.Query().Get("format") {
	case "", "json":
	case "csv":
		s.exportCSV(w, r)
		return
	default:
		apiErr(w, http.StatusBadRequest, "format must be json or csv")
		return
	}
	denoms, rows := matrix(c, cat.ID)
	out := make([]apiMatrixRow, 0, len(rows))
	for _, row := range rows {
		p, o := row.Product, row.Offering
		mr := apiMatrixRow{
			ProductID: p.ID, ProductName: p.Name, Vendor: p.Vendor, Hosting: p.Hosting,
			ResearchStatus: p.Status, LastVerified: p.LastVerified, PricingURL: p.PricingURL,
			OfferingID: o.ID, OfferingName: o.Name, BaseMonthlyUSD: o.BaseMonthlyUSD,
			MinMonthlyUSD: o.MinMonthlyUSD, Billing: o.Billing, Prices: map[string]matrixPrice{},
		}
		for i, pr := range row.Cells {
			mr.Prices[denoms[i].Key] = matrixPrice{pr, format.Price(pr, denoms[i].Unit)}
		}
		out = append(out, mr)
	}
	writeJSON(w, http.StatusOK, map[string]any{"category": cat, "denominators": denoms, "rows": out})
}

func (s *Server) apiListProducts(w http.ResponseWriter, r *http.Request) {
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	q := r.URL.Query()
	hosting, status := csvSet(q.Get("hosting")), csvSet(q.Get("status"))
	out := []catalog.Product{}
	for _, p := range c.Products {
		if (q.Get("category") == "" || p.Category == q.Get("category")) && match(hosting, p.Hosting) && match(status, p.Status) {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiGetProduct(w http.ResponseWriter, r *http.Request) {
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	p, found := c.Products[r.PathValue("id")]
	if !found {
		apiErr(w, http.StatusNotFound, fmt.Sprintf("product %q not found", r.PathValue("id")))
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) apiHistory(w http.ResponseWriter, r *http.Request) {
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if _, found := c.Products[id]; !found {
		apiErr(w, http.StatusNotFound, fmt.Sprintf("product %q not found", id))
		return
	}
	snaps, err := s.st.History(id)
	if err != nil {
		apiErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	sort.SliceStable(snaps, func(i, j int) bool { return snaps[i].FirstSeen < snaps[j].FirstSeen })
	writeJSON(w, http.StatusOK, nonNilSlice(snaps))
}

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

type apiCategoryDetail struct {
	catalog.Category
	DenominatorsDetail []catalog.Denominator `json:"denominators_detail"`
	Products           []string              `json:"products"`
	Requirements       []string              `json:"requirements"`
	Coverage           struct {
		Cells   int `json:"cells"`
		Unknown int `json:"unknown"`
	} `json:"coverage"`
	ChangeSummary string `json:"change_summary,omitempty"`
}

func categoryDetail(c *catalog.Catalog, cat catalog.Category) apiCategoryDetail {
	d := apiCategoryDetail{Category: cat, DenominatorsDetail: c.DenominatorsOf(cat.ID), Products: []string{}, Requirements: []string{}}
	for _, p := range c.ProductsIn(cat.ID) {
		d.Products = append(d.Products, p.ID)
	}
	for _, rq := range c.RequirementsIn(cat.ID) {
		d.Requirements = append(d.Requirements, rq.ID)
	}
	d.Coverage.Cells, d.Coverage.Unknown = catalog.Coverage(c, cat.ID)
	return d
}

func (s *Server) apiListCategories(w http.ResponseWriter, r *http.Request) {
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	out := []apiCategoryDetail{}
	for _, cat := range c.SortedCategories() {
		out = append(out, categoryDetail(c, cat))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiGetCategory(w http.ResponseWriter, r *http.Request) {
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	cat, found := c.Categories[r.PathValue("id")]
	if !found {
		apiErr(w, http.StatusNotFound, fmt.Sprintf("category %q not found", r.PathValue("id")))
		return
	}
	writeJSON(w, http.StatusOK, categoryDetail(c, cat))
}

func (s *Server) apiListDenominators(w http.ResponseWriter, r *http.Request) {
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	out := []catalog.Denominator{}
	for _, d := range c.Denominators {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiGetDenominator(w http.ResponseWriter, r *http.Request) {
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	d, found := c.Denominators[r.PathValue("key")]
	if !found {
		apiErr(w, http.StatusNotFound, fmt.Sprintf("denominator %q not found", r.PathValue("key")))
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) apiListRequirements(w http.ResponseWriter, r *http.Request) {
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	cat := r.URL.Query().Get("category")
	out := []catalog.Requirement{}
	for _, rq := range c.RequirementsIn("") {
		if cat == "" || rq.Category == cat {
			out = append(out, rq)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiGetRequirement(w http.ResponseWriter, r *http.Request) {
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	rq, found := c.Requirements[r.PathValue("id")]
	if !found {
		apiErr(w, http.StatusNotFound, fmt.Sprintf("requirement %q not found", r.PathValue("id")))
		return
	}
	writeJSON(w, http.StatusOK, rq)
}

// ---------------------------------------------------------------- writes

// putDone reloads the catalog after a successful write and responds with the
// stored entity: 201 when it is new, 200 when it replaced one.
func (s *Server) putDone(w http.ResponseWriter, existed bool, get func(*catalog.Catalog) any) {
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	status := http.StatusOK
	if !existed {
		status = http.StatusCreated
	}
	writeJSON(w, status, get(c))
}

func (s *Server) apiPutProduct(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(w, idRe, id) {
		return
	}
	var p catalog.Product
	if !decode(w, r, &p) {
		return
	}
	if p.ID != "" && p.ID != id {
		apiErr(w, http.StatusBadRequest, fmt.Sprintf("body id %q does not match path id %q", p.ID, id))
		return
	}
	p.ID = id
	if p.Vendor == "" {
		p.Vendor = p.Name
	}
	if p.Status == "" {
		p.Status = "draft"
	}
	if len(p.Offerings) == 0 {
		apiErr(w, http.StatusBadRequest, "a product needs at least one offering")
		return
	}
	for oid, o := range p.Offerings {
		if !idRe.MatchString(oid) {
			apiErr(w, http.StatusBadRequest, fmt.Sprintf("invalid offering id %q: must match %s", oid, idRe))
			return
		}
		if o.ID != "" && o.ID != oid {
			apiErr(w, http.StatusBadRequest, fmt.Sprintf("offering id %q does not match its key %q", o.ID, oid))
			return
		}
		o.ID = oid
		p.Offerings[oid] = o
	}
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	_, existed := c.Products[id]
	if err := s.saveProduct(c, p); err != nil {
		apiErr(w, statusOf(err), err.Error())
		return
	}
	s.putDone(w, existed, func(c *catalog.Catalog) any { return c.Products[id] })
}

func (s *Server) apiPutCategory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(w, idRe, id) {
		return
	}
	var cat catalog.Category
	if !decode(w, r, &cat) {
		return
	}
	if cat.ID != "" && cat.ID != id {
		apiErr(w, http.StatusBadRequest, fmt.Sprintf("body id %q does not match path id %q", cat.ID, id))
		return
	}
	cat.ID = id
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	for _, k := range cat.Denominators {
		if _, ok := c.Denominators[k]; !ok {
			apiErr(w, http.StatusUnprocessableEntity, fmt.Sprintf("unknown denominator %q: create it with PUT %s/denominators/%s first", k, apiBase, k))
			return
		}
	}
	_, existed := c.Categories[id]
	msg, err := s.saveCategory(c, cat)
	if err != nil {
		apiErr(w, statusOf(err), err.Error())
		return
	}
	s.putDone(w, existed, func(c *catalog.Catalog) any {
		d := categoryDetail(c, c.Categories[id])
		d.ChangeSummary = msg
		return d
	})
}

func (s *Server) apiPutDenominator(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if !validID(w, keyRe, key) {
		return
	}
	var d catalog.Denominator
	if !decode(w, r, &d) {
		return
	}
	if d.Key != "" && d.Key != key {
		apiErr(w, http.StatusBadRequest, fmt.Sprintf("body key %q does not match path key %q", d.Key, key))
		return
	}
	d.Key = key
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	_, existed := c.Denominators[key]
	if err := s.saveDenominator(d); err != nil {
		apiErr(w, statusOf(err), err.Error())
		return
	}
	s.putDone(w, existed, func(c *catalog.Catalog) any { return c.Denominators[key] })
}

func (s *Server) apiPutRequirement(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(w, idRe, id) {
		return
	}
	var rq catalog.Requirement
	if !decode(w, r, &rq) {
		return
	}
	if rq.ID != "" && rq.ID != id {
		apiErr(w, http.StatusBadRequest, fmt.Sprintf("body id %q does not match path id %q", rq.ID, id))
		return
	}
	rq.ID = id
	if rq.Usage == nil {
		rq.Usage = map[string]float64{}
	}
	for k, v := range rq.Usage {
		if v < 0 {
			apiErr(w, http.StatusBadRequest, fmt.Sprintf("usage %s must be >= 0 (leave it out to not evaluate it)", k))
			return
		}
	}
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	_, existed := c.Requirements[id]
	if err := s.saveRequirement(c, rq); err != nil {
		apiErr(w, statusOf(err), err.Error())
		return
	}
	s.putDone(w, existed, func(c *catalog.Catalog) any { return c.Requirements[id] })
}

func apiDelete(kind, param string) func(*Server, http.ResponseWriter, *http.Request) {
	return func(s *Server, w http.ResponseWriter, r *http.Request) {
		c, ok := s.apiLoad(w)
		if !ok {
			return
		}
		if err := s.remove(c, kind, r.PathValue(param)); err != nil {
			apiErr(w, statusOf(err), err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// ---------------------------------------------------------------- quote

type quoteRequest struct {
	Category    string             `json:"category"`
	Requirement string             `json:"requirement"`
	Usage       map[string]float64 `json:"usage"`
	BudgetUSD   *float64           `json:"budget_usd"`
	Filter      struct {
		Hosting        []string `json:"hosting"`
		ResearchStatus []string `json:"research_status"`
		Products       []string `json:"products"`
		FeasibleOnly   bool     `json:"feasible_only"`
	} `json:"filter"`
	Multipliers []float64 `json:"multipliers"`
}

const ranking = "Plans that fit first, then complete ones (no unknown terms among evaluated denominators), then cheapest total. " +
	"This narrows the field; it is not a recommendation. Check each plan's not_evaluated list and issues before deciding."

func (s *Server) apiQuote(w http.ResponseWriter, r *http.Request) {
	var req quoteRequest
	if !decode(w, r, &req) {
		return
	}
	c, ok := s.apiLoad(w)
	if !ok {
		return
	}
	usage := map[string]float64{}
	budget := req.BudgetUSD
	catID := req.Category
	if req.Requirement != "" {
		rq, found := c.Requirements[req.Requirement]
		if !found {
			apiErr(w, http.StatusNotFound, fmt.Sprintf("requirement %q not found", req.Requirement))
			return
		}
		if catID != "" && catID != rq.Category {
			apiErr(w, http.StatusBadRequest, fmt.Sprintf("requirement %s is in category %s, not %s", rq.ID, rq.Category, catID))
			return
		}
		catID = rq.Category
		for k, v := range rq.Usage {
			usage[k] = v
		}
		if budget == nil {
			budget = rq.MaxMonthlyUSD
		}
	}
	cat, found := c.Categories[catID]
	if catID == "" {
		apiErr(w, http.StatusBadRequest, "give a category or a requirement")
		return
	}
	if !found {
		apiErr(w, http.StatusNotFound, fmt.Sprintf("category %q not found", catID))
		return
	}
	tracked := map[string]bool{}
	for _, k := range cat.Denominators {
		tracked[k] = true
	}
	for k, v := range req.Usage {
		if !tracked[k] {
			apiErr(w, http.StatusBadRequest, fmt.Sprintf("usage %q is not a denominator of category %s (valid: %s)", k, cat.ID, strings.Join(cat.Denominators, ", ")))
			return
		}
		if v < 0 {
			apiErr(w, http.StatusBadRequest, fmt.Sprintf("usage %s must be >= 0 (leave it out to not evaluate it)", k))
			return
		}
		usage[k] = v
	}
	if budget != nil && *budget <= 0 {
		apiErr(w, http.StatusBadRequest, "budget_usd must be > 0")
		return
	}
	for _, m := range req.Multipliers {
		if m <= 0 {
			apiErr(w, http.StatusBadRequest, "multipliers must be > 0")
			return
		}
	}

	hosting, status, products := listSet(req.Filter.Hosting), listSet(req.Filter.ResearchStatus), listSet(req.Filter.Products)
	keep := func(p catalog.Product) bool {
		return match(hosting, p.Hosting) && match(status, p.Status) && match(products, p.ID)
	}
	quotes := []engine.Quote{}
	for _, q := range engine.Compare(c, cat.ID, usage, budget) {
		if !keep(c.Products[q.ProductID]) || (req.Filter.FeasibleOnly && !q.Feasible) {
			continue
		}
		for i := range q.Lines {
			if math.IsInf(q.Lines[i].Utilization, 0) { // limit 0 with usage > 0: JSON has no Inf
				q.Lines[i].Utilization = 0
			}
		}
		quotes = append(quotes, q)
	}
	notEval := []string{}
	for _, k := range cat.Denominators {
		if _, ok := usage[k]; !ok {
			notEval = append(notEval, k)
		}
	}
	resp := map[string]any{
		"category": cat.ID, "usage": usage, "not_evaluated": notEval,
		"ranking": ranking, "quotes": quotes,
	}
	if req.Requirement != "" {
		resp["requirement"] = req.Requirement
	}
	if budget != nil {
		resp["budget_usd"] = *budget
	}
	if len(req.Multipliers) > 0 {
		rows := []engine.ScaleRow{}
		for _, row := range engine.Scale(c, cat.ID, usage, req.Multipliers) {
			if keep(c.Products[row.ProductID]) {
				rows = append(rows, row)
			}
		}
		resp["scale"] = map[string]any{"multipliers": req.Multipliers, "rows": rows}
	}
	writeJSON(w, http.StatusOK, resp)
}

// ---------------------------------------------------------------- docs page

type docParam struct{ Name, In, Description string }

type docOp struct {
	Method, Path, Summary string
	Description           string
	Params                []docParam
	Example               string
}

type docTag struct {
	Name, Description string
	Ops               []docOp
}

func (s *Server) apiDocs(w http.ResponseWriter, r *http.Request) {
	sp, err := loadSpec()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	byTag := map[string][]docOp{}
	for _, ep := range sp.endpoints() {
		path := strings.TrimPrefix(ep.Path, apiBase)
		op := sp.Paths[path][strings.ToLower(ep.Method)]
		d := docOp{Method: ep.Method, Path: ep.Path, Summary: op.Summary, Description: op.Description}
		for _, p := range op.Parameters {
			if p.Ref != "" {
				ref := sp.Components.Parameters[strings.TrimPrefix(p.Ref, "#/components/parameters/")]
				p.Name, p.In, p.Description = ref.Name, ref.In, ref.Description
			}
			d.Params = append(d.Params, docParam{p.Name, p.In, p.Description})
		}
		if op.RequestBody != nil {
			ref := op.RequestBody.Content["application/json"].Schema.Ref
			if ex := sp.Components.Schemas[strings.TrimPrefix(ref, "#/components/schemas/")].Example; len(ex) > 0 {
				var v any
				json.Unmarshal(ex, &v)
				b, _ := json.MarshalIndent(v, "", "  ")
				d.Example = string(b)
			}
		}
		tag := "other"
		if len(op.Tags) > 0 {
			tag = op.Tags[0]
		}
		byTag[tag] = append(byTag[tag], d)
	}
	var tags []docTag
	for _, t := range sp.Tags {
		tags = append(tags, docTag{t.Name, t.Description, byTag[t.Name]})
	}
	s.render(w, r, "api", map[string]any{
		"Title": "API", "Spec": sp, "Tags": tags, "APIBase": apiBase,
	})
}
