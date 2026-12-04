package engine

import (
	"math"
	"testing"

	"budgetengine/internal/catalog"
)

func f(v float64) *float64 { return &v }

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestMeteredFlat(t *testing.T) {
	pr := catalog.Price{Mode: catalog.ModeMetered, Free: 200, Per: 1, RateUSD: f(0.03)}
	if got := MeteredCost(pr, 150); got != 0 {
		t.Fatalf("within free: got %v", got)
	}
	if got := MeteredCost(pr, 300); !near(got, 3) {
		t.Fatalf("100 billable × 0.03: got %v", got)
	}
	per := catalog.Price{Mode: catalog.ModeMetered, Per: 100000, RateUSD: f(0.20)}
	if got := MeteredCost(per, 3_000_000); !near(got, 6) {
		t.Fatalf("3M requests: got %v", got)
	}
}

func TestMeteredTiers(t *testing.T) {
	pr := catalog.Price{Mode: catalog.ModeMetered, Free: 1000, Per: 1, Tiers: []catalog.Tier{
		{UpTo: f(1000), RateUSD: 0.10},
		{UpTo: f(5000), RateUSD: 0.05},
		{RateUSD: 0.01},
	}}
	// usage 11000 → billable 10000: 1000×0.10 + 4000×0.05 + 5000×0.01 = 100+200+50
	if got := MeteredCost(pr, 11000); !near(got, 350) {
		t.Fatalf("tiers: got %v", got)
	}
}

func TestQuoteFeasibility(t *testing.T) {
	c := catalog.New()
	c.Denominators["storage_gb"] = catalog.Denominator{Key: "storage_gb", Unit: "GB"}
	c.Denominators["conns"] = catalog.Denominator{Key: "conns", Unit: "conns"}
	c.Categories["cache"] = catalog.Category{ID: "cache", Denominators: []string{"storage_gb", "conns"}}
	p := catalog.Product{ID: "p", Name: "P", Category: "cache", Status: "verified", Offerings: map[string]catalog.Offering{
		"small": {ID: "small", BaseMonthlyUSD: 10, Denominators: map[string]catalog.Price{
			"storage_gb": {Mode: catalog.ModeCap, Limit: f(1)},
			"conns":      {Mode: catalog.ModeUnlimited},
		}},
		"payg": {ID: "payg", MinMonthlyUSD: f(5), Denominators: map[string]catalog.Price{
			"storage_gb": {Mode: catalog.ModeMetered, Per: 1, RateUSD: f(0.25)},
			"conns":      {Mode: catalog.ModeUnknown},
		}},
	}}
	c.Products["p"] = p

	q := QuoteOffering(c, p, p.Offerings["small"], map[string]float64{"storage_gb": 2})
	if q.Feasible {
		t.Fatal("2 GB on a 1 GB cap should not fit")
	}
	q = QuoteOffering(c, p, p.Offerings["payg"], map[string]float64{"storage_gb": 2, "conns": 1})
	if !q.Feasible || q.Complete {
		t.Fatalf("payg: feasible=%v complete=%v", q.Feasible, q.Complete)
	}
	if !q.MinApplied || q.Total != 5 {
		t.Fatalf("min spend: total=%v", q.Total)
	}

	got := Compare(c, "cache", map[string]float64{"storage_gb": 0.5, "conns": 1}, f(8))
	if got[0].OfferingID != "small" || got[1].OfferingID != "payg" {
		t.Fatalf("complete feasible plan should rank first: %s, %s", got[0].OfferingID, got[1].OfferingID)
	}
	if !got[0].OverBudget {
		t.Fatal("$10 should be over an $8 budget")
	}
}

// A denominator with no usage given is skipped, not treated as 0: its
// limits aren't checked and its unknown terms don't make the quote incomplete.
func TestSkippedDenominator(t *testing.T) {
	c := catalog.New()
	c.Denominators["storage_gb"] = catalog.Denominator{Key: "storage_gb", Unit: "GB"}
	c.Denominators["conns"] = catalog.Denominator{Key: "conns", Unit: "conns"}
	c.Categories["cache"] = catalog.Category{ID: "cache", Denominators: []string{"storage_gb", "conns"}}
	p := catalog.Product{ID: "p", Category: "cache", Offerings: map[string]catalog.Offering{
		"o": {ID: "o", Denominators: map[string]catalog.Price{
			"storage_gb": {Mode: catalog.ModeMetered, Per: 1, RateUSD: f(1)},
			"conns":      {Mode: catalog.ModeUnsupported},
		}},
	}}
	q := QuoteOffering(c, p, p.Offerings["o"], map[string]float64{"storage_gb": 3})
	if !q.Feasible || len(q.Skipped) != 1 || q.Skipped[0] != "conns" || q.Total != 3 {
		t.Fatalf("skip: feasible=%v skipped=%v total=%v", q.Feasible, q.Skipped, q.Total)
	}
	if q.Lines[1].Status != StatusSkipped {
		t.Fatalf("line status %s", q.Lines[1].Status)
	}
	// Explicit 0 is evaluated: unsupported with 0 usage is fine, but it is not skipped.
	q = QuoteOffering(c, p, p.Offerings["o"], map[string]float64{"storage_gb": 3, "conns": 0})
	if len(q.Skipped) != 0 || !q.Feasible {
		t.Fatalf("explicit zero: skipped=%v feasible=%v", q.Skipped, q.Feasible)
	}
}
