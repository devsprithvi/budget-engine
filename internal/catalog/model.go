// Package catalog holds the pricing model shared by the CUE loader, the
// SQLite store, the cost engine and the web UI.
package catalog

import "sort"

// Price modes.
const (
	ModeMetered     = "metered"
	ModeCap         = "cap"
	ModeUnlimited   = "unlimited"
	ModeUnsupported = "unsupported"
	ModeUnknown     = "unknown"
)

type Denominator struct {
	Key         string `json:"key"`
	Unit        string `json:"unit"`
	Aggregation string `json:"aggregation"`
	Description string `json:"description"`
}

type Category struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Denominators []string `json:"denominators"`
}

type Tier struct {
	UpTo    *float64 `json:"up_to,omitempty"`
	RateUSD float64  `json:"rate_usd"`
}

type Price struct {
	Mode     string   `json:"mode"`
	Free     float64  `json:"free,omitempty"`
	Per      float64  `json:"per,omitempty"`
	RateUSD  *float64 `json:"rate_usd,omitempty"`
	Tiers    []Tier   `json:"tiers,omitempty"`
	Limit    *float64 `json:"limit,omitempty"`
	OnExceed string   `json:"on_exceed,omitempty"`
	Note     string   `json:"note,omitempty"`
}

type Offering struct {
	ID             string           `json:"id"`
	Name           string           `json:"name"`
	BaseMonthlyUSD float64          `json:"base_monthly_usd"`
	MinMonthlyUSD  *float64         `json:"min_monthly_usd,omitempty"`
	Billing        string           `json:"billing"`
	Notes          string           `json:"notes,omitempty"`
	Features       []string         `json:"features"`
	Denominators   map[string]Price `json:"denominators"`
}

type Dependency struct {
	Product       string   `json:"product"`
	Offering      string   `json:"offering,omitempty"`
	Reason        string   `json:"reason"`
	EstMonthlyUSD *float64 `json:"est_monthly_usd,omitempty"`
}

type Product struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Vendor       string              `json:"vendor"`
	Category     string              `json:"category"`
	Hosting      string              `json:"hosting"`
	PricingURL   string              `json:"pricing_url"`
	LastVerified string              `json:"last_verified"`
	Status       string              `json:"status"`
	Notes        string              `json:"notes,omitempty"`
	Offerings    map[string]Offering `json:"offerings"`
	Dependencies []Dependency        `json:"dependencies"`
}

type Requirement struct {
	ID            string             `json:"id"`
	Name          string             `json:"name"`
	Category      string             `json:"category"`
	Description   string             `json:"description,omitempty"`
	Usage         map[string]float64 `json:"usage"`
	MaxMonthlyUSD *float64           `json:"max_monthly_usd,omitempty"`
}

type Catalog struct {
	Denominators map[string]Denominator
	Categories   map[string]Category
	Products     map[string]Product
	Requirements map[string]Requirement
}

func New() *Catalog {
	return &Catalog{
		Denominators: map[string]Denominator{},
		Categories:   map[string]Category{},
		Products:     map[string]Product{},
		Requirements: map[string]Requirement{},
	}
}

// SortedCategories returns categories ordered by id.
func (c *Catalog) SortedCategories() []Category {
	out := make([]Category, 0, len(c.Categories))
	for _, v := range c.Categories {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ProductsIn returns the products of a category ordered by name.
func (c *Catalog) ProductsIn(category string) []Product {
	var out []Product
	for _, p := range c.Products {
		if p.Category == category {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// RequirementsIn returns the requirements of a category ordered by id.
func (c *Catalog) RequirementsIn(category string) []Requirement {
	var out []Requirement
	for _, r := range c.Requirements {
		if category == "" || r.Category == category {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// DenominatorsOf resolves a category's denominator keys to registry entries,
// keeping the category's order. Unregistered keys get a bare entry.
func (c *Catalog) DenominatorsOf(category string) []Denominator {
	cat := c.Categories[category]
	out := make([]Denominator, 0, len(cat.Denominators))
	for _, k := range cat.Denominators {
		d, ok := c.Denominators[k]
		if !ok {
			d = Denominator{Key: k, Unit: k}
		}
		out = append(out, d)
	}
	return out
}

// SortedOfferings returns a product's offerings by base price, then id.
func (p Product) SortedOfferings() []Offering {
	out := make([]Offering, 0, len(p.Offerings))
	for _, o := range p.Offerings {
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].BaseMonthlyUSD != out[j].BaseMonthlyUSD {
			return out[i].BaseMonthlyUSD < out[j].BaseMonthlyUSD
		}
		return out[i].ID < out[j].ID
	})
	return out
}
