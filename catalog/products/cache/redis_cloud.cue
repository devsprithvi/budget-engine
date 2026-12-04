package budget

products: "redis-cloud": {
	name:          "Redis Cloud"
	vendor:        "Redis"
	category:      "cache"
	hosting:       "managed"
	pricing_url:   "https://redis.io/pricing/"
	last_verified: "2026-11-15"
	status:        "draft"
	offerings: {
		"essentials-1gb": {
			name:             "Essentials 1GB"
			base_monthly_usd: 18
			denominators: {
				storage_gb:   {mode: "cap", limit: 1}
				requests:     {mode: "unlimited", note: "Not charged or capped per request"}
				bandwidth_gb: {mode: "cap", limit: 200}
				ops_per_sec:  {mode: "cap", limit: 2000}
				connections:  {mode: "cap", limit: 1024}
			}
		}
	}
	dependencies: []
}
