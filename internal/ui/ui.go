// Package ui holds the embedded templates and assets plus the rendering logic
// that does not need the database, so it is shared by the live server, the
// static site export and the in-browser (WebAssembly) calculator.
package ui

import (
	"embed"
	"fmt"
	"html"
	"html/template"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"budgetengine/internal/catalog"
	"budgetengine/internal/engine"
	"budgetengine/internal/format"
)

//go:embed templates/*.html static/*
var FS embed.FS

type Option struct{ Value, Label string }

// PriceModes are the choices of the price-term mode select in the product form.
var PriceModes = []Option{
	{"metered", "metered: flat rate per unit"},
	{"tiered", "metered: graduated tiers"},
	{"cap", "cap: included up to a limit"},
	{"unlimited", "unlimited: included, no limit"},
	{"unsupported", "unsupported: can't do it"},
	{"unknown", "unknown: not researched"},
}

// Funcs are the template helpers every page uses.
func Funcs() template.FuncMap {
	return template.FuncMap{
		"money": format.Money,
		"qty":   format.Qty,
		"price": format.Price,
		"pct": func(f float64) string {
			if math.IsInf(f, 0) {
				return "∞"
			}
			return fmt.Sprintf("%.0f%%", f*100)
		},
		"pctw":  func(f float64) float64 { return math.Min(f, 1) * 100 },
		"inc":   func(i int) int { return i + 1 },
		"mult":  func(m float64) string { return format.Qty(m) + "×" },
		"lower": strings.ToLower,
		"modes": func() []Option { return PriceModes },
		"opts":  func(s string) []string { return strings.Split(s, "|") },
		"join":  strings.Join,
		"md":    Markdown,
	}
}

// NumStr formats a number without exponent or trailing zeros, for CUE output.
func NumStr(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// ---------------------------------------------------------------- calculator

type Input struct {
	Denom catalog.Denominator
	Value string
}

// CalcData builds the calculator page from the catalog and the query string
// (category or req, u_<denominator> quantities, budget). A blank or absent
// quantity means "not evaluated", never 0.
func CalcData(c *catalog.Catalog, qs url.Values) map[string]any {
	data := map[string]any{"Title": "Calculator", "Categories": c.SortedCategories(), "Category": catalog.Category{}}

	catID := qs.Get("category")
	var req *catalog.Requirement
	if id := qs.Get("req"); id != "" {
		if rq, ok := c.Requirements[id]; ok {
			req = &rq
			catID = rq.Category
			data["Req"] = rq
		}
	}
	cat, found := c.Categories[catID]
	if !found {
		return data
	}
	data["Category"] = cat
	data["Requirements"] = c.RequirementsIn(cat.ID)

	var errs []string
	usage := map[string]float64{}
	var inputs []Input
	for _, d := range c.DenominatorsOf(cat.ID) {
		raw, has := qs["u_"+d.Key]
		val := ""
		switch {
		case has:
			val = raw[0]
		case req != nil:
			if v, ok := req.Usage[d.Key]; ok {
				val = format.Qty(v)
			}
		}
		inputs = append(inputs, Input{Denom: d, Value: val})
		if strings.TrimSpace(val) == "" {
			continue // blank = not evaluated, not 0
		}
		q, err := format.ParseQty(val)
		if err != nil {
			errs = append(errs, d.Key+": "+err.Error())
			continue
		}
		usage[d.Key] = q
	}
	data["Inputs"] = inputs

	var budget *float64
	budgetStr := qs.Get("budget")
	if !qs.Has("budget") && req != nil && req.MaxMonthlyUSD != nil {
		budgetStr = format.Qty(*req.MaxMonthlyUSD)
	}
	if budgetStr != "" {
		if b, err := format.ParseQty(budgetStr); err == nil {
			budget = &b
		} else {
			errs = append(errs, "budget: "+err.Error())
		}
	}
	data["Budget"] = budgetStr
	data["Errors"] = errs

	quotes := engine.Compare(c, cat.ID, usage, budget)
	data["Quotes"] = quotes
	data["Multipliers"] = engine.DefaultMultipliers
	data["Scale"] = engine.Scale(c, cat.ID, usage, engine.DefaultMultipliers)
	data["CUE"] = RequirementCUE(cat, c.DenominatorsOf(cat.ID), usage, budget)
	save := url.Values{"category": {cat.ID}, "budget": {budgetStr}}
	for _, in := range inputs {
		save.Set("u_"+in.Denom.Key, in.Value)
	}
	data["SaveURL"] = "/requirements/new?" + save.Encode()
	for _, q := range quotes {
		if q.Feasible && q.Complete && !q.OverBudget {
			data["Best"] = q
			break
		}
	}
	return data
}

// RequirementCUE renders calculator inputs as a requirements/*.cue entry so
// an ad-hoc calculation can be saved to the source of truth.
func RequirementCUE(cat catalog.Category, denoms []catalog.Denominator, usage map[string]float64, budget *float64) string {
	width := 0
	for _, d := range denoms {
		width = max(width, len(d.Key))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "package budget\n\nrequirements: \"my-%s\": {\n", strings.ReplaceAll(cat.ID, "_", "-"))
	fmt.Fprintf(&b, "\tname:     \"TODO describe this workload\"\n\tcategory: %q\n\tusage: {\n", cat.ID)
	for _, d := range denoms {
		v, ok := usage[d.Key]
		if !ok {
			fmt.Fprintf(&b, "\t\t// %s: not evaluated\n", d.Key)
			continue
		}
		fmt.Fprintf(&b, "\t\t%s:%s %s // %s\n", d.Key, strings.Repeat(" ", width-len(d.Key)), NumStr(v), d.Unit)
	}
	b.WriteString("\t}\n")
	if budget != nil {
		fmt.Fprintf(&b, "\tmax_monthly_usd: %g\n", *budget)
	}
	b.WriteString("}\n")
	return b.String()
}

// ---------------------------------------------------------------- static links

var linkRe = regexp.MustCompile(`(href|src|action)="(/[^"/][^"]*|/)"`)

// Rewrite makes root-relative links work in the static site served under
// base (e.g. "/budget-engine/" on GitHub Pages): page routes get a trailing
// slash (they are exported as <route>/index.html) and every link gets the
// base prefix. Files (with an extension), /static/ and /api/v1/ keep their
// path.
func Rewrite(page, base string) string {
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}
	return linkRe.ReplaceAllStringFunc(page, func(m string) string {
		sub := linkRe.FindStringSubmatch(m)
		attr, link := sub[1], html.UnescapeString(sub[2])
		path, rest := link, ""
		if i := strings.IndexAny(link, "?#"); i >= 0 {
			path, rest = link[:i], link[i:]
		}
		last := path[strings.LastIndex(path, "/")+1:]
		isFile := strings.Contains(last, ".")
		if path != "/" && !isFile && !strings.HasSuffix(path, "/") &&
			!strings.HasPrefix(path, "/static/") && !strings.HasPrefix(path, "/api/v1/") {
			path += "/"
		}
		return attr + `="` + html.EscapeString(base+strings.TrimPrefix(path, "/")+rest) + `"`
	})
}

// ---------------------------------------------------------------- markdown

var (
	mdBold = regexp.MustCompile(`\*\*(.+?)\*\*`)
	mdCode = regexp.MustCompile("`([^`]+)`")
	mdOL   = regexp.MustCompile(`^\d+\. `)
)

// Markdown renders the small subset used in the API spec's descriptions:
// ## headings, - and 1. lists, paragraphs, **bold** and `code`.
func Markdown(src string) template.HTML {
	inline := func(s string) string {
		s = html.EscapeString(s)
		s = mdCode.ReplaceAllString(s, "<code>$1</code>")
		return mdBold.ReplaceAllString(s, "<strong>$1</strong>")
	}
	var b strings.Builder
	list := ""
	closeList := func() {
		if list != "" {
			b.WriteString("</" + list + ">")
			list = ""
		}
	}
	openList := func(kind string) {
		if list != kind {
			closeList()
			b.WriteString("<" + kind + ">")
			list = kind
		}
	}
	var para []string
	flush := func() {
		if len(para) > 0 {
			b.WriteString("<p>" + inline(strings.Join(para, " ")) + "</p>")
			para = nil
		}
	}
	for _, line := range strings.Split(src, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == "":
			flush()
			closeList()
		case strings.HasPrefix(t, "## "):
			flush()
			closeList()
			b.WriteString("<h3>" + inline(t[3:]) + "</h3>")
		case strings.HasPrefix(t, "- "):
			flush()
			openList("ul")
			b.WriteString("<li>" + inline(t[2:]) + "</li>")
		case mdOL.MatchString(t):
			flush()
			openList("ol")
			b.WriteString("<li>" + inline(mdOL.ReplaceAllString(t, "")) + "</li>")
		default:
			closeList()
			para = append(para, t)
		}
	}
	flush()
	closeList()
	return template.HTML(b.String())
}
