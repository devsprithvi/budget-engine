package budget

// SAMPLE DATA: fictional product with made-up prices.
// Shows graduated storage tiers, an "unsupported" denominator and an "unknown" one.

products: "sample-edge-kv": {
	name:          "Edge KV (sample)"
	vendor:        "Sample Vendor B"
	category:      "cache"
	hosting:       "managed"
	pricing_url:   "https://example.com/edge-kv/pricing"
	last_verified: "2026-12-01"
	status:        "draft"
	notes:         "Fictional HTTP-only KV store."
	offerings: {
		"serverless": {
			name:             "Serverless"
			base_monthly_usd: 0
			billing:          "usage"
			denominators: {
				storage_gb:   {mode: "metered", tiers: [{up_to: 1, rate_usd: 0}, {up_to: 10, rate_usd: 0.5}, {rate_usd: 0.3}]}
				requests:     {mode: "metered", free: 1000000, per: 1000000, rate_usd: 0.5}
				bandwidth_gb: {mode: "unknown", note: "Pricing page doesn't say"}
				ops_per_sec:  {mode: "cap", limit: 1000, on_exceed: "throttled"}
				connections:  {mode: "unsupported", note: "HTTP only, no Redis protocol"}
			}
		}
	}
	dependencies: []
}
