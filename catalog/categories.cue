package budget

categories: {
	cache: {
		name:         "Cache / key-value"
		description:  "Managed Redis-compatible caches and KV stores"
		denominators: ["storage_gb", "requests", "bandwidth_gb", "ops_per_sec", "connections"]
	}

	// Add products from the UI (Manage → + Product) or `budget scaffold`;
	// both start every denominator as "unknown" to research.
	feature_flags: {
		name:         "Feature flags"
		description:  "Flag management: SaaS (LaunchDarkly-style), cloud-native (AWS AppConfig), self-hosted"
		denominators: ["seats", "mau", "flag_evaluations", "service_connections", "environments", "projects", "config_requests", "config_received"]
	}
}
