package catalog

import (
	"fmt"
	"strings"
	"time"
)

// ScaffoldProduct renders a product .cue file for a category with every
// denominator set to "unknown", so research starts from a complete checklist.
func ScaffoldProduct(c *Catalog, category, id, name, vendor, hosting, url string) (string, error) {
	cat, ok := c.Categories[category]
	if !ok {
		return "", fmt.Errorf("unknown category %q", category)
	}
	if _, exists := c.Products[id]; exists {
		return "", fmt.Errorf("product %q already exists", id)
	}
	width := 0
	for _, d := range cat.Denominators {
		width = max(width, len(d))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "package budget\n\n")
	fmt.Fprintf(&b, "products: %q: {\n", id)
	fmt.Fprintf(&b, "\tname:          %q\n", name)
	fmt.Fprintf(&b, "\tvendor:        %q\n", vendor)
	fmt.Fprintf(&b, "\tcategory:      %q\n", category)
	fmt.Fprintf(&b, "\thosting:       %q // managed | cloud_provider | self_hosted | open_source\n", hosting)
	fmt.Fprintf(&b, "\tpricing_url:   %q\n", url)
	fmt.Fprintf(&b, "\tlast_verified: %q\n", time.Now().Format("2006-01-02"))
	fmt.Fprintf(&b, "\tstatus:        \"draft\"\n\n")
	fmt.Fprintf(&b, "\t// One entry per plan. Replace each unknown with metered / cap / unlimited / unsupported.\n")
	fmt.Fprintf(&b, "\tofferings: \"TODO-plan\": {\n")
	fmt.Fprintf(&b, "\t\tname:             \"TODO plan name\"\n")
	fmt.Fprintf(&b, "\t\tbase_monthly_usd: 0\n")
	fmt.Fprintf(&b, "\t\tdenominators: {\n")
	for _, d := range cat.Denominators {
		unit := c.Denominators[d].Unit
		fmt.Fprintf(&b, "\t\t\t%s:%s {mode: \"unknown\"} // %s\n", d, strings.Repeat(" ", width-len(d)), unit)
	}
	fmt.Fprintf(&b, "\t\t}\n\t}\n\n\tdependencies: []\n}\n")
	return b.String(), nil
}
