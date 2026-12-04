package budget

requirements: "session-cache": {
	name:        "Session + rate-limit cache (launch)"
	category:    "cache"
	description: "Login sessions and API rate-limit counters at launch traffic"
	usage: {
		storage_gb:   0.5
		requests:     3000000
		bandwidth_gb: 20
		ops_per_sec:  200
		connections:  100
	}
	max_monthly_usd: 25
}
