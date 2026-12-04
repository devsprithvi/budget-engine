// Budget Engine pricing schema.
//
// Every .cue file under schema/, catalog/ and requirements/ is loaded as one
// CUE package, so products, categories and requirements can reference each
// other by key. CUE enforces shape and completeness; `budget vet` adds
// cross-checks and research warnings on top.
package budget

#Date: =~"^[0-9]{4}-[0-9]{2}-[0-9]{2}$"

// ---------------------------------------------------------------------------
// Denominators: the registry of every unit a vendor can charge or cap on.
// Add a key here once, then reuse it across categories.
// ---------------------------------------------------------------------------
#Denominator: {
	key:  string
	unit: string // shown next to quantities: "GB", "requests", "ops/s"
	// How a requirement expresses usage for this denominator:
	//   monthly_total: summed over the month (requests, egress GB)
	//   peak:          highest concurrent/instant level (connections, ops/s)
	//   average:       average level held over the month (stored GB)
	aggregation: "monthly_total" | "peak" | "average"
	description: string
}

denominators: [string]~(K,_): #Denominator & {key: K}

// ---------------------------------------------------------------------------
// Categories: a problem space ("cache", "feature_flags"). The denominator list
// is the contract: every offering of every product in the category must state
// how it treats each one, even if the answer is "unknown".
// ---------------------------------------------------------------------------
#Category: {
	id:          string
	name:        string
	description: string | *""
	denominators: [string, ...string]
}

categories: [string]~(ID,_): #Category & {id: ID}

// ---------------------------------------------------------------------------
// Price terms for one denominator of one offering.
// ---------------------------------------------------------------------------
#Price: #Metered | #Cap | #Unlimited | #Unsupported | #Unknown

// Pay per unit beyond a free allowance. Use rate_usd for a flat rate or
// tiers for graduated pricing (exactly one of them).
#Metered: {
	mode:      "metered"
	free:      *0 | number & >=0 // included units before billing starts
	per:       *1 | number & >0  // rate applies per this many units
	rate_usd?: number & >=0
	tiers?: [#Tier, ...#Tier]
	limit?: number & >0 // hard ceiling even when paying
	note?:  string
}

// Graduated tier. up_to counts billable units (after `free`); the last tier
// omits up_to.
#Tier: {
	up_to?:   number & >0
	rate_usd: number & >=0
}

// Included up to a hard limit; no per-unit charge.
#Cap: {
	mode:      "cap"
	limit:     number & >=0
	on_exceed: *"blocked" | "throttled" | "upgrade"
	note?:     string
}

// Included with no charge and no practical limit.
#Unlimited: {
	mode:  "unlimited"
	note?: string
}

// The offering cannot provide this at all (infeasible if usage > 0).
#Unsupported: {
	mode:  "unsupported"
	note?: string
}

// Not researched yet. Quotes that touch it are marked incomplete.
#Unknown: {
	mode:  "unknown"
	note?: string
}

// ---------------------------------------------------------------------------
// Products and offerings (plans).
// ---------------------------------------------------------------------------
#Offering: {
	id:               string
	name:             string | *id
	base_monthly_usd: number & >=0
	min_monthly_usd?: number & >=0 // minimum spend / commit floor
	billing:          *"monthly" | "annual" | "usage"
	notes?:           string
	features: [...string]
	denominators: [string]: #Price
}

#Dependency: {
	product:          string // product id, ideally one in this catalog
	offering?:        string
	reason:           string
	est_monthly_usd?: number & >=0 // added to quote totals when set
}

#Product: {
	id:            string
	name:          string
	vendor:        string
	category:      string
	hosting:       "managed" | "cloud_provider" | "self_hosted" | "open_source"
	pricing_url:   string
	last_verified: #Date
	status:        *"draft" | "verified" | "stale"
	notes?:        string
	offerings: [string]~(PID,_): #Offering & {id: PID}
	dependencies: [...#Dependency]
}

products: [string]~(ID,_): #Product & {
	id:       ID
	category: string
	// Completeness: each offering must declare every denominator its category
	// tracks. A missing one stays an incomplete #Price and fails `budget vet`.
	offerings: [string]: denominators: {
		for d in categories[category].denominators {(d): _}
	}
}

// ---------------------------------------------------------------------------
// Requirements: a usage profile to price against every offering in a category.
// ---------------------------------------------------------------------------
#Requirement: {
	id:           string
	name:         string
	category:     string
	description?: string
	usage: [string]: number & >=0
	max_monthly_usd?: number & >0
}

// Usage may be partial: a denominator left out is "not evaluated" (not
// priced, not limit-checked), which is different from an explicit 0.
requirements: [string]~(ID,_): #Requirement & {
	id:       ID
	category: string
	_cat:     categories[category] // the category must exist
}
