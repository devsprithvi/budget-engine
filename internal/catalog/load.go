// The CUE loader is left out of the WebAssembly build: the browser calculator
// only needs the model and gets the catalog as JSON.

//go:build !(js && wasm)

package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/build"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/errors"
)

// SourceDirs are the folders (relative to the project root) whose .cue files
// form the catalog package.
var SourceDirs = []string{"schema", "catalog", "requirements"}

// Load evaluates every .cue file under root's source dirs as one package,
// validates it (shape + completeness + concreteness) and decodes it.
// The returned hash identifies the exact source content.
func Load(root string) (*Catalog, string, error) {
	files, err := SourceFiles(root)
	if err != nil {
		return nil, "", err
	}
	if len(files) == 0 {
		return nil, "", fmt.Errorf("no .cue files found under %s (looked in %s)", root, strings.Join(SourceDirs, ", "))
	}

	inst := build.NewContext().NewInstance(root, nil)
	h := sha256.New()
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			return nil, "", err
		}
		rel, _ := filepath.Rel(root, f)
		h.Write([]byte(filepath.ToSlash(rel)))
		h.Write(src)
		if err := inst.AddFile(f, src); err != nil {
			return nil, "", cueErr(err)
		}
	}

	v := cuecontext.New().BuildInstance(inst)
	if err := v.Err(); err != nil {
		return nil, "", cueErr(err)
	}
	if err := v.Validate(cue.Concrete(true)); err != nil {
		return nil, "", cueErr(err)
	}

	c := New()
	for name, dst := range map[string]any{
		"denominators": &c.Denominators,
		"categories":   &c.Categories,
		"products":     &c.Products,
		"requirements": &c.Requirements,
	} {
		f := v.LookupPath(cue.ParsePath(name))
		if !f.Exists() {
			continue
		}
		if err := f.Decode(dst); err != nil {
			return nil, "", fmt.Errorf("decode %s: %w", name, cueErr(err))
		}
	}
	return c, hex.EncodeToString(h.Sum(nil))[:16], nil
}

// SourceFiles lists every .cue file of the catalog package, sorted.
func SourceFiles(root string) ([]string, error) {
	var files []string
	for _, d := range SourceDirs {
		dir := filepath.Join(root, d)
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !e.IsDir() && strings.HasSuffix(p, ".cue") {
				files = append(files, p)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(files)
	return files, nil
}

// A denominator the category tracks but an offering/requirement left out
// surfaces as an incomplete disjunction; say that plainly.
var missingPrice = regexp.MustCompile(`(?m)^(\S+\.denominators\.\w+): incomplete value .*$`)

// cueErr expands a CUE error into one line per problem, with file positions.
func cueErr(err error) error {
	msg := strings.TrimSpace(errors.Details(err, nil))
	msg = missingPrice.ReplaceAllString(msg, `$1: missing. The category tracks this denominator, so every offering must declare it (use {mode: "unknown"} if not researched yet)`)
	return fmt.Errorf("CUE validation failed:\n%s", msg)
}
