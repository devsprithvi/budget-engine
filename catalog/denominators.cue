package budget

// Shared denominator registry. Categories pick from these keys.

denominators: {
	// --- data / infra ---
	storage_gb:   {unit: "GB", aggregation: "average", description: "Data held, averaged over the month"}
	requests:     {unit: "requests", aggregation: "monthly_total", description: "Commands / API calls per month"}
	bandwidth_gb: {unit: "GB", aggregation: "monthly_total", description: "Network egress per month"}
	ops_per_sec:  {unit: "ops/s", aggregation: "peak", description: "Peak operations per second"}
	connections:  {unit: "conns", aggregation: "peak", description: "Peak concurrent connections"}

	// --- product / SaaS ---
	seats:               {unit: "seats", aggregation: "peak", description: "Team members with dashboard access"}
	mau:                 {unit: "MAU", aggregation: "monthly_total", description: "Monthly active end users / contexts"}
	flag_evaluations:    {unit: "evals", aggregation: "monthly_total", description: "Server/client flag evaluations per month"}
	service_connections: {unit: "SDK conns", aggregation: "peak", description: "Server-side SDK instances / streaming connections"}
	environments:        {unit: "envs", aggregation: "peak", description: "Environments (dev, staging, prod, ...)"}
	projects:            {unit: "projects", aggregation: "peak", description: "Projects / apps managed"}
	config_requests:     {unit: "requests", aggregation: "monthly_total", description: "Config fetch API calls per month"}
	config_received:     {unit: "configs", aggregation: "monthly_total", description: "Configuration payloads delivered per month"}
}
