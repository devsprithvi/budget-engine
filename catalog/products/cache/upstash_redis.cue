package budget

products: "upstash-redis": {
	name:          "Upstash Redis"
	vendor:        "Upstash"
	category:      "cache"
	hosting:       "managed"
	pricing_url:   "https://upstash.com/pricing/redis"
	last_verified: "2026-11-05"
	status:        "draft"
	offerings: {
		"payg": {
			name:             "Pay-As-You-Go"
			base_monthly_usd: 0
			billing:          "usage"
			denominators: {
				storage_gb:   {mode: "metered", rate_usd: 0.25}
				requests:     {mode: "metered", per: 100000, rate_usd: 0.2}
				bandwidth_gb: {mode: "metered", free: 200, rate_usd: 0.03}
				ops_per_sec:  {mode: "cap", limit: 10000}
				connections:  {mode: "unlimited", note: "Stateless HTTP, no connection cap"}
			}
		}
		"fixed-1gb": {
			name:             "Fixed 1GB"
			base_monthly_usd: 20
			denominators: {
				storage_gb:   {mode: "cap", limit: 1}
				requests:     {mode: "unlimited"}
				bandwidth_gb: {mode: "cap", limit: 100}
				ops_per_sec:  {mode: "cap", limit: 10000}
				connections:  {mode: "unlimited"}
			}
		}
	}
	dependencies: []
}
