package web

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"

	"budgetengine/internal/catalog"
	"budgetengine/internal/editor"
)

// Write operations shared by the web forms and the REST API, so both edit
// the CUE source exactly the same way (validate, roll back on failure, sync).

// opError carries the HTTP status an operation failure maps to.
type opError struct {
	Status int
	Msg    string
}

func (e *opError) Error() string { return e.Msg }

func notFound(format string, a ...any) error {
	return &opError{http.StatusNotFound, fmt.Sprintf(format, a...)}
}
func conflict(format string, a ...any) error {
	return &opError{http.StatusConflict, fmt.Sprintf(format, a...)}
}
func invalid(format string, a ...any) error {
	return &opError{http.StatusUnprocessableEntity, fmt.Sprintf(format, a...)}
}

// statusOf maps an operation error to an HTTP status. Editor errors
// (catalog validation) are 422.
func statusOf(err error) int {
	var oe *opError
	if errors.As(err, &oe) {
		return oe.Status
	}
	return http.StatusUnprocessableEntity
}

// apply runs editor changes and re-syncs the database on success.
func (s *Server) apply(changes ...editor.Change) error {
	s.mu.Lock() // one writer at a time across forms and API
	defer s.mu.Unlock()
	if err := s.ed.Apply(changes...); err != nil {
		return invalid("%s", err.Error())
	}
	if err := s.sync(); err != nil {
		return &opError{http.StatusInternalServerError, "saved to CUE but database sync failed: " + err.Error()}
	}
	return nil
}

func (s *Server) saveProduct(c *catalog.Catalog, p catalog.Product) error {
	if _, ok := c.Categories[p.Category]; !ok {
		return invalid("unknown category %q", p.Category)
	}
	return s.apply(editor.Change{Kind: editor.Products, ID: p.ID, Body: catalog.ProductCUE(c, p),
		NewFile: filepath.Join("catalog", "products", p.Category, strings.ReplaceAll(p.ID, "-", "_")+".cue")})
}

func (s *Server) saveRequirement(c *catalog.Catalog, rq catalog.Requirement) error {
	cat, ok := c.Categories[rq.Category]
	if !ok {
		return invalid("unknown category %q", rq.Category)
	}
	tracked := map[string]bool{}
	for _, d := range cat.Denominators {
		tracked[d] = true
	}
	for k := range rq.Usage {
		if !tracked[k] {
			return invalid("usage %q is not a denominator of category %s (valid: %s)", k, rq.Category, strings.Join(cat.Denominators, ", "))
		}
	}
	return s.apply(editor.Change{Kind: editor.Requirements, ID: rq.ID, Body: catalog.RequirementCUE(c, rq),
		NewFile: filepath.Join("requirements", strings.ReplaceAll(rq.ID, "-", "_")+".cue")})
}

func (s *Server) saveDenominator(d catalog.Denominator) error {
	return s.apply(editor.Change{Kind: editor.Denominators, ID: d.Key, Body: catalog.DenominatorCUE(d)})
}

// saveCategory writes a category and keeps its products and requirements in
// step with its checklist in the same atomic save: newly tracked
// denominators become "unknown" on every plan, untracked ones are removed
// from plans and requirements. It returns a human summary.
func (s *Server) saveCategory(c *catalog.Catalog, cat catalog.Category) (string, error) {
	if len(cat.Denominators) == 0 {
		return "", invalid("a category needs at least one denominator")
	}
	old, existed := c.Categories[cat.ID]
	changes := []editor.Change{{Kind: editor.Categories, ID: cat.ID, Body: catalog.CategoryCUE(cat)}}

	had, keep := map[string]bool{}, map[string]bool{}
	for _, k := range old.Denominators {
		had[k] = true
	}
	var added, removed []string
	for _, k := range cat.Denominators {
		keep[k] = true
		if !had[k] {
			added = append(added, k)
		}
	}
	for _, k := range old.Denominators {
		if !keep[k] {
			removed = append(removed, k)
		}
	}
	if existed && len(added)+len(removed) > 0 {
		next := *c
		next.Categories = map[string]catalog.Category{}
		for k, v := range c.Categories {
			next.Categories[k] = v
		}
		next.Categories[cat.ID] = cat
		for _, p := range c.ProductsIn(cat.ID) {
			offs := map[string]catalog.Offering{}
			for oid, o := range p.Offerings {
				dens := map[string]catalog.Price{}
				for k, v := range o.Denominators {
					dens[k] = v
				}
				for _, k := range added {
					if _, ok := dens[k]; !ok {
						dens[k] = catalog.Price{Mode: catalog.ModeUnknown}
					}
				}
				for _, k := range removed {
					delete(dens, k)
				}
				o.Denominators = dens
				offs[oid] = o
			}
			p.Offerings = offs
			changes = append(changes, editor.Change{Kind: editor.Products, ID: p.ID, Body: catalog.ProductCUE(&next, p)})
		}
		if len(removed) > 0 {
			for _, rq := range c.RequirementsIn(cat.ID) {
				usage := map[string]float64{}
				for k, v := range rq.Usage {
					usage[k] = v
				}
				for _, k := range removed {
					delete(usage, k)
				}
				rq.Usage = usage
				changes = append(changes, editor.Change{Kind: editor.Requirements, ID: rq.ID, Body: catalog.RequirementCUE(&next, rq)})
			}
		}
	}
	if err := s.apply(changes...); err != nil {
		return "", err
	}
	msg := "Saved category " + cat.Name
	if n := len(changes) - 1; n > 0 {
		var parts []string
		if len(added) > 0 {
			parts = append(parts, "added "+strings.Join(added, ", ")+" as unknown")
		}
		if len(removed) > 0 {
			parts = append(parts, "removed "+strings.Join(removed, ", "))
		}
		msg += fmt.Sprintf("; %s in %d existing products/requirements", strings.Join(parts, " and "), n)
	}
	return msg, nil
}

// remove deletes an entity after checking nothing still depends on it.
func (s *Server) remove(c *catalog.Catalog, kind, id string) error {
	switch kind {
	case editor.Products:
		if _, ok := c.Products[id]; !ok {
			return notFound("product %q not found", id)
		}
	case editor.Requirements:
		if _, ok := c.Requirements[id]; !ok {
			return notFound("requirement %q not found", id)
		}
	case editor.Categories:
		if _, ok := c.Categories[id]; !ok {
			return notFound("category %q not found", id)
		}
		if n, m := len(c.ProductsIn(id)), len(c.RequirementsIn(id)); n+m > 0 {
			return conflict("category %s still has %d products and %d requirements; delete those first", id, n, m)
		}
	case editor.Denominators:
		if _, ok := c.Denominators[id]; !ok {
			return notFound("denominator %q not found", id)
		}
		if cats := usedBy(c, id); len(cats) > 0 {
			return conflict("still used by categories: %s; remove it from them first", strings.Join(cats, ", "))
		}
		var users []string
		for _, p := range c.Products {
			for _, o := range p.Offerings {
				if _, ok := o.Denominators[id]; ok {
					users = append(users, p.ID)
					break
				}
			}
		}
		for _, rq := range c.Requirements {
			if _, ok := rq.Usage[id]; ok {
				users = append(users, rq.ID)
			}
		}
		if len(users) > 0 {
			sort.Strings(users)
			return conflict("still priced in: %s; remove it there first", strings.Join(users, ", "))
		}
	}
	return s.apply(editor.Change{Kind: kind, ID: id, Delete: true})
}
