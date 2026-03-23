package annotations

// SummaryQuery defines parameters for the annotation
// summary aggregation endpoint.
type SummaryQuery struct {
	OrgID        int64    `json:"orgId"`
	From         int64    `json:"from"`
	To           int64    `json:"to"`
	DashboardUID string   `json:"dashboardUID"`
	Tags         []string `json:"tags"`
	// PivotTagKey, when set, causes the query to pivot
	// annotation counts by the distinct values of this
	// tag key. For example, pivoting on "env" produces
	// one column per unique value ("prod", "staging", …).
	PivotTagKey string `json:"pivotTagKey"`
	Limit       int64  `json:"limit"`
}

// SummaryResult holds one row of the annotation summary.
type SummaryResult struct {
	DashboardUID string         `json:"dashboardUID"`
	Total        int64          `json:"total"`
	Pivots       map[string]int `json:"pivots,omitempty"`
}
