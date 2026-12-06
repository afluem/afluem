package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
)

func TestReportsAnswerTheCatalogAndAQuery(t *testing.T) {
	pool := connectiontest.Database(t)
	a := newAPI(t, pool)
	var catalog ReportCatalog
	a.do(http.MethodGet, "/v1/reports/catalog", "", http.StatusOK, &catalog)
	if len(catalog.Data) != 6 || catalog.Data[0].Name != "deliveries" || catalog.Data[1].Name != "replies" || catalog.Data[4].Name != "tls_reports" || len(catalog.Data[0].Dimensions) != 4 || catalog.Data[0].Metrics[0].Unit == nil {
		t.Fatalf("catalog %+v", catalog)
	}
	deliveries, dmarc := catalog.Data[0], catalog.Data[3]
	if deliveries.Label != "Deliveries" || len(deliveries.Granularities) != 5 || dmarc.Granularities[0] != "day" || deliveries.Dimensions[0].Label != "Provider" || deliveries.Dimensions[0].Better != nil {
		t.Fatalf("datasets %+v", catalog.Data)
	}
	sent, rate := deliveries.Metrics[0], deliveries.Metrics[4]
	if sent.Label != "Sent" || sent.Better != nil || *sent.Group != "Volume" || rate.Label != "Delivered rate" || *rate.Better != ReportFieldBetterHigher || *rate.Unit != ReportFieldUnitRatio {
		t.Fatalf("metrics %+v %+v", sent, rate)
	}
	bucket := time.Now().UTC().Add(-time.Hour).Truncate(5 * time.Minute)
	if _, err := pool.Exec(t.Context(), `INSERT INTO delivery_rollups (bucket, mailbox, sending_domain, sent, delivered, returned)
		VALUES ($1, 'gmail', 'example.com', 10, 8, 2), ($1, 'outlook', 'example.com', 5, 5, 0)`, bucket); err != nil {
		t.Fatal(err)
	}
	var res ReportResult
	a.do(http.MethodPost, "/v1/reports/query", `{"dataset":"deliveries","metrics":["sent","returned_rate"],"dimensions":["provider"],"window":"24h","sort":{"metric":"returned_rate"},"compare":"previous_period"}`, http.StatusOK, &res)
	if v := res.Totals["sent"]; v == nil || *v != 15 {
		t.Fatalf("totals %v", res.Totals)
	}
	if len(res.Rows) != 2 || res.Rows[0].Dimensions["provider"].Label != "Gmail" || *res.Rows[0].Values["returned_rate"] != 0.2 || res.Rows[0].Time != nil || res.PreviousTotals == nil || res.Rows[0].Previous == nil {
		t.Fatalf("rows %+v", res)
	}
	a.do(http.MethodPost, "/v1/reports/query", `{"dataset":"deliveries","metrics":["opens"],"window":"24h"}`, http.StatusBadRequest, nil)
	a.do(http.MethodPost, "/v1/reports/query", `{"dataset":"deliveries","metrics":["sent"],"window":"weekly"}`, http.StatusBadRequest, nil)
	a.do(http.MethodPost, "/v1/reports/query", `{"dataset":"deliveries","metrics":["sent"],"window":"7d","granularity":"5m"}`, http.StatusUnprocessableEntity, nil)
}
