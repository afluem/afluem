package httpapi

import (
	"context"
	"errors"
	"time"

	"github.com/afluem/afluem/internal/reports"
)

// reportsRetention is the configured retention, or the default.
func (s Server) reportsRetention() time.Duration {
	if s.instance.ReportsRetention > 0 {
		return s.instance.ReportsRetention
	}
	return 396 * 24 * time.Hour
}

// GetReportCatalog lists the datasets of custom reports.
func (s Server) GetReportCatalog(_ context.Context, _ GetReportCatalogRequestObject) (GetReportCatalogResponseObject, error) {
	out := GetReportCatalog200JSONResponse{Data: []ReportDataset{}}
	fields := func(in []reports.Field) []ReportField {
		res := make([]ReportField, len(in))
		for i, f := range in {
			res[i] = ReportField{Name: f.Name, Label: f.Label, Description: f.Description}
			if f.Unit != "" {
				u := ReportFieldUnit(f.Unit)
				res[i].Unit = &u
			}
			if f.Group != "" {
				res[i].Group = &f.Group
			}
			if f.Better != reports.BetterNone {
				b := ReportFieldBetter(f.Better)
				res[i].Better = &b
			}
		}
		return res
	}
	for _, d := range reports.Catalog() {
		grans := []ReportDatasetGranularities{}
		for _, g := range d.Granularities() {
			grans = append(grans, ReportDatasetGranularities(g))
		}
		out.Data = append(out.Data, ReportDataset{Name: d.Name, Label: d.Label, Description: d.Description, Granularities: grans, Dimensions: fields(d.Dimensions), Metrics: fields(d.Metrics)})
	}
	return out, nil
}

// definitionOf turns the API's report query into the engine's definition.
func definitionOf(b ReportQuery) (reports.Definition, error) {
	for _, err := range []error{
		checkEnum(b.Granularity, "granularity must be 5m, hour, day, week or month"),
		checkEnum(b.Window, "window must be one of 1h, 24h, 7d, 30d, 90d, 365d"),
		checkEnum(b.Compare, "compare must be none or previous_period"),
	} {
		if err != nil {
			return reports.Definition{}, err
		}
	}
	def := reports.Definition{Dataset: b.Dataset, Metrics: b.Metrics, ComparePrevious: b.Compare != nil && *b.Compare == ReportQueryComparePreviousPeriod}
	if b.Dimensions != nil {
		def.Dimensions = *b.Dimensions
	}
	if b.Granularity != nil {
		def.Granularity = string(*b.Granularity)
	}
	if b.Window != nil {
		def.Window = string(*b.Window)
	}
	if b.Start != nil {
		def.Start = *b.Start
	}
	if b.End != nil {
		def.End = *b.End
	}
	if b.Filters != nil {
		def.Filters = *b.Filters
	}
	if b.Sort != nil {
		if err := checkEnum(b.Sort.Order, "sort order must be asc or desc"); err != nil {
			return reports.Definition{}, err
		}
		def.SortBy = b.Sort.Metric
		def.Ascending = b.Sort.Order != nil && *b.Sort.Order == ReportSortOrderAsc
	}
	if b.Limit != nil {
		if *b.Limit < 1 {
			return reports.Definition{}, badRequest("limit must be between 1 and 1000")
		}
		def.Limit = *b.Limit
	}
	return def, nil
}

// runDefinition runs def and answers its result.
func (s Server) runDefinition(ctx context.Context, def reports.Definition) (ReportResult, error) {
	res, err := s.reports().Run(ctx, def)
	if err != nil {
		return ReportResult{}, reportError(err)
	}
	out := ReportResult{Start: res.Start, End: res.End, Totals: ReportValues(res.Totals), Rows: make([]ReportRow, len(res.Rows))}
	if res.Granularity != "" {
		g := ReportResultGranularity(res.Granularity)
		out.Granularity = &g
	}
	if def.ComparePrevious {
		v := ReportValues(res.PreviousTotals)
		out.PreviousTotals = &v
	}
	for i, r := range res.Rows {
		row := ReportRow{Dimensions: map[string]ReportDimensionValue{}, Other: r.Other, Values: ReportValues(r.Values)}
		for d, v := range r.Dimensions {
			row.Dimensions[d] = ReportDimensionValue{Key: v.Key, Label: v.Label}
		}
		if !r.Time.IsZero() {
			t := r.Time
			row.Time = &t
		}
		if def.ComparePrevious {
			v := ReportValues(r.Previous)
			row.Previous = &v
		}
		out.Rows[i] = row
	}
	return out, nil
}

// reportError answers an engine error: 400 for a definition it cannot
// run, 422 for one that asks too much.
func reportError(err error) error {
	var bad reports.Invalid
	var large reports.TooLarge
	switch {
	case errors.As(err, &bad):
		return badRequest(bad.Reason)
	case errors.As(err, &large):
		return unprocessable(large.Reason)
	}
	return err
}

// QueryReport runs a custom report.
func (s Server) QueryReport(ctx context.Context, req QueryReportRequestObject) (QueryReportResponseObject, error) {
	if req.Body == nil {
		return nil, badRequest("the body must be a report")
	}
	def, err := definitionOf(*req.Body)
	if err != nil {
		return nil, err
	}
	res, err := s.runDefinition(ctx, def)
	if err != nil {
		return nil, err
	}
	return QueryReport200JSONResponse(res), nil
}
