package track

import (
	"net/http"
	"net/netip"
	"strings"
)

// Machines that open or click without a person; their events are kept
// and marked, never dropped.
const (
	// MachineAppleMPP is Apple Mail Privacy Protection, which loads the
	// images of every message when it arrives, through Apple's proxies.
	MachineAppleMPP = "apple_mpp"
	// MachineScanner is a security scanner, link checker or link preview
	// that fetches links before or without a person.
	MachineScanner = "scanner"
	// MachinePrefetch is a client that loads ahead, as its Purpose or
	// Sec-Purpose header says.
	MachinePrefetch = "prefetch"
)

// appleNetwork is 17.0.0.0/8, the address block Apple holds, from which
// its Mail Privacy Protection proxies also fetch.
var appleNetwork = netip.MustParsePrefix("17.0.0.0/8")

// scannerAgents are parts of the User-Agent of known scanners, link
// checkers and previews, lowercased.
var scannerAgents = []string{
	"bot", "crawler", "spider", "preview", "scanner", "headlesschrome", "phantomjs", "python-requests", "python-urllib",
	"go-http-client", "curl/", "wget/", "java/", "okhttp", "libwww-perl", "apache-httpclient", "facebookexternalhit",
	"barracuda", "mimecast", "proofpoint", "safelinks", "symantec", "trendmicro", "forcepoint", "sophos", "fortiguard",
}

// MachineOf names the machine that made a request of kind (Opened or
// Clicked) from client address ip, or "" for a person. An open with the
// bare User-Agent "Mozilla/5.0", or from Apple's addresses, is Apple Mail
// Privacy Protection; a User-Agent with a scanner's mark is a scanner; a
// request that says it prefetches is a prefetch.
func MachineOf(r *http.Request, kind string, ip netip.Addr) string {
	if p := strings.ToLower(r.Header.Get("Sec-Purpose") + " " + r.Header.Get("Purpose") + " " + r.Header.Get("X-Moz")); strings.Contains(p, "prefetch") || strings.Contains(p, "prerender") {
		return MachinePrefetch
	}
	ua := strings.TrimSpace(r.UserAgent())
	if kind == Opened && (ua == "Mozilla/5.0" || (ip.IsValid() && appleNetwork.Contains(ip.Unmap()))) {
		return MachineAppleMPP
	}
	if ua == "" {
		return MachineScanner
	}
	lower := strings.ToLower(ua)
	if strings.Contains(lower, "googleimageproxy") || strings.Contains(lower, "yahoomailproxy") {
		return ""
	}
	for _, mark := range scannerAgents {
		if strings.Contains(lower, mark) {
			return MachineScanner
		}
	}
	return ""
}
