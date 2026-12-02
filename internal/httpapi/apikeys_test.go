package httpapi

import (
	"bytes"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/connection/connectiontest"
)

func TestAPIKeys(t *testing.T) {
	pool := connectiontest.Database(t)
	a := &api{t: t, h: New(Deps{Pool: pool}), pool: pool}

	var created ApiKeyCreated
	a.do(http.MethodPost, "/v1/api-keys", `{"name":"  billing-service "}`, http.StatusCreated, &created)
	if !regexp.MustCompile(`^afl_[a-z2-7]{8}_[A-Za-z0-9_-]{43}$`).MatchString(created.Key) || !strings.HasPrefix(created.Key, created.Prefix+"_") ||
		created.Name != "billing-service" || created.RevokedAt != nil || created.Permission != ApiKeyPermissionSendingAccess {
		t.Fatalf("created %+v", created)
	}
	var stored []byte
	if err := pool.QueryRow(t.Context(), `SELECT secret_hash FROM api_keys WHERE id = $1`, created.Id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, apikeys.Hash(created.Key)) {
		t.Fatal("the stored hash is not the SHA-256 of the key")
	}
	var other ApiKeyCreated
	a.do(http.MethodPost, "/v1/api-keys", `{"name":"marketing","permission":"full_access"}`, http.StatusCreated, &other)
	if other.Prefix == created.Prefix || other.Key == created.Key {
		t.Fatal("two keys share a prefix or a secret")
	}
	if other.Permission != ApiKeyPermissionFullAccess {
		t.Fatalf("permission %q, want full_access", other.Permission)
	}
	a.do(http.MethodPost, "/v1/api-keys", `{"name":"admin","permission":"admin"}`, http.StatusBadRequest, nil)

	rec := httptestRecord(a, http.MethodGet, "/v1/api-keys")
	if strings.Contains(rec, created.Key[len(created.Prefix):]) {
		t.Fatal("the list shows a secret")
	}
	var list ApiKeyList
	a.do(http.MethodGet, "/v1/api-keys", "", http.StatusOK, &list)
	if len(list.Data) != 2 || list.Data[0].Id != other.Id || list.Data[1].Id != created.Id ||
		list.Data[0].Permission != ApiKeyPermissionFullAccess || list.Data[1].Permission != ApiKeyPermissionSendingAccess {
		t.Fatalf("list %+v", list.Data)
	}

	a.do(http.MethodDelete, "/v1/api-keys/"+created.Id, "", http.StatusNoContent, nil)
	a.do(http.MethodGet, "/v1/api-keys", "", http.StatusOK, &list)
	first := list.Data[1].RevokedAt
	if first == nil || list.Data[0].RevokedAt != nil {
		t.Fatalf("after revoke %+v", list.Data)
	}
	a.do(http.MethodDelete, "/v1/api-keys/"+created.Id, "", http.StatusNoContent, nil)
	a.do(http.MethodGet, "/v1/api-keys", "", http.StatusOK, &list)
	if !list.Data[1].RevokedAt.Equal(*first) {
		t.Error("a second revoke moved revoked_at")
	}

	a.do(http.MethodDelete, "/v1/api-keys/00000000-0000-0000-0000-000000000000", "", http.StatusNotFound, nil)
	a.do(http.MethodDelete, "/v1/api-keys/key_01", "", http.StatusNotFound, nil)
	a.do(http.MethodPost, "/v1/api-keys", `{"name":"   "}`, http.StatusBadRequest, nil)
	a.do(http.MethodPost, "/v1/api-keys", `{"name":"`+strings.Repeat("x", 65)+`"}`, http.StatusBadRequest, nil)
}

func httptestRecord(a *api, method, path string) string {
	a.t.Helper()
	var raw map[string]any
	a.do(method, path, "", http.StatusOK, &raw)
	var b strings.Builder
	for _, v := range raw["data"].([]any) {
		for _, f := range v.(map[string]any) {
			if s, ok := f.(string); ok {
				b.WriteString(s + " ")
			}
		}
	}
	return b.String()
}
