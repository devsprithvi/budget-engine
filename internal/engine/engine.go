// Package engine prices a usage profile against every offering in a category.
package engine

import (
	"fmt"
	"math"
	"sort"

	"budgetengine/internal/catalog"
	"budgetengine/internal/format"
)

// Line statuses.
const (
	StatusOK          = "ok"
	StatusOverCap     = "over_cap"
	StatusUnsupported = "unsupported"
	StatusUnknown     = "unknown"
	// StatusSkipped: no usage was given for this denominator, so it was not
	// priced or limit-checked. Absent is not the same as 0.
	StatusSkipped = "not_evaluated"
)

type Line struct {
	Denominator string  `json:"denominator"`
	Unit        string  `json:"unit"`
	Mode        string  `json:"mode"`
	Usage       float64 `json:"usage"`
	Cost        float64 `json:"cost_usd"`
	Utilization float64 `json:"utilization,omitempty"` // usage / limit when there is a limit
	HasLimit    bool    `json:"has_limit"`
	Status      string  `json:"status"`
	Detail      string  `json:"detail"`
}

type Quote struct {
	ProductID    string   `json:"product_id"`
	ProductName  string   `json:"product_name"`
	Vendor       string   `json:"vendor"`
	Hosting      string   `json:"hosting"`
	Status       string   `json:"research_status"` // draft | verified | stale
	OfferingID   string   `json:"offering_id"`
	OfferingName string   `json:"offering_name"`
	Base         float64  `json:"base_usd"`
	Variable     float64  `json:"variable_usd"`
	Dependencies float64  `json:"dependencies_usd"`
	MinApplied   bool     `json:"min_spend_applied"`
	Total        float64  `json:"total_usd"`
	Feasible     bool     `json:"feasible"` // every evaluated limit fits, nothing needed is unsupported
	Complete     bool     `json:"complete"` // no unknown terms among the evaluated denominators
	OverBudget   bool     `json:"over_budget"`
	Skipped      []string `json:"not_evaluated"` // denominators with no usage given
	Lines        []Line   `json:"lines"`
	Issues       []string `json:"issues"`
}

// QuoteOffering prices one offering for a usage profile.
func QuoteOffering(c *catalog.Catalog, p catalog.Product, o catalog.Offering, usage map[string]float64) Quote {
	q := Quote{
		ProductID: p.ID, ProductName: p.Name, Vendor: p.Vendor, Hosting: p.Hosting, Status: p.Status,
		OfferingID: o.ID, OfferingName: o.Name, Base: o.BaseMonthlyUSD, Feasible: true, Complete: true,
		Skipped: []string{}, Issues: []string{},
	}
	for _, d := range c.DenominatorsOf(p.Category) {
		pr, ok := o.Denominators[d.Key]
		if !ok {
			pr = catalog.Price{Mode: catalog.ModeUnknown}
		}
		u, given := usage[d.Key]
		if !given {
			q.Skipped = append(q.Skipped, d.Key)
			q.Lines = append(q.Lines, Line{Denominator: d.Key, Unit: d.Unit, Mode: pr.Mode, Status: StatusSkipped,
				Detail: "no usage given: not priced or limit-checked (terms: " + format.Price(pr, d.Unit) + ")"})
			continue
		}
		ln := priceLine(d, pr, u)
		switch ln.Status {
		case StatusOverCap:
			q.Feasible = false
			q.Issues = append(q.Issues, fmt.Sprintf("%s %s exceeds limit", d.Key, format.Qty(ln.Usage)))
		case StatusUnsupported:
			q.Feasible = false
			q.Issues = append(q.Issues, d.Key+" not supported")
		case StatusUnknown:
			q.Complete = false
		}
		q.Variable += ln.Cost
		q.Lines = append(q.Lines, ln)
	}
	for _, dep := range p.Dependencies {
		if dep.EstMonthlyUSD != nil {
			q.Dependencies += *dep.EstMonthlyUSD
		} else {
			q.Complete = false
			q.Issues = append(q.Issues, "dependency "+dep.Product+" not costed")
		}
	}
	q.Total = q.Base + q.Variable + q.Dependencies
	if o.MinMonthlyUSD != nil && q.Total < *o.MinMonthlyUSD {
		q.Total, q.MinApplied = *o.MinMonthlyUSD, true
	}
	if !q.Complete {
		q.Issues = append(q.Issues, "incomplete: some terms unknown")
	}
	return q
}

func priceLine(d catalog.Denominator, pr catalog.Price, usage float64) Line {
	ln := Line{Denominator: d.Key, Unit: d.Unit, Mode: pr.Mode, Usage: usage, Status: StatusOK}
	limitCheck := func(limit float64) {
		ln.HasLimit = true
		if limit > 0 {
			ln.Utilization = usage / limit
		} else if usage > 0 {
			ln.Utilization = math.Inf(1)
		}
		if usage > limit {
			ln.Status = StatusOverCap
		}
	}
	switch pr.Mode {
	case catalog.ModeMetered:
		ln.Cost = MeteredCost(pr, usage)
		ln.Detail = meteredDetail(pr, usage, ln.Cost, d.Unit)
		if pr.Limit != nil {
			limitCheck(*pr.Limit)
		}
	case catalog.ModeCap:
		limitCheck(*pr.Limit)
		ln.Detail = fmt.Sprintf("%s of %s %s included (%.0f%%)", format.Qty(usage), format.Qty(*pr.Limit), d.Unit, ln.Utilization*100)
		if ln.Status == StatusOverCap {
			ln.Detail += ", " + pr.OnExceed + " beyond"
		}
	case catalog.ModeUnlimited:
		ln.Detail = "included, no limit"
	case catalog.ModeUnsupported:
		if usage > 0 {
			ln.Status = StatusUnsupported
		}
		ln.Detail = "not supported"
	default:
		ln.Status = StatusUnknown
		ln.Detail = "terms unknown"
	}
	if pr.Note != "" {
		ln.Detail += " · " + pr.Note
	}
	return ln
}

// MeteredCost bills usage beyond the free allowance at a flat rate or
// through graduated tiers (tier bounds count billable units).
func MeteredCost(pr catalog.Price, usage float64) float64 {
	billable := math.Max(0, usage-pr.Free)
	per := pr.Per
	if per <= 0 {
		per = 1
	}
	if len(pr.Tiers) == 0 {
		if pr.RateUSD == nil {
			return 0
		}
		return billable / per * *pr.RateUSD
	}
	cost, prev := 0.0, 0.0
	for _, t := range pr.Tiers {
		if billable <= prev {
			break
		}
		upper := math.Inf(1)
		if t.UpTo != nil {
			upper = *t.UpTo
		}
		cost += (math.Min(billable, upper) - prev) / per * t.RateUSD
		prev = upper
	}
	return cost
}

func meteredDetail(pr catalog.Price, usage, cost float64, unit string) string {
	billable := math.Max(0, usage-pr.Free)
	s := format.Qty(usage) + " " + unit
	if pr.Free > 0 {
		s += fmt.Sprintf(" − %s free = %s", format.Qty(pr.Free), format.Qty(billable))
	}
	if len(pr.Tiers) > 0 {
		return s + " → tiered = " + format.Money(cost)
	}
	return s + fmt.Sprintf(" × %s/%s = %s", format.Money(*pr.RateUSD), format.Qty(pr.Per), format.Money(cost))
}

// Compare quotes every offering in a category, best first: feasible, then
// complete, then cheapest.
func Compare(c *catalog.Catalog, category string, usage map[string]float64, budget *float64) []Quote {
	var out []Quote
	for _, p := range c.ProductsIn(category) {
		for _, o := range p.SortedOfferings() {
			q := QuoteOffering(c, p, o, usage)
			if budget != nil && q.Total > *budget {
				q.OverBudget = true
			}
			out = append(out, q)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Feasible != b.Feasible {
			return a.Feasible
		}
		if a.Complete != b.Complete {
			return a.Complete
		}
		return a.Total < b.Total
	})
	return out
}

// DefaultMultipliers model growth from half to 10x the profile.
var DefaultMultipliers = []float64{0.5, 1, 2, 5, 10}

type ScaleCell struct {
	Total    float64 `json:"total_usd"`
	Feasible bool    `json:"feasible"`
	Complete bool    `json:"complete"`
}

type ScaleRow struct {
	ProductID    string      `json:"product_id"`
	ProductName  string      `json:"product_name"`
	OfferingID   string      `json:"offering_id"`
	OfferingName string      `json:"offering_name"`
	Cells        []ScaleCell `json:"cells"`
}

// Scale prices every offering at multiples of the usage profile, so you can
// see where a plan stops fitting and how costs grow.
func Scale(c *catalog.Catalog, category string, usage map[string]float64, mult []float64) []ScaleRow {
	var rows []ScaleRow
	for _, p := range c.ProductsIn(category) {
		for _, o := range p.SortedOfferings() {
			row := ScaleRow{ProductID: p.ID, ProductName: p.Name, OfferingID: o.ID, OfferingName: o.Name}
			for _, m := range mult {
				scaled := make(map[string]float64, len(usage))
				for k, v := range usage {
					scaled[k] = v * m
				}
				q := QuoteOffering(c, p, o, scaled)
				row.Cells = append(row.Cells, ScaleCell{q.Total, q.Feasible, q.Complete})
			}
			rows = append(rows, row)
		}
	}
	return rows
}
