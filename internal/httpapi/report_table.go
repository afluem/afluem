package httpapi

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// reportTable is a report's rows as text cells under named columns: the
// time with a granularity, each dimension's label and id, each metric
// and, with the previous period, <metric>_previous.
type reportTable struct {
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
}

func tableOf(def ReportQuery, res ReportResult) reportTable {
	var dims []string
	if def.Dimensions != nil {
		dims = *def.Dimensions
	}
	compare := res.PreviousTotals != nil
	var t reportTable
	if res.Granularity != nil {
		t.Columns = append(t.Columns, "time")
	}
	for _, d := range dims {
		t.Columns = append(t.Columns, d, d+"_id")
	}
	t.Columns = append(t.Columns, def.Metrics...)
	if compare {
		for _, m := range def.Metrics {
			t.Columns = append(t.Columns, m+"_previous")
		}
	}
	number := func(v ReportValues, m string) string {
		if v == nil || v[m] == nil {
			return ""
		}
		return strconv.FormatFloat(*v[m], 'f', -1, 64)
	}
	t.Rows = make([][]string, 0, len(res.Rows))
	for _, r := range res.Rows {
		var row []string
		if res.Granularity != nil {
			at := ""
			if r.Time != nil {
				at = r.Time.UTC().Format("2006-01-02T15:04:05Z")
			}
			row = append(row, at)
		}
		for _, d := range dims {
			if r.Other {
				row = append(row, "other", "")
				continue
			}
			v := r.Dimensions[d]
			row = append(row, v.Label, v.Key)
		}
		for _, m := range def.Metrics {
			row = append(row, number(r.Values, m))
		}
		if compare {
			var prev ReportValues
			if r.Previous != nil {
				prev = *r.Previous
			}
			for _, m := range def.Metrics {
				row = append(row, number(prev, m))
			}
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

// reportAnswer is a report as the MCP tools answer it.
type reportAnswer struct {
	Start          time.Time     `json:"start"`
	End            time.Time     `json:"end"`
	Granularity    string        `json:"granularity,omitempty"`
	Totals         ReportValues  `json:"totals"`
	PreviousTotals *ReportValues `json:"previous_totals,omitempty"`
	reportTable
}

func reportAnswerOf(def ReportQuery, res ReportResult) reportAnswer {
	out := reportAnswer{Start: res.Start, End: res.End, Totals: res.Totals, PreviousTotals: res.PreviousTotals, reportTable: tableOf(def, res)}
	if res.Granularity != nil {
		out.Granularity = string(*res.Granularity)
	}
	return out
}

// csvCell keeps a spreadsheet from reading a text cell as a formula.
func csvCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		if _, err := strconv.ParseFloat(v, 64); err != nil {
			return "'" + v
		}
	}
	return v
}

func (t reportTable) csv() ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	if err := w.Write(t.Columns); err != nil {
		return nil, err
	}
	for _, r := range t.Rows {
		cells := make([]string, len(r))
		for i, v := range r {
			cells[i] = csvCell(v)
		}
		if err := w.Write(cells); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

// fileName is a CSV file name made of the report's name.
func fileName(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.TrimSuffix(b.String(), "-")
	if out == "" {
		out = "report"
	}
	return out + ".csv"
}

// runSaved runs a report the caller may see and answers its definition
// with the result.
func (s Server) runSaved(ctx context.Context, id string) (SavedReport, ReportResult, error) {
	got, err := s.GetReport(ctx, GetReportRequestObject{Id: id})
	if err != nil {
		return SavedReport{}, ReportResult{}, err
	}
	r := SavedReport(got.(GetReport200JSONResponse))
	def, err := definitionOf(r.Definition)
	if err != nil {
		return r, ReportResult{}, err
	}
	res, err := s.runDefinition(ctx, def)
	return r, res, err
}

// ExportReport runs a saved report and answers its rows as CSV.
func (s Server) ExportReport(ctx context.Context, req ExportReportRequestObject) (ExportReportResponseObject, error) {
	if err := checkEnum(req.Params.Format, "format must be csv"); err != nil {
		return nil, err
	}
	r, res, err := s.runSaved(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	body, err := tableOf(r.Definition, res).csv()
	if err != nil {
		return nil, fmt.Errorf("export report: %w", err)
	}
	disposition := `attachment; filename="` + fileName(r.Name) + `"`
	return ExportReport200TextcsvResponse{Body: bytes.NewReader(body), ContentLength: int64(len(body)), Headers: ExportReport200ResponseHeaders{ContentDisposition: &disposition}}, nil
}
