package ips

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// Zone is a DNS blocklist: the name shown and the name queried, which for
// Spamhaus carries the Data Query Service key.
type Zone struct {
	Name, Query string
}

// PublicZones are the blocklists that answer queries from cloud resolvers
// without a key.
var PublicZones = []Zone{
	{Name: "bl.spamcop.net", Query: "bl.spamcop.net"},
	{Name: "b.barracudacentral.org", Query: "b.barracudacentral.org"},
	{Name: "psbl.surriel.com", Query: "psbl.surriel.com"},
}

// Zones are the blocklists an address is checked against: Spamhaus ZEN
// through its Data Query Service when dqsKey is set (Spamhaus answers no
// data to queries from Amazon's resolvers otherwise), then PublicZones.
func Zones(dqsKey string) []Zone {
	if dqsKey == "" {
		return slices.Clone(PublicZones)
	}
	return append([]Zone{{Name: "zen.spamhaus.org", Query: dqsKey + ".zen.dq.spamhaus.net"}}, PublicZones...)
}

// Listing is the answer of one blocklist for one address.
type Listing struct {
	Zone   string
	Listed bool
	// Answer is the return code when listed, such as 127.0.0.2.
	Answer string
	// Unknown means the list gave no usable answer, such as a Spamhaus
	// error code or a resolver failure; the check is retried.
	Unknown bool
}

// Check asks each zone whether address is listed. A name that does not
// exist means not listed; 127.0.0.0/8 answers below 127.255.255.0 mean
// listed; 127.255.255.x is a list's error code and counts as unknown.
func Check(ctx context.Context, r Resolver, address string, zones []Zone) ([]Listing, error) {
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is4() {
		return nil, errors.New("ips: blocklists check IPv4 addresses")
	}
	b := ip.As4()
	reversed := strings.Join([]string{strconv.Itoa(int(b[3])), strconv.Itoa(int(b[2])), strconv.Itoa(int(b[1])), strconv.Itoa(int(b[0]))}, ".")
	out := make([]Listing, 0, len(zones))
	for _, z := range zones {
		l := Listing{Zone: z.Name}
		answers, err := r.LookupHost(ctx, reversed+"."+z.Query)
		var dnsErr *net.DNSError
		switch {
		case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		case err != nil:
			l.Unknown = true
		default:
			for _, a := range answers {
				code, perr := netip.ParseAddr(a)
				switch {
				case perr != nil || !strings.HasPrefix(a, "127."):
					l.Unknown = true
				case strings.HasPrefix(code.String(), "127.255.255."):
					l.Unknown = true
				default:
					l.Listed, l.Answer = true, a
				}
			}
		}
		out = append(out, l)
	}
	return out, nil
}
