package httpapi

import (
	"net/http"
	"testing"

	"github.com/afluem/afluem/internal/connection/connectiontest"
)

func TestMembersReadAndSendButAdminsChangeTheInstance(t *testing.T) {
	pool := connectiontest.Database(t)
	admin := newAPI(t, pool)
	admin.signIn()
	bia := member(t, admin)

	for _, path := range []string{"/v1/ip-pools", "/v1/domains", "/v1/webhooks", "/v1/settings/instance", "/v1/stats/queue", "/v1/suppressions", "/v1/nodes"} {
		bia.do(http.MethodGet, path, "", http.StatusOK, nil)
	}
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPost, "/v1/ip-pools", `{"name":"bulk"}`},
		{http.MethodDelete, "/v1/ip-pools/default", ""},
		{http.MethodPost, "/v1/domains", `{"name":"example.org"}`},
		{http.MethodPost, "/v1/webhooks", `{"url":"https://hooks.example.com/afluem","events":["message.delivered"]}`},
		{http.MethodPost, "/v1/queues/gmail/pause", ""},
		{http.MethodPost, "/v1/suppressions", `{"recipient":"ana@example.org"}`},
		{http.MethodPut, "/v1/settings/mta-sts", `{"mode":"enforce"}`},
		{http.MethodPut, "/v1/settings/sign-up", `{"allowed_domains":[]}`},
	} {
		var p struct {
			Status int
			Code   string
		}
		bia.do(c.method, c.path, c.body, http.StatusForbidden, &p)
		if p.Status != http.StatusForbidden || p.Code != "admin_required" {
			t.Errorf("%s %s by a member: %+v", c.method, c.path, p)
		}
	}
	admin.do(http.MethodPost, "/v1/ip-pools", `{"name":"bulk"}`, http.StatusCreated, nil)
}

func TestMembersManageTheirOwnAPIKeys(t *testing.T) {
	pool := connectiontest.Database(t)
	admin := newAPI(t, pool)
	admin.signIn()
	bia := member(t, admin)

	var hers, ana ApiKeyCreated
	bia.do(http.MethodPost, "/v1/api-keys", `{"name":"crm"}`, http.StatusCreated, &hers)
	admin.do(http.MethodPost, "/v1/api-keys", `{"name":"billing"}`, http.StatusCreated, &ana)

	var list ApiKeyList
	bia.do(http.MethodGet, "/v1/api-keys", "", http.StatusOK, &list)
	owners := map[string]string{}
	for _, k := range list.Data {
		if k.CreatedBy != nil {
			owners[k.Name] = k.CreatedBy.Name
		}
	}
	if len(list.Data) != 2 || owners["crm"] != "Bia Rocha" || owners["billing"] == "" {
		t.Fatalf("keys %+v", list.Data)
	}

	var p struct{ Code string }
	bia.do(http.MethodPatch, "/v1/api-keys/"+ana.Id, `{"messages_per_hour":10}`, http.StatusForbidden, &p)
	if p.Code != "admin_required" {
		t.Errorf("a member changing another person's key: %+v", p)
	}
	bia.do(http.MethodDelete, "/v1/api-keys/"+ana.Id, "", http.StatusForbidden, nil)
	bia.do(http.MethodPatch, "/v1/api-keys/"+hers.Id, `{"messages_per_hour":10}`, http.StatusOK, nil)
	bia.do(http.MethodDelete, "/v1/api-keys/"+hers.Id, "", http.StatusNoContent, nil)
	admin.do(http.MethodDelete, "/v1/api-keys/"+ana.Id, "", http.StatusNoContent, nil)
	bia.do(http.MethodDelete, "/v1/api-keys/00000000-0000-7000-8000-000000000009", "", http.StatusNotFound, nil)
}
