// Package editor writes catalog entities back into the CUE source files.
//
// Each change replaces (or removes) exactly one top-level entity such as
// `products: "redis-cloud": {...}` in place, leaving the rest of the file and
// its comments untouched. A batch of changes is applied to all files, then the
// whole catalog is re-validated; if CUE or the cross-checks reject it, every
// file is restored and the error is returned.
package editor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"budgetengine/internal/catalog"

	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/format"
	"cuelang.org/go/cue/parser"
)

// Entity kinds, matching the top-level CUE fields.
const (
	Products     = "products"
	Requirements = "requirements"
	Categories   = "categories"
	Denominators = "denominators"
)

type Change struct {
	Kind   string
	ID     string
	Body   string // CUE struct literal, e.g. `{name: "x", ...}`; unused for Delete
	Delete bool
	// NewFile is the path (relative to root) for an entity that does not
	// exist yet. Empty means: append to a file that already holds this kind.
	NewFile string
}

type Editor struct {
	Root string
	mu   sync.Mutex
}

func New(root string) *Editor { return &Editor{Root: root} }

// Apply performs all changes atomically: all succeed and validate, or the
// files are left exactly as they were.
func (e *Editor) Apply(changes ...Change) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	paths, err := catalog.SourceFiles(e.Root)
	if err != nil {
		return err
	}
	orig := map[string]string{}
	cur := map[string]string{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		orig[p], cur[p] = string(b), string(b)
	}

	for _, ch := range changes {
		if err := apply(e.Root, cur, ch); err != nil {
			return err
		}
	}

	// Format and write every touched file; drop files left with no entities.
	var written, removed []string
	restore := func() {
		for _, p := range written {
			if s, ok := orig[p]; ok {
				os.WriteFile(p, []byte(s), 0o644)
			} else {
				os.Remove(p)
			}
		}
		for _, p := range removed {
			os.WriteFile(p, []byte(orig[p]), 0o644)
		}
	}
	for _, p := range sortedKeys(cur) {
		s := cur[p]
		if s == orig[p] {
			continue
		}
		out, err := format.Source([]byte(s))
		if err != nil {
			restore()
			return fmt.Errorf("generated invalid CUE for %s: %w", p, err)
		}
		if isEmpty(string(out)) {
			if _, existed := orig[p]; existed {
				if err := os.Remove(p); err != nil {
					restore()
					return err
				}
				removed = append(removed, p)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			restore()
			return err
		}
		if err := os.WriteFile(p, out, 0o644); err != nil {
			restore()
			return err
		}
		written = append(written, p)
	}

	// Validate the result exactly as `budget vet` would.
	c, _, err := catalog.Load(e.Root)
	if err == nil {
		var msgs []string
		for _, i := range catalog.Check(c, time.Now()) {
			if i.Level == "error" {
				msgs = append(msgs, i.Path+": "+i.Msg)
			}
		}
		if len(msgs) > 0 {
			err = errors.New(strings.Join(msgs, "\n"))
		}
	}
	if err != nil {
		restore()
		return fmt.Errorf("not saved, the catalog would be invalid:\n%w", err)
	}
	return nil
}

type location struct {
	path  string
	outer *ast.Field     // `products: ...`
	st    *ast.StructLit // its value
	inner *ast.Field     // `"redis-cloud": {...}`
}

// find returns every place an entity is declared across the files.
func find(cur map[string]string, kind, id string) ([]location, error) {
	var out []location
	for _, p := range sortedKeys(cur) {
		f, err := parser.ParseFile(p, cur[p], parser.ParseComments)
		if err != nil {
			return nil, err
		}
		for _, d := range f.Decls {
			outer, ok := d.(*ast.Field)
			if !ok || labelName(outer.Label) != kind {
				continue
			}
			st, ok := outer.Value.(*ast.StructLit)
			if !ok {
				continue
			}
			for _, el := range st.Elts {
				if inner, ok := el.(*ast.Field); ok && labelName(inner.Label) == id {
					out = append(out, location{p, outer, st, inner})
				}
			}
		}
	}
	return out, nil
}

// hasEntities reports whether a file declares at least one concrete entity
// of a kind (so the schema's pattern constraints don't count).
func hasEntities(src, path, kind string) bool {
	f, err := parser.ParseFile(path, src)
	if err != nil {
		return false
	}
	for _, d := range f.Decls {
		if outer, ok := d.(*ast.Field); ok && labelName(outer.Label) == kind {
			if st, ok := outer.Value.(*ast.StructLit); ok {
				for _, el := range st.Elts {
					if inner, ok := el.(*ast.Field); ok && labelName(inner.Label) != "" {
						return true
					}
				}
			}
		}
	}
	return false
}

func apply(root string, cur map[string]string, ch Change) error {
	locs, err := find(cur, ch.Kind, ch.ID)
	if err != nil {
		return err
	}
	if len(locs) > 1 {
		var files []string
		for _, l := range locs {
			rel, _ := filepath.Rel(root, l.path)
			files = append(files, rel)
		}
		return fmt.Errorf("%s %q is declared in several places (%s); edit those files by hand", ch.Kind, ch.ID, strings.Join(files, ", "))
	}
	decl := fmt.Sprintf("%s: %s: %s\n", ch.Kind, quote(ch.ID), ch.Body)

	switch {
	case ch.Delete && len(locs) == 0:
		return fmt.Errorf("%s %q not found", ch.Kind, ch.ID)

	case ch.Delete:
		l := locs[0]
		src := cur[l.path]
		var start, end int
		braces := l.st.Lbrace.IsValid() && l.st.Lbrace.Offset() < len(src) && src[l.st.Lbrace.Offset()] == '{'
		if !braces || len(l.st.Elts) == 1 {
			start, end = withDocs(l.outer), l.outer.End().Offset()
		} else {
			start, end = withDocs(l.inner), l.inner.End().Offset()
			if rest := strings.TrimLeft(src[end:], " \t"); strings.HasPrefix(rest, ",") {
				end = len(src) - len(rest) + 1
			}
		}
		cur[l.path] = src[:start] + src[end:]

	case len(locs) == 1:
		l := locs[0]
		src := cur[l.path]
		v := l.inner.Value
		cur[l.path] = src[:v.Pos().Offset()] + ch.Body + src[v.End().Offset():]

	case ch.NewFile != "":
		p := filepath.Join(root, ch.NewFile)
		if _, inUse := cur[p]; inUse {
			return fmt.Errorf("file %s already exists", ch.NewFile)
		}
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("file %s already exists", ch.NewFile)
		}
		cur[p] = "package budget\n\n" + decl

	default:
		target := ""
		for _, p := range sortedKeys(cur) {
			if hasEntities(cur[p], p, ch.Kind) {
				target = p
				break
			}
		}
		if target == "" {
			target = filepath.Join(root, "catalog", ch.Kind+".cue")
			if _, ok := cur[target]; !ok {
				cur[target] = "package budget\n"
			}
		}
		cur[target] = strings.TrimRight(cur[target], "\n") + "\n\n" + decl
	}
	return nil
}

// withDocs returns the start offset of a field including its doc comments.
func withDocs(f *ast.Field) int {
	start := f.Pos().Offset()
	for _, cg := range ast.Comments(f) {
		if cg.Doc && cg.Pos().IsValid() && cg.Pos().Offset() < start {
			start = cg.Pos().Offset()
		}
	}
	return start
}

func labelName(l ast.Label) string {
	name, _, err := ast.LabelName(l)
	if err != nil {
		return ""
	}
	return name
}

// isEmpty reports whether a formatted file holds nothing but the package clause.
func isEmpty(src string) bool {
	f, err := parser.ParseFile("x.cue", src)
	return err == nil && len(f.Decls) <= 1 && !strings.Contains(src, "//")
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
