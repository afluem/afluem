package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/connection/connectiontest"
)

// member signs in a second user, a member, on the same handler as a.
func member(t *testing.T, a *api) *api {
	t.Helper()
	hash, err := auth.Hash(t.Context(), "another horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(t.Context(), `INSERT INTO users (email, name, role, password_hash, created_at) VALUES ('bia@example.com', 'Bia Rocha', 'member', $1, now())`, hash); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/login", strings.NewReader(`{"email":"bia@example.com","password":"another horse battery"}`))
	req.Header.Set("Content-Type", "application/json")
	a.h.ServeHTTP(rec, req)
	m := &api{t: t, h: a.h, aws: a.aws, pool: a.pool}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName && c.Value != "" {
			m.cookie = c
		}
	}
	if m.cookie == nil {
		t.Fatalf("member log in: %d %s", rec.Code, rec.Body)
	}
	return m
}

func TestSavedReportsAreSharedOrPrivateAndBuiltInsRun(t *testing.T) {
	pool := connectiontest.Database(t)
	admin := newAPI(t, pool)
	admin.signIn()
	bia := member(t, admin)

	var list SavedReportList
	bia.do(http.MethodGet, "/v1/reports", "", http.StatusOK, &list)
	if len(list.Data) != len(builtinReports) || !list.Data[0].Builtin || list.Data[0].Editable || list.Data[0].Id != "00000000-0000-7000-8000-000000000001" {
		t.Fatalf("built-ins %+v", list.Data)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO delivery_rollups (bucket, mailbox, sending_domain, sent, delivered) VALUES ($1, 'gmail', 'example.com', 10, 9)`,
		time.Now().UTC().Add(-time.Hour).Truncate(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	for _, b := range builtinReports {
		var res ReportResult
		bia.do(http.MethodPost, "/v1/reports/"+b.id+"/run", "", http.StatusOK, &res)
	}
	admin.do(http.MethodPatch, "/v1/reports/00000000-0000-7000-8000-000000000004", `{"name":"Mine"}`, http.StatusConflict, nil)

	var private, shared SavedReport
	bia.do(http.MethodPost, "/v1/reports", `{"name":"Gmail week","definition":{"dataset":"deliveries","metrics":["sent"],"window":"7d","filters":{"mailbox":["gmail"]}}}`, http.StatusCreated, &private)
	bia.do(http.MethodPost, "/v1/reports", `{"name":"Codes","shared":true,"definition":{"dataset":"replies","metrics":["attempts"],"dimensions":["code"],"window":"24h"}}`, http.StatusCreated, &shared)
	if !private.Editable || private.Shared || private.Author == nil || *private.Author != "Bia Rocha" || private.CreatedAt == nil {
		t.Fatalf("private %+v", private)
	}
	var res ReportResult
	bia.do(http.MethodPost, "/v1/reports/"+private.Id+"/run", "", http.StatusOK, &res)
	if v := res.Totals["sent"]; v == nil || *v != 10 {
		t.Fatalf("run %+v", res.Totals)
	}

	admin.do(http.MethodGet, "/v1/reports/"+private.Id, "", http.StatusNotFound, nil)
	admin.do(http.MethodPost, "/v1/reports/"+private.Id+"/run", "", http.StatusNotFound, nil)
	list = SavedReportList{}
	admin.do(http.MethodGet, "/v1/reports", "", http.StatusOK, &list)
	if n := len(list.Data); n != len(builtinReports)+1 || list.Data[n-1].Id != shared.Id || !list.Data[n-1].Editable {
		t.Fatalf("the admin sees %+v", list.Data)
	}
	var changed SavedReport
	admin.do(http.MethodPatch, "/v1/reports/"+shared.Id, `{"name":"Reply codes"}`, http.StatusOK, &changed)
	if changed.Name != "Reply codes" || changed.Definition.Dataset != "replies" || !changed.Shared {
		t.Fatalf("changed %+v", changed)
	}

	var adminReport SavedReport
	admin.do(http.MethodPost, "/v1/reports", `{"name":"Pools","shared":true,"definition":{"dataset":"ips","metrics":["attempts"],"dimensions":["ip_pool"],"window":"7d"}}`, http.StatusCreated, &adminReport)
	bia.do(http.MethodPatch, "/v1/reports/"+adminReport.Id, `{"name":"Mine"}`, http.StatusForbidden, nil)
	bia.do(http.MethodDelete, "/v1/reports/"+adminReport.Id, "", http.StatusForbidden, nil)

	bia.do(http.MethodPost, "/v1/reports", `{"name":"Bad","definition":{"dataset":"deliveries","metrics":["opens"],"window":"7d"}}`, http.StatusBadRequest, nil)
	bia.do(http.MethodPost, "/v1/reports", `{"name":"","definition":{"dataset":"deliveries","metrics":["sent"],"window":"7d"}}`, http.StatusBadRequest, nil)
	bia.do(http.MethodPatch, "/v1/reports/"+private.Id, `{"definition":{"dataset":"ips","metrics":["sent"],"window":"7d"}}`, http.StatusBadRequest, nil)

	bia.do(http.MethodDelete, "/v1/reports/"+private.Id, "", http.StatusNoContent, nil)
	bia.do(http.MethodGet, "/v1/reports/"+private.Id, "", http.StatusNotFound, nil)
	bia.do(http.MethodGet, "/v1/reports/not-an-id", "", http.StatusNotFound, nil)
}

func TestExportReportAnswersCSV(t *testing.T) {
	pool := connectiontest.Database(t)
	a := newAPI(t, pool)
	a.signIn()
	hour := time.Now().UTC().Truncate(time.Hour).Add(-2 * time.Hour)
	if _, err := pool.Exec(t.Context(), `INSERT INTO delivery_rollups (bucket, mailbox, sending_domain, sent, delivered) VALUES ($1, 'gmail', 'example.com', 10, 9), ($1, 'outlook', 'example.com', 4, 2)`, hour); err != nil {
		t.Fatal(err)
	}
	var r SavedReport
	a.do(http.MethodPost, "/v1/reports", `{"name":"=Week, by mailbox","definition":{"dataset":"deliveries","metrics":["sent","delivered_rate"],"dimensions":["mailbox"],"window":"24h","compare":"previous_period","limit":1}}`, http.StatusCreated, &r)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/reports/"+r.Id+"/export?format=csv", nil)
	req.AddCookie(a.cookie)
	a.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/csv") || rec.Header().Get("Content-Disposition") != `attachment; filename="week-by-mailbox.csv"` {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	want := "mailbox,mailbox_id,sent,delivered_rate,sent_previous,delivered_rate_previous\r\n" +
		"Gmail,gmail,10,0.9,0,\r\n" +
		"other,,4,0.5,0,\r\n"
	if got := rec.Body.String(); got != want {
		t.Fatalf("csv\n%q\nwant\n%q", got, want)
	}

	a.do(http.MethodGet, "/v1/reports/"+r.Id+"/export?format=xlsx", "", http.StatusBadRequest, nil)
	a.do(http.MethodGet, "/v1/reports/00000000-0000-7000-8000-000000000002/export", "", http.StatusOK, nil)
}

func TestCSVCellsDoNotRunAsFormulas(t *testing.T) {
	for in, want := range map[string]string{"=1+1": "'=1+1", "@sum": "'@sum", "-0.5": "-0.5", "+3": "+3", "-x": "'-x", "gmail": "gmail", "": ""} {
		if got := csvCell(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
