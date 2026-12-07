package ips

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/afluem/afluem/internal/store"
)

// SPFHost is the name of the TXT record that lists every sending address;
// each domain's SPF record includes it.
func SPFHost(hostname string) string { return "_spf." + hostname }

// SPFRecord is the record SPFHost should hold for the given addresses.
func SPFRecord(addresses []string) string {
	sorted := slices.Clone(addresses)
	slices.Sort(sorted)
	terms := []string{"v=spf1"}
	for _, a := range slices.Compact(sorted) {
		terms = append(terms, "ip4:"+a)
	}
	return strings.Join(append(terms, "-all"), " ")
}

// SPFCovers says whether one of the TXT strings is an SPF record with an
// ip4 term that holds address, as an address or as a range. Include and
// redirect terms are not followed.
func SPFCovers(txts []string, address string) bool {
	addr, err := netip.ParseAddr(address)
	if err != nil {
		return false
	}
	for _, txt := range txts {
		terms := strings.Fields(strings.ToLower(txt))
		if len(terms) == 0 || terms[0] != "v=spf1" {
			continue
		}
		for _, term := range terms[1:] {
			v, ok := strings.CutPrefix(strings.TrimPrefix(term, "+"), "ip4:")
			if !ok {
				continue
			}
			if !strings.Contains(v, "/") {
				v += "/32"
			}
			if p, err := netip.ParsePrefix(v); err == nil && p.Contains(addr) {
				return true
			}
		}
	}
	return false
}

// SPF answers the instance's SPF record, which lists every sending
// address, and how many addresses it lists.
func SPF(ctx context.Context, db store.DBTX) (string, int, error) {
	addrs, err := store.New(db).ListIPAddresses(ctx)
	if err != nil {
		return "", 0, fmt.Errorf("ips: spf: %w", err)
	}
	return SPFRecord(addrs), len(addrs), nil
}
