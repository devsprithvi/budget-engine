package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"budgetengine/internal/catalog"
)

// copyCatalog copies the project's real CUE sources into a temp root.
func copyCatalog(t *testing.T) string {
	t.Helper()
	src, _ := filepath.Abs("../..")
	dst := t.TempDir()
	files, err := catalog.SourceFiles(src)
	if err != nil || len(files) == 0 {
		t.Fatalf("no sources: %v", err)
	}
	for _, f := range files {
		rel, _ := filepath.Rel(src, f)
		b, _ := os.ReadFile(f)
		os.MkdirAll(filepath.Dir(filepath.Join(dst, rel)), 0o755)
		os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	}
	return dst
}

func load(t *testing.T, root string) *catalog.Catalog {
	t.Helper()
	c, _, err := catalog.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Rewriting every entity through the encoder must not change its meaning.
func TestRoundTrip(t *testing.T) {
	root := copyCatalog(t)
	before := load(t, root)
	var chs []Change
	for id, p := range before.Products {
		chs = append(chs, Change{Kind: Products, ID: id, Body: catalog.ProductCUE(before, p)})
	}
	for id, r := range before.Requirements {
		chs = append(chs, Change{Kind: Requirements, ID: id, Body: catalog.RequirementCUE(before, r)})
	}
	for id, cat := range before.Categories {
		chs = append(chs, Change{Kind: Categories, ID: id, Body: catalog.CategoryCUE(cat)})
	}
	for id, d := range before.Denominators {
		chs = append(chs, Change{Kind: Denominators, ID: id, Body: catalog.DenominatorCUE(d)})
	}
	if err := New(root).Apply(chs...); err != nil {
		t.Fatal(err)
	}
	after := load(t, root)
	for id, p := range before.Products {
		if a, b := catalog.ProductCUE(before, p), catalog.ProductCUE(after, after.Products[id]); a != b {
			t.Errorf("product %s changed:\n%s\n---\n%s", id, a, b)
		}
	}
	for id, r := range before.Requirements {
		if a, b := catalog.RequirementCUE(before, r), catalog.RequirementCUE(after, after.Requirements[id]); a != b {
			t.Errorf("requirement %s changed:\n%s\n---\n%s", id, a, b)
		}
	}
	if len(after.Denominators) != len(before.Denominators) || len(after.Categories) != len(before.Categories) {
		t.Error("entity counts changed")
	}
}

func TestCreateDeleteAndRollback(t *testing.T) {
	root := copyCatalog(t)
	ed := New(root)
	c := load(t, root)

	// New entity in its own file.
	p := c.Products["redis-cloud"]
	p.ID, p.Name = "copy-of-redis", "Copy"
	err := ed.Apply(Change{Kind: Products, ID: p.ID, Body: catalog.ProductCUE(c, p), NewFile: "catalog/products/cache/copy_of_redis.cue"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := load(t, root).Products["copy-of-redis"]; !ok {
		t.Fatal("created product missing")
	}

	// Delete it again: the file should disappear.
	if err := ed.Apply(Change{Kind: Products, ID: "copy-of-redis", Delete: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "catalog/products/cache/copy_of_redis.cue")); !os.IsNotExist(err) {
		t.Fatal("empty file should be removed")
	}

	// Deleting one entity from a multi-entity file keeps the others.
	if err := ed.Apply(Change{Kind: Products, ID: "sample-cloudconfig", Delete: true}); err != nil {
		t.Fatal(err)
	}
	c2 := load(t, root)
	if _, ok := c2.Products["sample-cloudconfig"]; ok {
		t.Fatal("not deleted")
	}
	if _, ok := c2.Products["sample-flagship"]; !ok {
		t.Fatal("sibling entity lost")
	}

	// An invalid change (category used by products) is rolled back.
	before, _ := os.ReadFile(filepath.Join(root, "catalog/categories.cue"))
	err = ed.Apply(Change{Kind: Categories, ID: "cache", Delete: true})
	if err == nil || !strings.Contains(err.Error(), "not saved") {
		t.Fatalf("want rollback error, got %v", err)
	}
	after, _ := os.ReadFile(filepath.Join(root, "catalog/categories.cue"))
	if string(before) != string(after) {
		t.Fatal("file not restored after failed change")
	}

	// New category appended to the existing categories file.
	err = ed.Apply(Change{Kind: Categories, ID: "email", Body: catalog.CategoryCUE(catalog.Category{Name: "Email", Denominators: []string{"requests"}})})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := load(t, root).Categories["email"]; !ok {
		t.Fatal("category not appended")
	}
}
