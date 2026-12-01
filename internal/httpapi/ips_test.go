package httpapi

import (
	"net/http"
	"testing"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/ips/ipstest"
)

func TestIPs(t *testing.T) {
	pool := connectiontest.Database(t)
	cloud := ipstest.New()
	a := &api{t: t, h: New(Deps{Pool: pool, Hostname: "mail.example.com", IPs: cloud}), pool: pool}

	var pools IpPoolList
	a.do(http.MethodGet, "/v1/ip-pools", "", http.StatusOK, &pools)
	if len(pools.Data) != 1 || pools.Data[0].Name != "default" || len(pools.Data[0].Ips) != 0 || pools.Data[0].Sources == nil {
		t.Fatalf("pools %+v", pools.Data)
	}
	id := pools.Data[0].Id

	var added IpAddress
	a.do(http.MethodPost, "/v1/ip-pools/"+id+"/ips", "", http.StatusCreated, &added)
	if added.State != IpStateProvisioning || added.PtrState != IpPtrStateMissing || added.Provisioning == nil || len(*added.Provisioning) != 5 {
		t.Fatalf("added %+v", added)
	}
	steps := *added.Provisioning
	if steps[0].Step != IpProvisioningStepStepAllocate || steps[0].State != IpProvisioningStepStateDone || steps[0].FinishedAt == nil ||
		steps[1].State != IpProvisioningStepStateRunning || steps[2].State != IpProvisioningStepStatePending {
		t.Errorf("steps %+v", steps)
	}

	var detail IpDetail
	a.do(http.MethodGet, "/v1/ips/"+added.Address, "", http.StatusOK, &detail)
	if detail.Pool.Name != "default" || detail.Helo != "mail.example.com" || detail.Providers == nil || detail.Blocklists == nil {
		t.Fatalf("detail %+v", detail)
	}
	a.do(http.MethodGet, "/v1/ip-pools", "", http.StatusOK, &pools)
	if len(pools.Data[0].Ips) != 1 || pools.Data[0].Ips[0].Address != added.Address {
		t.Errorf("pool after add %+v", pools.Data[0].Ips)
	}

	a.do(http.MethodGet, "/v1/ips/198.51.100.9", "", http.StatusNotFound, nil)
	a.do(http.MethodPost, "/v1/ip-pools/00000000-0000-0000-0000-000000000000/ips", "", http.StatusNotFound, nil)
	cloud.Fail["allocate"] = true
	a.do(http.MethodPost, "/v1/ip-pools/"+id+"/ips", "", http.StatusBadGateway, nil)
	off := &api{t: t, h: New(Deps{Pool: pool}), pool: pool}
	off.do(http.MethodPost, "/v1/ip-pools/"+id+"/ips", "", http.StatusServiceUnavailable, nil)
}
