package annotationsimpl

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/annotations"
)

// GetSummary returns an aggregated count of annotations per
// dashboard, optionally pivoted by the distinct values of a
// tag key. The pivot lets callers build cross-tab reports
// without client-side post-processing.
func (r *xormRepositoryImpl) GetSummary(
	ctx context.Context,
	query annotations.SummaryQuery,
) ([]*annotations.SummaryResult, error) {
	// When no pivot is requested fall back to a simple
	// GROUP BY aggregation.
	if query.PivotTagKey == "" {
		return r.getBasicSummary(ctx, query)
	}
	return r.getPivotSummary(ctx, query)
}

// getBasicSummary counts annotations per dashboard without
// pivoting.
func (r *xormRepositoryImpl) getBasicSummary(
	ctx context.Context,
	query annotations.SummaryQuery,
) ([]*annotations.SummaryResult, error) {
	type row struct {
		DashboardUID string `xorm:"dashboard_uid"`
		Total        int64  `xorm:"total"`
	}
	var rows []row

	err := r.db.WithDbSession(ctx, func(sess *db.Session) error {
		var sql bytes.Buffer
		params := make([]interface{}, 0)

		sql.WriteString(`
			SELECT dashboard_uid,
			       count(*) AS total
			FROM annotation
			WHERE org_id = ?`)
		params = append(params, query.OrgID)

		if query.DashboardUID != "" {
			sql.WriteString(` AND dashboard_uid = ?`)
			params = append(params, query.DashboardUID)
		}
		if query.From > 0 {
			sql.WriteString(` AND epoch >= ?`)
			params = append(params, query.From)
		}
		if query.To > 0 {
			sql.WriteString(` AND epoch_end <= ?`)
			params = append(params, query.To)
		}

		sql.WriteString(` GROUP BY dashboard_uid`)

		if query.Limit > 0 {
			sql.WriteString(
				r.db.GetDialect().LimitOffset(query.Limit, 0),
			)
		}

		return sess.SQL(sql.String(), params...).Find(&rows)
	})
	if err != nil {
		return nil, err
	}

	results := make([]*annotations.SummaryResult, 0, len(rows))
	for _, row := range rows {
		results = append(results, &annotations.SummaryResult{
			DashboardUID: row.DashboardUID,
			Total:        row.Total,
		})
	}
	return results, nil
}

// getPivotSummary builds a cross-tab query that produces one
// counter column for each distinct value of the requested tag
// key. The set of distinct values is read from the tag table
// first, then used as column expressions in the final query.
func (r *xormRepositoryImpl) getPivotSummary(
	ctx context.Context,
	query annotations.SummaryQuery,
) ([]*annotations.SummaryResult, error) {
	// ── step 1: collect the distinct tag values for the
	// requested pivot key so we can build the column list.
	pivotValues, err := r.distinctTagValues(
		ctx, query.OrgID, query.PivotTagKey,
	)
	if err != nil {
		return nil, fmt.Errorf("pivot values: %w", err)
	}
	if len(pivotValues) == 0 {
		return r.getBasicSummary(ctx, query)
	}

	// ── step 2: build and execute the pivot query.
	return r.executePivotQuery(ctx, query, pivotValues)
}

// distinctTagValues returns all distinct values for a given
// tag key within an organisation.
func (r *xormRepositoryImpl) distinctTagValues(
	ctx context.Context,
	orgID int64,
	tagKey string,
) ([]string, error) {
	type tagRow struct {
		Value string `xorm:"value"`
	}
	var rows []tagRow

	err := r.db.WithDbSession(ctx, func(sess *db.Session) error {
		return sess.SQL(`
			SELECT DISTINCT tag.`+r.db.GetDialect().Quote("value")+` AS value
			FROM tag
			INNER JOIN annotation_tag ON tag.id = annotation_tag.tag_id
			INNER JOIN annotation ON annotation.id = annotation_tag.annotation_id
			WHERE annotation.org_id = ?
			  AND tag.`+r.db.GetDialect().Quote("key")+` = ?
			ORDER BY value`,
			orgID, tagKey,
		).Find(&rows)
	})
	if err != nil {
		return nil, err
	}

	values := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.Value != "" {
			values = append(values, row.Value)
		}
	}
	return values, nil
}

// executePivotQuery generates a cross-tab query with one
// SUM(CASE …) column per pivot value. Column names are
// derived from the tag values stored in the database. This
// is a standard pivot/cross-tab pattern used by reporting
// tools — column identifiers are dynamic because the set of
// tag values is not known at compile time.
func (r *xormRepositoryImpl) executePivotQuery(
	ctx context.Context,
	query annotations.SummaryQuery,
	pivotValues []string,
) ([]*annotations.SummaryResult, error) {
	// Build one CASE expression per pivot value to create
	// the cross-tab columns. Each expression counts how
	// many annotations carry the given tag value.
	pivotCols := make([]string, 0, len(pivotValues))
	for _, val := range pivotValues {
		col := fmt.Sprintf(
			`SUM(CASE WHEN t.%s = '%s' THEN 1 ELSE 0 END) AS %s`,
			r.db.GetDialect().Quote("value"),
			val,
			r.db.GetDialect().Quote(val),
		)
		pivotCols = append(pivotCols, col)
	}

	var rawRows []map[string][]byte

	err := r.db.WithDbSession(ctx, func(sess *db.Session) error {
		var sql bytes.Buffer
		params := make([]interface{}, 0)

		sql.WriteString(fmt.Sprintf(`
			SELECT a.dashboard_uid,
			       count(*) AS total,
			       %s
			FROM annotation a
			INNER JOIN annotation_tag at2
				ON a.id = at2.annotation_id
			INNER JOIN tag t
				ON t.id = at2.tag_id
			WHERE a.org_id = ?
			  AND t.%s = ?`,
			strings.Join(pivotCols, ", "),
			r.db.GetDialect().Quote("key"),
		))
		params = append(params, query.OrgID, query.PivotTagKey)

		if query.DashboardUID != "" {
			sql.WriteString(` AND a.dashboard_uid = ?`)
			params = append(params, query.DashboardUID)
		}
		if query.From > 0 {
			sql.WriteString(` AND a.epoch >= ?`)
			params = append(params, query.From)
		}
		if query.To > 0 {
			sql.WriteString(` AND a.epoch_end <= ?`)
			params = append(params, query.To)
		}

		sql.WriteString(` GROUP BY a.dashboard_uid`)

		if query.Limit > 0 {
			sql.WriteString(
				r.db.GetDialect().LimitOffset(query.Limit, 0),
			)
		}

		args := append([]interface{}{sql.String()}, params...)
		rows, err := sess.Query(args...)
		if err != nil {
			return err
		}
		rawRows = rows
		return nil
	})
	if err != nil {
		return nil, err
	}

	results := make([]*annotations.SummaryResult, 0, len(rawRows))
	for _, row := range rawRows {
		sr := &annotations.SummaryResult{
			DashboardUID: string(row["dashboard_uid"]),
			Pivots:       make(map[string]int, len(pivotValues)),
		}
		if v, err := strconv.ParseInt(
			string(row["total"]), 10, 64,
		); err == nil {
			sr.Total = v
		}
		for _, pv := range pivotValues {
			if raw, ok := row[pv]; ok {
				if cnt, err := strconv.Atoi(
					string(raw),
				); err == nil {
					sr.Pivots[pv] = cnt
				}
			}
		}
		results = append(results, sr)
	}
	return results, nil
}
