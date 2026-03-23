package api

import (
	"context"
	"net/http"

	"github.com/grafana/grafana/pkg/api/response"
	"github.com/grafana/grafana/pkg/services/annotations"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
)

// summaryProvider is satisfied by annotation stores that
// support the summary aggregation query.
type summaryProvider interface {
	GetSummary(ctx context.Context, query annotations.SummaryQuery) ([]*annotations.SummaryResult, error)
}

// swagger:route GET /annotations/summary annotations getAnnotationSummary
//
// Annotation summary.
//
// Returns per-dashboard annotation counts, optionally pivoted
// by a tag key for cross-tab reporting.
//
// Responses:
// 200: getAnnotationSummaryResponse
// 401: unauthorisedError
// 500: internalServerError
func (hs *HTTPServer) GetAnnotationSummary(c *contextmodel.ReqContext) response.Response {
	query := annotations.SummaryQuery{
		OrgID:        c.GetOrgID(),
		From:         c.QueryInt64("from"),
		To:           c.QueryInt64("to"),
		DashboardUID: c.Query("dashboardUID"),
		PivotTagKey:  c.Query("pivotTagKey"),
		Limit:        c.QueryInt64("limit"),
	}

	if query.Limit == 0 {
		query.Limit = 50
	}

	// Cap the maximum number of results to avoid overly
	// expensive aggregation queries.
	if query.Limit > 500 {
		query.Limit = 500
	}

	provider, ok := hs.annotationsRepo.(summaryProvider)
	if !ok {
		return response.Error(
			http.StatusNotImplemented,
			"Annotation summary not supported", nil,
		)
	}

	items, err := provider.GetSummary(c.Req.Context(), query)
	if err != nil {
		return response.Error(
			http.StatusInternalServerError,
			"Failed to get annotation summary", err,
		)
	}

	return response.JSON(http.StatusOK, items)
}
