package catalog

import (
	"fmt"
	"sort"
	"time"
)

// StaleAfter is how old last_verified may get before a product is flagged.
const StaleAfter = 90 * 24 * time.Hour

type Issue struct {
	Level string // "error" or "warn"
	Path  string
	Msg   string
}

func (i Issue) String() string { return fmt.Sprintf("%-5s %s: %s", i.Level, i.Path, i.Msg) }

// Check runs the cross-reference and research-quality checks CUE does not.
func Check(c *Catalog, now time.Time) []Issue {
	var out []Issue
	add := func(level, path, format string, a ...any) {
		out = append(out, Issue{level, path, fmt.Sprintf(format, a...)})
	}

	for _, cat := range c.Categories {
		for _, d := range cat.Denominators {
			if _, ok := c.Denominators[d]; !ok {
				add("error", "categories."+cat.ID, "denominator %q is not in the registry (catalog/denominators.cue)", d)
			}
		}
	}

	for _, p := range c.Products {
		base := "products." + p.ID
		if _, ok := c.Categories[p.Category]; !ok {
			add("error", base, "unknown category %q", p.Category)
		}
		if len(p.Offerings) == 0 {
			add("error", base, "has no offerings")
		}
		if p.Status == "draft" {
			add("warn", base, "status is draft: prices not verified")
		}
		if t, err := time.Parse("2006-01-02", p.LastVerified); err == nil && now.Sub(t) > StaleAfter {
			add("warn", base, "last_verified %s is older than %d days", p.LastVerified, int(StaleAfter.Hours()/24))
		}
		for _, dep := range p.Dependencies {
			dp, ok := c.Products[dep.Product]
			switch {
			case !ok && dep.EstMonthlyUSD == nil:
				add("warn", base, "dependency %q is not in the catalog and has no est_monthly_usd", dep.Product)
			case ok && dep.Offering != "":
				if _, ok := dp.Offerings[dep.Offering]; !ok {
					add("error", base, "dependency %s has no offering %q", dep.Product, dep.Offering)
				}
			}
		}
		for _, o := range p.Offerings {
			opath := base + ".offerings." + o.ID
			for _, key := range sortedKeys(o.Denominators) {
				pr := o.Denominators[key]
				dpath := opath + "." + key
				if _, ok := c.Denominators[key]; !ok {
					add("error", dpath, "denominator not in the registry")
				}
				switch pr.Mode {
				case ModeMetered:
					if (pr.RateUSD == nil) == (len(pr.Tiers) == 0) {
						add("error", dpath, "metered needs exactly one of rate_usd or tiers")
					}
					for i, t := range pr.Tiers {
						last := i == len(pr.Tiers)-1
						if last && t.UpTo != nil {
							add("error", dpath, "last tier must omit up_to")
						}
						if !last && t.UpTo == nil {
							add("error", dpath, "tier %d needs up_to", i+1)
						}
						if i > 0 && t.UpTo != nil && pr.Tiers[i-1].UpTo != nil && *t.UpTo <= *pr.Tiers[i-1].UpTo {
							add("error", dpath, "tier up_to values must increase")
						}
					}
				case ModeUnknown:
					add("warn", dpath, "unknown: needs research")
				}
			}
		}
	}

	for _, r := range c.Requirements {
		base := "requirements." + r.ID
		cat, ok := c.Categories[r.Category]
		if !ok {
			add("error", base, "unknown category %q", r.Category)
			continue
		}
		tracked := map[string]bool{}
		for _, d := range cat.Denominators {
			tracked[d] = true
		}
		for k := range r.Usage {
			if !tracked[k] {
				add("warn", base, "usage %q is not tracked by category %s and is ignored", k, r.Category)
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Level != out[j].Level {
			return out[i].Level == "error"
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// Coverage counts denominator cells for a category and how many are unknown.
func Coverage(c *Catalog, category string) (cells, unknown int) {
	cat := c.Categories[category]
	for _, p := range c.ProductsIn(category) {
		for _, o := range p.Offerings {
			for _, d := range cat.Denominators {
				cells++
				if pr, ok := o.Denominators[d]; !ok || pr.Mode == ModeUnknown {
					unknown++
				}
			}
		}
	}
	return
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
