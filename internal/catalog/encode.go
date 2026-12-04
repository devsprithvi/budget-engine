package catalog

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// The *CUE functions render an entity as a CUE struct literal, omitting
// defaults, for writing back into catalog files. Output is unformatted;
// callers run it through cue/format.

func cueStr(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimSpace(b.String())
}

func cueNum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func cueLabel(s string) string {
	for i, r := range s {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9') {
			return cueStr(s)
		}
	}
	return s
}

type fields struct{ b strings.Builder }

func (f *fields) add(name, value string) { f.b.WriteString(name + ": " + value + "\n") }
func (f *fields) str(name, v string)     { f.add(name, cueStr(v)) }
func (f *fields) optStr(name, v string) {
	if v != "" {
		f.str(name, v)
	}
}
func (f *fields) optNum(name string, v *float64) {
	if v != nil {
		f.add(name, cueNum(*v))
	}
}
func (f *fields) block() string { return "{\n" + f.b.String() + "}" }

func (p Price) cue() string {
	var parts []string
	add := func(k, v string) { parts = append(parts, k+": "+v) }
	add("mode", cueStr(p.Mode))
	switch p.Mode {
	case ModeMetered:
		if p.Free != 0 {
			add("free", cueNum(p.Free))
		}
		if p.Per != 0 && p.Per != 1 {
			add("per", cueNum(p.Per))
		}
		if len(p.Tiers) > 0 {
			var ts []string
			for _, t := range p.Tiers {
				s := "{"
				if t.UpTo != nil {
					s += "up_to: " + cueNum(*t.UpTo) + ", "
				}
				ts = append(ts, s+"rate_usd: "+cueNum(t.RateUSD)+"}")
			}
			add("tiers", "["+strings.Join(ts, ", ")+"]")
		} else if p.RateUSD != nil {
			add("rate_usd", cueNum(*p.RateUSD))
		}
		if p.Limit != nil {
			add("limit", cueNum(*p.Limit))
		}
	case ModeCap:
		if p.Limit != nil {
			add("limit", cueNum(*p.Limit))
		}
		if p.OnExceed != "" && p.OnExceed != "blocked" {
			add("on_exceed", cueStr(p.OnExceed))
		}
	}
	if p.Note != "" {
		add("note", cueStr(p.Note))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// ProductCUE renders a product. Denominators follow the category's order,
// then any extras alphabetically.
func ProductCUE(c *Catalog, p Product) string {
	var f fields
	f.str("name", p.Name)
	f.str("vendor", p.Vendor)
	f.str("category", p.Category)
	f.str("hosting", p.Hosting)
	f.str("pricing_url", p.PricingURL)
	f.str("last_verified", p.LastVerified)
	f.str("status", p.Status)
	f.optStr("notes", p.Notes)

	var ob strings.Builder
	ob.WriteString("{\n")
	for _, o := range p.SortedOfferings() {
		var of fields
		of.str("name", o.Name)
		of.add("base_monthly_usd", cueNum(o.BaseMonthlyUSD))
		of.optNum("min_monthly_usd", o.MinMonthlyUSD)
		if o.Billing != "" && o.Billing != "monthly" {
			of.str("billing", o.Billing)
		}
		of.optStr("notes", o.Notes)
		if len(o.Features) > 0 {
			var fs []string
			for _, s := range o.Features {
				fs = append(fs, cueStr(s))
			}
			of.add("features", "["+strings.Join(fs, ", ")+"]")
		}
		var df fields
		for _, k := range denomOrder(c, p.Category, o.Denominators) {
			df.add(cueLabel(k), o.Denominators[k].cue())
		}
		of.add("denominators", df.block())
		ob.WriteString(cueStr(o.ID) + ": " + of.block() + "\n")
	}
	ob.WriteString("}")
	f.add("offerings", ob.String())

	if len(p.Dependencies) == 0 {
		f.add("dependencies", "[]")
	} else {
		var ds []string
		for _, d := range p.Dependencies {
			var dfs fields
			dfs.str("product", d.Product)
			dfs.optStr("offering", d.Offering)
			dfs.str("reason", d.Reason)
			dfs.optNum("est_monthly_usd", d.EstMonthlyUSD)
			ds = append(ds, dfs.block())
		}
		f.add("dependencies", "[\n"+strings.Join(ds, ",\n")+",\n]")
	}
	return f.block()
}

func denomOrder(c *Catalog, category string, m map[string]Price) []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range c.Categories[category].Denominators {
		if _, ok := m[k]; ok {
			out, seen[k] = append(out, k), true
		}
	}
	var extra []string
	for k := range m {
		if !seen[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	return append(out, extra...)
}

func RequirementCUE(c *Catalog, r Requirement) string {
	var f fields
	f.str("name", r.Name)
	f.str("category", r.Category)
	f.optStr("description", r.Description)
	var uf fields
	seen := map[string]bool{}
	for _, k := range c.Categories[r.Category].Denominators {
		if v, ok := r.Usage[k]; ok {
			uf.add(cueLabel(k), cueNum(v))
			seen[k] = true
		}
	}
	for _, k := range sortedKeys(r.Usage) {
		if !seen[k] {
			uf.add(cueLabel(k), cueNum(r.Usage[k]))
		}
	}
	f.add("usage", uf.block())
	f.optNum("max_monthly_usd", r.MaxMonthlyUSD)
	return f.block()
}

func CategoryCUE(cat Category) string {
	var f fields
	f.str("name", cat.Name)
	f.optStr("description", cat.Description)
	var ds []string
	for _, d := range cat.Denominators {
		ds = append(ds, cueStr(d))
	}
	f.add("denominators", "["+strings.Join(ds, ", ")+"]")
	return f.block()
}

func DenominatorCUE(d Denominator) string {
	return "{unit: " + cueStr(d.Unit) + ", aggregation: " + cueStr(d.Aggregation) + ", description: " + cueStr(d.Description) + "}"
}
