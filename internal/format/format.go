// Package format renders quantities, money and price terms for humans.
package format

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"budgetengine/internal/catalog"
)

// Qty renders 1500 as "1.5k", 3000000 as "3M".
func Qty(f float64) string {
	if math.IsInf(f, 0) {
		return "∞"
	}
	abs := math.Abs(f)
	for _, s := range []struct {
		div  float64
		unit string
	}{{1e12, "T"}, {1e9, "B"}, {1e6, "M"}, {1e3, "k"}} {
		if abs >= s.div {
			return trim(f/s.div) + s.unit
		}
	}
	return trim(f)
}

func trim(f float64) string {
	s := strconv.FormatFloat(f, 'f', 3, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "-0" {
		return "0"
	}
	return s
}

// Money renders dollars with thousands separators; sub-cent rates keep
// enough precision to be meaningful.
func Money(f float64) string {
	if f != 0 && math.Abs(f) < 0.01 {
		return "$" + strconv.FormatFloat(f, 'g', 3, 64)
	}
	neg := f < 0
	s := strconv.FormatFloat(math.Abs(f), 'f', 2, 64)
	intPart, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	out := "$" + b.String() + "." + frac
	if neg {
		out = "-" + out
	}
	return out
}

// ParseQty accepts "3000000", "3M", "1.5k", "2e6", "1,000".
func ParseQty(s string) (float64, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	if s == "" {
		return 0, nil
	}
	mult := 1.0
	switch strings.ToLower(s[len(s)-1:]) {
	case "k":
		mult = 1e3
	case "m":
		mult = 1e6
	case "b", "g":
		mult = 1e9
	case "t":
		mult = 1e12
	}
	if mult != 1 {
		s = s[:len(s)-1]
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("not a number: %q", s)
	}
	if f < 0 {
		return 0, fmt.Errorf("negative quantity: %q", s)
	}
	return f * mult, nil
}

// Price renders a price term compactly for comparison tables.
func Price(p catalog.Price, unit string) string {
	switch p.Mode {
	case catalog.ModeMetered:
		var s string
		if len(p.Tiers) > 0 {
			parts := make([]string, len(p.Tiers))
			for i, t := range p.Tiers {
				if t.UpTo != nil {
					parts[i] = fmt.Sprintf("%s ≤%s", Money(t.RateUSD), Qty(*t.UpTo))
				} else {
					parts[i] = Money(t.RateUSD) + " after"
				}
			}
			s = strings.Join(parts, ", ") + " per " + perLabel(p.Per, unit)
		} else if p.RateUSD != nil {
			s = Money(*p.RateUSD) + " / " + perLabel(p.Per, unit)
		}
		if p.Free > 0 {
			s += " · " + Qty(p.Free) + " free"
		}
		if p.Limit != nil {
			s += " · max " + Qty(*p.Limit)
		}
		return s
	case catalog.ModeCap:
		s := "≤ " + Qty(*p.Limit) + " " + unit
		if p.OnExceed != "" && p.OnExceed != "blocked" {
			s += " (" + p.OnExceed + ")"
		}
		return s
	case catalog.ModeUnlimited:
		return "∞ included"
	case catalog.ModeUnsupported:
		return "✕ not supported"
	default:
		return "? unknown"
	}
}

func perLabel(per float64, unit string) string {
	if per == 1 || per == 0 {
		return unit
	}
	return Qty(per) + " " + unit
}
