package ips_test

import (
	"testing"

	"github.com/afluem/afluem/internal/ips"
)

func TestSPFCovers(t *testing.T) {
	for _, tc := range []struct {
		txts []string
		want bool
	}{
		{[]string{"v=spf1 ip4:203.0.113.24 -all"}, true},
		{[]string{"v=spf1 +ip4:203.0.113.24 ~all"}, true},
		{[]string{"V=SPF1 IP4:203.0.113.0/24 -ALL"}, true},
		{[]string{"site-verification=1", "v=spf1 ip4:203.0.113.0/25 -all"}, true},
		{[]string{"v=spf1 ip4:203.0.113.128/25 -all"}, false},
		{[]string{"v=spf1 ip4:203.0.113.240 -all"}, false},
		{[]string{"v=spf1 include:_spf.example.net -all"}, false},
		{[]string{"ip4:203.0.113.24"}, false},
		{nil, false},
	} {
		if got := ips.SPFCovers(tc.txts, "203.0.113.24"); got != tc.want {
			t.Errorf("%q: %v, want %v", tc.txts, got, tc.want)
		}
	}
	if got := ips.SPFRecord([]string{"203.0.113.25", "203.0.113.24", "203.0.113.25"}); got != "v=spf1 ip4:203.0.113.24 ip4:203.0.113.25 -all" {
		t.Errorf("record %q", got)
	}
}
