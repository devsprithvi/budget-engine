package web

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"budgetengine/internal/catalog"
	"budgetengine/internal/editor"
	"budgetengine/internal/format"
)

// Forms edit the CUE source files (via the editor, which validates and rolls
// back), then re-sync the database. Form state is kept as strings so invalid
// input round-trips back to the user with the error.

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

const idHelp = "lowercase letters, digits, - and _ (e.g. upstash-redis)"

func numStr(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func optNumStr(p *float64) string {
	if p == nil {
		return ""
	}
	return numStr(*p)
}

// parseOpt parses an optional quantity; empty gives nil.
func parseOpt(s, what string, errs *[]string) *float64 {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	v, err := format.ParseQty(s)
	if err != nil {
		*errs = append(*errs, what+": "+err.Error())
		return nil
	}
	return &v
}

func parseReq(s, what string, errs *[]string) float64 {
	if strings.TrimSpace(s) == "" {
		*errs = append(*errs, what+" is required")
		return 0
	}
	v := parseOpt(s, what, errs)
	if v == nil {
		return 0
	}
	return *v
}

// indices returns the sorted numeric N of form keys matching prefix+N+suffix.
func indices(form url.Values, prefix, suffix string) []int {
	re := regexp.MustCompile("^" + regexp.QuoteMeta(prefix) + `(\d+)` + regexp.QuoteMeta(suffix) + "$")
	var out []int
	for k := range form {
		if m := re.FindStringSubmatch(k); m != nil {
			n, _ := strconv.Atoi(m[1])
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out
}

// saved redirects after a successful operation (which already re-synced).
func (s *Server) saved(w http.ResponseWriter, r *http.Request, to, msg string) {
	sep := "?"
	if strings.Contains(to, "?") {
		sep = "&"
	}
	http.Redirect(w, r, to+sep+"flash="+url.QueryEscape(msg), http.StatusSeeOther)
}

func fail(w http.ResponseWriter, r *http.Request, to, msg string) {
	http.Redirect(w, r, to+"?error="+url.QueryEscape(msg), http.StatusSeeOther)
}

// ================================================================ products

type tierForm struct{ UpTo, Rate string }

type priceForm struct {
	Mode, Free, Per, Rate, Limit, OnExceed, Note string
	Tiers                                        []tierForm
}

type priceRow struct {
	Prefix string
	Denom  catalog.Denominator
	P      priceForm
}

type offeringForm struct {
	Key, ID, Name, Base, Min, Billing, Notes, Features string
	Prices                                             []priceRow
}

type depForm struct{ Key, Product, Offering, Reason, Est string }

type productForm struct {
	IsNew                                                                 bool
	ID, Name, Vendor, Category, Hosting, URL, LastVerified, Status, Notes string
	Offerings                                                             []offeringForm
	Deps                                                                  []depForm
	BlankOffering                                                         offeringForm
	BlankDep                                                              depForm
	NextOffering, NextDep                                                 int
}

func priceToForm(p catalog.Price) priceForm {
	f := priceForm{Mode: p.Mode, OnExceed: p.OnExceed, Note: p.Note, Rate: optNumStr(p.RateUSD), Limit: optNumStr(p.Limit)}
	if f.Mode == "" {
		f.Mode = catalog.ModeUnknown
	}
	if p.Mode == catalog.ModeMetered {
		if p.Free != 0 {
			f.Free = numStr(p.Free)
		}
		if p.Per != 0 && p.Per != 1 {
			f.Per = numStr(p.Per)
		}
		if len(p.Tiers) > 0 {
			f.Mode = "tiered"
			for _, t := range p.Tiers {
				f.Tiers = append(f.Tiers, tierForm{UpTo: optNumStr(t.UpTo), Rate: numStr(t.RateUSD)})
			}
		}
	}
	return f
}

func offeringToForm(key string, o catalog.Offering, denoms []catalog.Denominator) offeringForm {
	of := offeringForm{Key: key, ID: o.ID, Name: o.Name, Base: numStr(o.BaseMonthlyUSD), Min: optNumStr(o.MinMonthlyUSD),
		Billing: o.Billing, Notes: o.Notes, Features: strings.Join(o.Features, ", ")}
	for _, d := range denoms {
		of.Prices = append(of.Prices, priceRow{Prefix: "o" + key + "." + d.Key, Denom: d, P: priceToForm(o.Denominators[d.Key])})
	}
	return of
}

func newProductForm(c *catalog.Catalog, category string) productForm {
	denoms := c.DenominatorsOf(category)
	pf := productForm{IsNew: true, Category: category, Hosting: "managed", Status: "draft",
		LastVerified: time.Now().Format("2006-01-02")}
	pf.Offerings = []offeringForm{offeringToForm("0", catalog.Offering{ID: "default", Name: "Default"}, denoms)}
	pf.Offerings[0].Base = "0"
	return withBlanks(pf, denoms)
}

func productToForm(c *catalog.Catalog, p catalog.Product) productForm {
	denoms := c.DenominatorsOf(p.Category)
	pf := productForm{ID: p.ID, Name: p.Name, Vendor: p.Vendor, Category: p.Category, Hosting: p.Hosting,
		URL: p.PricingURL, LastVerified: p.LastVerified, Status: p.Status, Notes: p.Notes}
	for i, o := range p.SortedOfferings() {
		pf.Offerings = append(pf.Offerings, offeringToForm(strconv.Itoa(i), o, denoms))
	}
	for i, d := range p.Dependencies {
		pf.Deps = append(pf.Deps, depForm{Key: strconv.Itoa(i), Product: d.Product, Offering: d.Offering, Reason: d.Reason, Est: optNumStr(d.EstMonthlyUSD)})
	}
	return withBlanks(pf, denoms)
}

// withBlanks adds the templates the page's JS clones for "add plan" / "add dependency".
func withBlanks(pf productForm, denoms []catalog.Denominator) productForm {
	pf.BlankOffering = offeringToForm("__O__", catalog.Offering{}, denoms)
	pf.BlankDep = depForm{Key: "__D__"}
	pf.NextOffering, pf.NextDep = len(pf.Offerings), len(pf.Deps)
	for _, o := range pf.Offerings {
		if n, err := strconv.Atoi(o.Key); err == nil && n >= pf.NextOffering {
			pf.NextOffering = n + 1
		}
	}
	for _, d := range pf.Deps {
		if n, err := strconv.Atoi(d.Key); err == nil && n >= pf.NextDep {
			pf.NextDep = n + 1
		}
	}
	return pf
}

func productFormFromRequest(form url.Values, denoms []catalog.Denominator) productForm {
	g := func(k string) string { return strings.TrimSpace(form.Get(k)) }
	pf := productForm{ID: g("id"), Name: g("name"), Vendor: g("vendor"), Category: g("category"), Hosting: g("hosting"),
		URL: g("pricing_url"), LastVerified: g("last_verified"), Status: g("status"), Notes: g("notes")}
	for _, i := range indices(form, "o", ".id") {
		key := strconv.Itoa(i)
		p := "o" + key + "."
		of := offeringForm{Key: key, ID: g(p + "id"), Name: g(p + "name"), Base: g(p + "base"), Min: g(p + "min"),
			Billing: g(p + "billing"), Notes: g(p + "notes"), Features: g(p + "features")}
		for _, d := range denoms {
			pp := p + d.Key
			pr := priceForm{Mode: g(pp + ".mode"), Free: g(pp + ".free"), Per: g(pp + ".per"), Rate: g(pp + ".rate"),
				Limit: g(pp + ".limit"), OnExceed: g(pp + ".on_exceed"), Note: g(pp + ".note")}
			for _, t := range indices(form, pp+".t", ".rate") {
				tp := fmt.Sprintf("%s.t%d.", pp, t)
				tf := tierForm{UpTo: g(tp + "up_to"), Rate: g(tp + "rate")}
				if tf.UpTo != "" || tf.Rate != "" {
					pr.Tiers = append(pr.Tiers, tf)
				}
			}
			of.Prices = append(of.Prices, priceRow{Prefix: pp, Denom: d, P: pr})
		}
		pf.Offerings = append(pf.Offerings, of)
	}
	for _, i := range indices(form, "dep", ".product") {
		p := fmt.Sprintf("dep%d.", i)
		df := depForm{Key: strconv.Itoa(i), Product: g(p + "product"), Offering: g(p + "offering"), Reason: g(p + "reason"), Est: g(p + "est")}
		if df != (depForm{Key: df.Key}) {
			pf.Deps = append(pf.Deps, df)
		}
	}
	return withBlanks(pf, denoms)
}

func priceFromForm(f priceForm, where string, errs *[]string) catalog.Price {
	p := catalog.Price{Mode: f.Mode, Note: f.Note}
	switch f.Mode {
	case catalog.ModeMetered, "tiered":
		p.Mode = catalog.ModeMetered
		if v := parseOpt(f.Free, where+" free", errs); v != nil {
			p.Free = *v
		}
		p.Per = 1
		if v := parseOpt(f.Per, where+" per", errs); v != nil {
			if *v <= 0 {
				*errs = append(*errs, where+": per must be greater than 0")
			}
			p.Per = *v
		}
		p.Limit = parseOpt(f.Limit, where+" limit", errs)
		if f.Mode == "tiered" {
			if len(f.Tiers) == 0 {
				*errs = append(*errs, where+": add at least one tier")
			}
			var prev *float64
			for i, t := range f.Tiers {
				last := i == len(f.Tiers)-1
				tier := catalog.Tier{RateUSD: parseReq(t.Rate, fmt.Sprintf("%s tier %d rate", where, i+1), errs)}
				tier.UpTo = parseOpt(t.UpTo, fmt.Sprintf("%s tier %d up to", where, i+1), errs)
				switch {
				case last && tier.UpTo != nil:
					*errs = append(*errs, where+": leave \"up to\" empty on the last tier (it covers everything beyond)")
				case !last && tier.UpTo == nil:
					*errs = append(*errs, fmt.Sprintf("%s: tier %d needs an \"up to\"", where, i+1))
				case tier.UpTo != nil && prev != nil && *tier.UpTo <= *prev:
					*errs = append(*errs, where+": tier \"up to\" values must increase")
				}
				if tier.UpTo != nil {
					prev = tier.UpTo
				}
				p.Tiers = append(p.Tiers, tier)
			}
		} else {
			rate := parseReq(f.Rate, where+" rate", errs)
			p.RateUSD = &rate
		}
	case catalog.ModeCap:
		limit := parseReq(f.Limit, where+" limit", errs)
		p.Limit = &limit
		p.OnExceed = f.OnExceed
		if p.OnExceed == "" {
			p.OnExceed = "blocked"
		}
	case catalog.ModeUnlimited, catalog.ModeUnsupported, catalog.ModeUnknown:
	default:
		*errs = append(*errs, where+": choose a pricing mode")
	}
	return p
}

func productFromForm(pf productForm) (catalog.Product, []string) {
	var errs []string
	if !idRe.MatchString(pf.ID) {
		errs = append(errs, "Product id: "+idHelp)
	}
	if pf.Name == "" {
		errs = append(errs, "Name is required")
	}
	if pf.Vendor == "" {
		pf.Vendor = pf.Name
	}
	if _, err := time.Parse("2006-01-02", pf.LastVerified); err != nil {
		errs = append(errs, "Last verified must be a date (YYYY-MM-DD)")
	}
	p := catalog.Product{ID: pf.ID, Name: pf.Name, Vendor: pf.Vendor, Category: pf.Category, Hosting: pf.Hosting,
		PricingURL: pf.URL, LastVerified: pf.LastVerified, Status: pf.Status, Notes: pf.Notes,
		Offerings: map[string]catalog.Offering{}}
	if len(pf.Offerings) == 0 {
		errs = append(errs, "Add at least one plan")
	}
	for i, of := range pf.Offerings {
		label := fmt.Sprintf("Plan %d", i+1)
		if of.ID != "" {
			label = "Plan " + of.ID
		}
		if !idRe.MatchString(of.ID) {
			errs = append(errs, label+" id: "+idHelp)
		} else if _, dup := p.Offerings[of.ID]; dup {
			errs = append(errs, label+": duplicate plan id")
		}
		o := catalog.Offering{ID: of.ID, Name: of.Name, Billing: of.Billing, Notes: of.Notes, Denominators: map[string]catalog.Price{}}
		if o.Name == "" {
			o.Name = of.ID
		}
		if v := parseOpt(of.Base, label+" base price", &errs); v != nil {
			o.BaseMonthlyUSD = *v
		}
		o.MinMonthlyUSD = parseOpt(of.Min, label+" minimum spend", &errs)
		for _, f := range strings.Split(of.Features, ",") {
			if f = strings.TrimSpace(f); f != "" {
				o.Features = append(o.Features, f)
			}
		}
		for _, pr := range of.Prices {
			o.Denominators[pr.Denom.Key] = priceFromForm(pr.P, label+" · "+pr.Denom.Key, &errs)
		}
		p.Offerings[o.ID] = o
	}
	for i, df := range pf.Deps {
		label := fmt.Sprintf("Dependency %d", i+1)
		if df.Product == "" || df.Reason == "" {
			errs = append(errs, label+": product and reason are required")
		}
		p.Dependencies = append(p.Dependencies, catalog.Dependency{Product: df.Product, Offering: df.Offering,
			Reason: df.Reason, EstMonthlyUSD: parseOpt(df.Est, label+" estimate", &errs)})
	}
	return p, errs
}

func (s *Server) renderProductForm(w http.ResponseWriter, r *http.Request, c *catalog.Catalog, pf productForm, errs []string) {
	title := "New product"
	if !pf.IsNew {
		title = "Edit " + pf.Name
	}
	s.render(w, r, "product_form", map[string]any{
		"Title": title, "F": pf, "Errors": errs, "Category": c.Categories[pf.Category],
		"Categories": c.SortedCategories(),
	})
}

func (s *Server) productNew(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	cat := r.URL.Query().Get("category")
	if _, found := c.Categories[cat]; !found {
		s.render(w, r, "product_form", map[string]any{"Title": "New product", "Pick": true, "Categories": c.SortedCategories()})
		return
	}
	s.renderProductForm(w, r, c, newProductForm(c, cat), nil)
}

func (s *Server) productEdit(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	p, found := c.Products[r.PathValue("id")]
	if !found {
		http.NotFound(w, r)
		return
	}
	s.renderProductForm(w, r, c, productToForm(c, p), nil)
}

func (s *Server) productSave(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	r.ParseForm()
	id := r.PathValue("id")
	isNew := id == ""
	cat := r.PostForm.Get("category")
	if !isNew {
		p, found := c.Products[id]
		if !found {
			http.NotFound(w, r)
			return
		}
		cat = p.Category
	}
	if _, found := c.Categories[cat]; !found {
		http.Error(w, "unknown category", http.StatusBadRequest)
		return
	}
	pf := productFormFromRequest(r.PostForm, c.DenominatorsOf(cat))
	pf.IsNew, pf.Category = isNew, cat
	if !isNew {
		pf.ID = id
	}
	p, errs := productFromForm(pf)
	if _, exists := c.Products[p.ID]; isNew && exists {
		errs = append(errs, fmt.Sprintf("Product id %q already exists", p.ID))
	}
	if len(errs) == 0 {
		err := s.saveProduct(c, p)
		if err == nil {
			s.saved(w, r, "/product/"+p.ID, "Saved "+p.Name)
			return
		}
		errs = append(errs, err.Error())
	}
	s.renderProductForm(w, r, c, pf, errs)
}

func (s *Server) productDelete(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	id := r.PathValue("id")
	p, found := c.Products[id]
	if !found {
		http.NotFound(w, r)
		return
	}
	if err := s.remove(c, editor.Products, id); err != nil {
		fail(w, r, "/product/"+id, err.Error())
		return
	}
	s.saved(w, r, "/category/"+p.Category, "Deleted "+p.Name)
}

// ================================================================ requirements

type usageRow struct {
	Denom catalog.Denominator
	Value string
}

type reqForm struct {
	IsNew                                   bool
	ID, Name, Category, Description, Budget string
	Usage                                   []usageRow
}

func (s *Server) renderReqForm(w http.ResponseWriter, r *http.Request, c *catalog.Catalog, rf reqForm, errs []string) {
	title := "New requirement"
	if !rf.IsNew {
		title = "Edit " + rf.Name
	}
	s.render(w, r, "requirement_form", map[string]any{"Title": title, "F": rf, "Errors": errs, "Category": c.Categories[rf.Category]})
}

func (s *Server) requirementNew(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	qs := r.URL.Query()
	cat := qs.Get("category")
	if _, found := c.Categories[cat]; !found {
		s.render(w, r, "requirement_form", map[string]any{"Title": "New requirement", "Pick": true, "Categories": c.SortedCategories()})
		return
	}
	rf := reqForm{IsNew: true, Category: cat, Budget: qs.Get("budget")}
	for _, d := range c.DenominatorsOf(cat) {
		v := qs.Get("u_" + d.Key)
		if q, err := format.ParseQty(v); err == nil && v != "" {
			v = numStr(q)
		}
		rf.Usage = append(rf.Usage, usageRow{Denom: d, Value: v})
	}
	s.renderReqForm(w, r, c, rf, nil)
}

func (s *Server) requirementEdit(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	rq, found := c.Requirements[r.PathValue("id")]
	if !found {
		http.NotFound(w, r)
		return
	}
	rf := reqForm{ID: rq.ID, Name: rq.Name, Category: rq.Category, Description: rq.Description, Budget: optNumStr(rq.MaxMonthlyUSD)}
	for _, d := range c.DenominatorsOf(rq.Category) {
		v := ""
		if q, ok := rq.Usage[d.Key]; ok {
			v = numStr(q)
		}
		rf.Usage = append(rf.Usage, usageRow{Denom: d, Value: v})
	}
	s.renderReqForm(w, r, c, rf, nil)
}

func (s *Server) requirementSave(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	r.ParseForm()
	g := func(k string) string { return strings.TrimSpace(r.PostForm.Get(k)) }
	id := r.PathValue("id")
	rf := reqForm{IsNew: id == "", ID: g("id"), Name: g("name"), Category: g("category"), Description: g("description"), Budget: g("budget")}
	if !rf.IsNew {
		old, found := c.Requirements[id]
		if !found {
			http.NotFound(w, r)
			return
		}
		rf.ID, rf.Category = id, old.Category
	}
	if _, found := c.Categories[rf.Category]; !found {
		http.Error(w, "unknown category", http.StatusBadRequest)
		return
	}
	var errs []string
	if !idRe.MatchString(rf.ID) {
		errs = append(errs, "Requirement id: "+idHelp)
	}
	if _, exists := c.Requirements[rf.ID]; rf.IsNew && exists {
		errs = append(errs, fmt.Sprintf("Requirement id %q already exists", rf.ID))
	}
	if rf.Name == "" {
		errs = append(errs, "Name is required")
	}
	rq := catalog.Requirement{ID: rf.ID, Name: rf.Name, Category: rf.Category, Description: rf.Description, Usage: map[string]float64{}}
	for _, d := range c.DenominatorsOf(rf.Category) {
		v := g("u_" + d.Key)
		rf.Usage = append(rf.Usage, usageRow{Denom: d, Value: v})
		if q := parseOpt(v, d.Key, &errs); q != nil {
			rq.Usage[d.Key] = *q // blank stays absent = not evaluated
		}
	}
	rq.MaxMonthlyUSD = parseOpt(rf.Budget, "Budget", &errs)
	if rq.MaxMonthlyUSD != nil && *rq.MaxMonthlyUSD == 0 {
		rq.MaxMonthlyUSD = nil
	}
	if len(errs) == 0 {
		err := s.saveRequirement(c, rq)
		if err == nil {
			s.saved(w, r, "/calc?req="+rq.ID, "Saved requirement "+rq.Name)
			return
		}
		errs = append(errs, err.Error())
	}
	s.renderReqForm(w, r, c, rf, errs)
}

func (s *Server) requirementDelete(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if err := s.remove(c, editor.Requirements, id); err != nil {
		fail(w, r, "/manage", err.Error())
		return
	}
	s.saved(w, r, "/manage", "Deleted requirement "+id)
}

// ================================================================ categories

type denomCheck struct {
	catalog.Denominator
	Checked bool
}

type catForm struct {
	IsNew                  bool
	ID, Name, Description  string
	Denoms                 []denomCheck
	Products, Requirements int
}

// catDenoms lists the selected denominators in their current order, then the rest.
func catDenoms(c *catalog.Catalog, selected []string) []denomCheck {
	var out []denomCheck
	seen := map[string]bool{}
	for _, k := range selected {
		if d, ok := c.Denominators[k]; ok && !seen[k] {
			out, seen[k] = append(out, denomCheck{d, true}), true
		}
	}
	var rest []string
	for k := range c.Denominators {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		out = append(out, denomCheck{c.Denominators[k], false})
	}
	return out
}

func (s *Server) renderCatForm(w http.ResponseWriter, r *http.Request, cf catForm, errs []string) {
	title := "New category"
	if !cf.IsNew {
		title = "Edit " + cf.Name
	}
	s.render(w, r, "category_form", map[string]any{"Title": title, "F": cf, "Errors": errs})
}

func (s *Server) categoryNew(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	s.renderCatForm(w, r, catForm{IsNew: true, Denoms: catDenoms(c, nil)}, nil)
}

func (s *Server) categoryEdit(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	cat, found := c.Categories[r.PathValue("id")]
	if !found {
		http.NotFound(w, r)
		return
	}
	s.renderCatForm(w, r, catForm{ID: cat.ID, Name: cat.Name, Description: cat.Description, Denoms: catDenoms(c, cat.Denominators),
		Products: len(c.ProductsIn(cat.ID)), Requirements: len(c.RequirementsIn(cat.ID))}, nil)
}

func (s *Server) categorySave(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	r.ParseForm()
	g := func(k string) string { return strings.TrimSpace(r.PostForm.Get(k)) }
	id := r.PathValue("id")
	cf := catForm{IsNew: id == "", ID: g("id"), Name: g("name"), Description: g("description")}
	if !cf.IsNew {
		cf.ID = id
	}
	selected := r.PostForm["denom"] // document order = current order, then new ones
	cf.Denoms = catDenoms(c, selected)
	var errs []string
	if !idRe.MatchString(cf.ID) {
		errs = append(errs, "Category id: "+idHelp)
	}
	_, exists := c.Categories[cf.ID]
	if cf.IsNew && exists {
		errs = append(errs, fmt.Sprintf("Category id %q already exists", cf.ID))
	}
	if cf.Name == "" {
		errs = append(errs, "Name is required")
	}
	if len(selected) == 0 {
		errs = append(errs, "Pick at least one denominator")
	}
	if len(errs) == 0 {
		cat := catalog.Category{ID: cf.ID, Name: cf.Name, Description: cf.Description, Denominators: selected}
		msg, err := s.saveCategory(c, cat)
		if err == nil {
			s.saved(w, r, "/category/"+cat.ID, msg)
			return
		}
		errs = append(errs, err.Error())
	}
	s.renderCatForm(w, r, cf, errs)
}

func (s *Server) categoryDelete(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if n, m := len(c.ProductsIn(id)), len(c.RequirementsIn(id)); n+m > 0 {
		fail(w, r, "/category/"+id+"/edit", fmt.Sprintf("Category still has %d products and %d requirements; delete those first.", n, m))
		return
	}
	if err := s.remove(c, editor.Categories, id); err != nil {
		fail(w, r, "/category/"+id+"/edit", err.Error())
		return
	}
	s.saved(w, r, "/manage", "Deleted category "+id)
}

// ================================================================ denominators

type denomForm struct {
	IsNew                               bool
	Key, Unit, Aggregation, Description string
	UsedBy                              []string
}

func (s *Server) renderDenomForm(w http.ResponseWriter, r *http.Request, df denomForm, errs []string) {
	title := "New denominator"
	if !df.IsNew {
		title = "Edit " + df.Key
	}
	s.render(w, r, "denominator_form", map[string]any{"Title": title, "F": df, "Errors": errs})
}

func usedBy(c *catalog.Catalog, key string) []string {
	var out []string
	for _, cat := range c.SortedCategories() {
		for _, k := range cat.Denominators {
			if k == key {
				out = append(out, cat.ID)
			}
		}
	}
	return out
}

func (s *Server) denominatorNew(w http.ResponseWriter, r *http.Request) {
	s.renderDenomForm(w, r, denomForm{IsNew: true, Aggregation: "monthly_total"}, nil)
}

func (s *Server) denominatorEdit(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	d, found := c.Denominators[r.PathValue("key")]
	if !found {
		http.NotFound(w, r)
		return
	}
	s.renderDenomForm(w, r, denomForm{Key: d.Key, Unit: d.Unit, Aggregation: d.Aggregation, Description: d.Description, UsedBy: usedBy(c, d.Key)}, nil)
}

func (s *Server) denominatorSave(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	r.ParseForm()
	g := func(k string) string { return strings.TrimSpace(r.PostForm.Get(k)) }
	key := r.PathValue("key")
	df := denomForm{IsNew: key == "", Key: g("key"), Unit: g("unit"), Aggregation: g("aggregation"), Description: g("description")}
	if !df.IsNew {
		df.Key = key
		df.UsedBy = usedBy(c, key)
	}
	var errs []string
	if !regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`).MatchString(df.Key) {
		errs = append(errs, "Key: lowercase letters, digits and _ (e.g. storage_gb)")
	}
	if _, exists := c.Denominators[df.Key]; df.IsNew && exists {
		errs = append(errs, fmt.Sprintf("Denominator %q already exists", df.Key))
	}
	if df.Unit == "" {
		errs = append(errs, "Unit is required")
	}
	if len(errs) == 0 {
		d := catalog.Denominator{Key: df.Key, Unit: df.Unit, Aggregation: df.Aggregation, Description: df.Description}
		err := s.saveDenominator(d)
		if err == nil {
			s.saved(w, r, "/manage", "Saved denominator "+d.Key)
			return
		}
		errs = append(errs, err.Error())
	}
	s.renderDenomForm(w, r, df, errs)
}

func (s *Server) denominatorDelete(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	key := r.PathValue("key")
	if cats := usedBy(c, key); len(cats) > 0 {
		fail(w, r, "/denominator/"+key+"/edit", "Still used by categories: "+strings.Join(cats, ", ")+". Remove it from them first.")
		return
	}
	var users []string
	for _, p := range c.Products {
		for _, o := range p.Offerings {
			if _, ok := o.Denominators[key]; ok {
				users = append(users, p.ID)
				break
			}
		}
	}
	for _, rq := range c.Requirements {
		if _, ok := rq.Usage[key]; ok {
			users = append(users, rq.ID)
		}
	}
	if len(users) > 0 {
		sort.Strings(users)
		fail(w, r, "/denominator/"+key+"/edit", "Still priced in: "+strings.Join(users, ", ")+". Remove it there first.")
		return
	}
	if err := s.remove(c, editor.Denominators, key); err != nil {
		fail(w, r, "/denominator/"+key+"/edit", err.Error())
		return
	}
	s.saved(w, r, "/manage", "Deleted denominator "+key)
}

// ================================================================ manage hub

func (s *Server) manage(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w)
	if !ok {
		return
	}
	type catRow struct {
		Category catalog.Category
		Products []catalog.Product
	}
	var cats []catRow
	for _, cat := range c.SortedCategories() {
		cats = append(cats, catRow{cat, c.ProductsIn(cat.ID)})
	}
	var dens []denomForm
	for _, k := range sortedDenomKeys(c) {
		d := c.Denominators[k]
		dens = append(dens, denomForm{Key: d.Key, Unit: d.Unit, Aggregation: d.Aggregation, Description: d.Description, UsedBy: usedBy(c, k)})
	}
	s.render(w, r, "manage", map[string]any{
		"Title": "Manage catalog", "Cats": cats, "Denoms": dens, "Requirements": c.RequirementsIn(""),
	})
}

func sortedDenomKeys(c *catalog.Catalog) []string {
	var out []string
	for k := range c.Denominators {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
