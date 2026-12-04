package budget

// SAMPLE DATA: fictional products with made-up prices, for exploring the app.
// Delete the catalog/samples/ folder (then Sync) to remove all of it.

// SaaS-style: seats + MAU tiers, minimum spend, caps on the free plan.
products: "sample-flagship": {
	name:          "Flagship (sample)"
	vendor:        "Sample Vendor A"
	category:      "feature_flags"
	hosting:       "managed"
	pricing_url:   "https://example.com/flagship/pricing"
	last_verified: "2026-12-01"
	status:        "verified"
	notes:         "Fictional. Shows caps, metered seats, graduated MAU tiers and a minimum spend."
	offerings: {
		"pro": {
			name:             "Pro"
			base_monthly_usd: 0
			min_monthly_usd:  100
			features:         ["percentage rollouts", "audit log", "SSO"]
			denominators: {
				seats:               {mode: "metered", rate_usd: 14}
				mau:                 {mode: "metered", free: 1000, per: 1000, tiers: [{up_to: 50000, rate_usd: 8}, {up_to: 500000, rate_usd: 5}, {rate_usd: 2}]}
				flag_evaluations:    {mode: "unlimited"}
				service_connections: {mode: "metered", free: 10, rate_usd: 10}
				environments:        {mode: "unlimited"}
				projects:            {mode: "cap", limit: 10}
				config_requests:     {mode: "unlimited"}
				config_received:     {mode: "unlimited"}
			}
		}
		"starter": {
			name:             "Starter"
			base_monthly_usd: 0
			features:         ["basic targeting"]
			denominators: {
				seats:               {mode: "cap", limit: 2}
				mau:                 {mode: "metered", free: 1000, per: 1000, rate_usd: 8}
				flag_evaluations:    {mode: "unlimited"}
				service_connections: {mode: "cap", limit: 5}
				environments:        {mode: "cap", limit: 2}
				projects:            {mode: "cap", limit: 1}
				config_requests:     {mode: "unlimited", note: "Not a billing unit for this vendor"}
				config_received:     {mode: "unlimited"}
			}
		}
	}
	dependencies: []
}

// Cloud-provider-style: pay per API call, plus a costed dependency.
products: "sample-cloudconfig": {
	name:          "CloudConfig (sample)"
	vendor:        "Sample Cloud"
	category:      "feature_flags"
	hosting:       "cloud_provider"
	pricing_url:   "https://example.com/cloudconfig/pricing"
	last_verified: "2026-12-01"
	status:        "verified"
	notes:         "Fictional. Flags are evaluated in your app; you pay for config fetches."

	offerings: "payg": {
		name:             "Pay per request"
		base_monthly_usd: 0
		billing:          "usage"
		denominators: {
			seats:               {mode: "unlimited", note: "Access via the cloud account's IAM"}
			mau:                 {mode: "unlimited"}
			flag_evaluations:    {mode: "unlimited", note: "Evaluated in-process"}
			service_connections: {mode: "unlimited"}
			environments:        {mode: "unlimited"}
			projects:            {mode: "unlimited"}
			config_requests:     {mode: "metered", per: 1000000, rate_usd: 0.20}
			config_received:     {mode: "metered", per: 1000000, rate_usd: 0.80}
		}
	}
	dependencies: [{
		product:         "sample-log-sink"
		reason:          "Audit events shipped to a log service"
		est_monthly_usd: 5
	}]
}

// Self-hosted / open source: free software, but a dependency costs money,
// and the enterprise plan still has a research gap (unknown).
products: "sample-openflags": {
	name:          "OpenFlags self-hosted (sample)"
	vendor:        "Sample OSS"
	category:      "feature_flags"
	hosting:       "open_source"
	pricing_url:   "https://example.com/openflags"
	last_verified: "2026-12-01"
	status:        "draft"
	notes:         "Fictional. Shows dependency costs and an unknown term."

	offerings: {
		"community": {
			name:             "Community (self-hosted)"
			base_monthly_usd: 0
			denominators: {
				seats:               {mode: "unlimited"}
				mau:                 {mode: "unlimited"}
				flag_evaluations:    {mode: "unlimited"}
				service_connections: {mode: "unlimited"}
				environments:        {mode: "unlimited"}
				projects:            {mode: "unlimited"}
				config_requests:     {mode: "unlimited"}
				config_received:     {mode: "unlimited"}
			}
		}
		"enterprise": {
			name:             "Enterprise"
			base_monthly_usd: 0
			min_monthly_usd:  500
			features:         ["SSO", "support SLA"]
			denominators: {
				seats:               {mode: "metered", rate_usd: 15}
				mau:                 {mode: "unknown", note: "Sales-quoted; not found on the pricing page"}
				flag_evaluations:    {mode: "unlimited"}
				service_connections: {mode: "unlimited"}
				environments:        {mode: "unlimited"}
				projects:            {mode: "unlimited"}
				config_requests:     {mode: "unlimited"}
				config_received:     {mode: "unlimited"}
			}
		}
	}
	dependencies: [{
		product:         "sample-vm"
		reason:          "Needs a small VM + Postgres to run"
		est_monthly_usd: 25
	}]
}

requirements: "sample-flags-launch": {
	name:        "Feature flags at launch (sample)"
	category:    "feature_flags"
	description: "5 engineers, 20k MAU, a few backend services"
	usage: {
		seats:               5
		mau:                 20000
		flag_evaluations:    50000000
		service_connections: 8
		environments:        3
		projects:            2
		config_requests:     2000000
		config_received:     2000000
	}
	max_monthly_usd: 150
}
