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
	if len(list.Data) != len(builtinReports) || !list.Data[0].Builtin || list.Data[0].Editable || list.Data[0].Id != "builtin-deliveries-by-provider" {
		t.Fatalf("built-ins %+v", list.Data)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO delivery_rollups (bucket, mailbox, sending_domain, sent, delivered) VALUES ($1, 'gmail', 'example.com', 10, 9)`,
		time.Now().UTC().Add(-time.Hour).Truncate(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	for _, b := range builtinReports {
		var res ReportResult
		bia.do(http.MethodPost, "/v1/reports/builtin-"+b.slug+"/run", "", http.StatusOK, &res)
	}
	admin.do(http.MethodPatch, "/v1/reports/builtin-tls-by-provider", `{"name":"Mine"}`, http.StatusConflict, nil)

	var private, shared SavedReport
	bia.do(http.MethodPost, "/v1/reports", `{"name":"Gmail week","definition":{"dataset":"deliveries","metrics":["sent"],"window":"7d","filters":{"provider":["gmail"]}}}`, http.StatusCreated, &private)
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
