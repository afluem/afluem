package dmarc_test

import (
	"testing"

	"github.com/afluem/afluem/internal/dmarc"
)

func TestIdentifyMatchesASuffixOnALabelBoundary(t *testing.T) {
	for ptr, want := range map[string]string{
		"o1.ptr4021.sendgrid.net.":                            "sendgrid",
		"MAIL-SOR-F41.Google.com":                             "google",
		"1.r1.unverified-forwarding.1e100.net.":               "google-forwarding",
		"mail-dm6nam10on2041.outbound.protection.outlook.com": "microsoft",
		"mail180-1.suw11.mcsv.net":                            "mailchimp",
		"a8-30.smtp-out.amazonses.com":                        "amazonses",
		"sendgrid.net":                                        "sendgrid",
		"notsendgrid.net":                                     "",
		"sendgrid.net.attacker.example":                       "",
		"outlook.com":                                         "",
		"other.1e100.net":                                     "",
		"":                                                    "",
	} {
		s, ok := dmarc.Identify(ptr)
		if ok != (want != "") || s.ID != want {
			t.Errorf("Identify(%q) = %q, %v; want %q", ptr, s.ID, ok, want)
		}
	}
}

func TestClassifyCallsMailForwardedOnlyOnEvidence(t *testing.T) {
	sender := func(ptr string) *dmarc.Sender {
		s, ok := dmarc.Identify(ptr)
		if !ok {
			t.Fatalf("no sender for %s", ptr)
		}
		return &s
	}
	google, forwarding := sender("mail-sor-f41.google.com"), sender("1.r1.unverified-forwarding.1e100.net")
	microsoft, sendgrid := sender("mail-am6eur05on2050.outbound.protection.outlook.com"), sender("o1.ptr4021.sendgrid.net")
	gappssmtp := []dmarc.Signature{{Domain: "example-com.20230601.gappssmtp.com", Selector: "20230601", Result: "pass"}}
	ownFailing := []dmarc.Signature{{Domain: "example.com", Selector: "s1", Result: "fail"}}
	for name, c := range map[string]struct {
		e    dmarc.Evidence
		want dmarc.Class
		fix  dmarc.Fix
	}{
		"passed from anyone":                                {dmarc.Evidence{Passed: true}, dmarc.Compliant, ""},
		"failed from the instance":                          {dmarc.Evidence{Ours: true, ReceiverForwarded: true}, dmarc.NonCompliant, dmarc.FixInstance},
		"the receiver says forwarded, from no known sender": {dmarc.Evidence{ReceiverForwarded: true}, dmarc.Forwarded, ""},
		"Google's forwarding-only servers":                  {dmarc.Evidence{Sender: forwarding}, dmarc.Forwarded, ""},
		"signed by the instance, delivered by Google":       {dmarc.Evidence{Sender: google, AfluemSigned: true}, dmarc.Forwarded, ""},
		"signed by the instance, delivered by Microsoft":    {dmarc.Evidence{Sender: microsoft, AfluemSigned: true}, dmarc.Forwarded, ""},
		"a forged instance signature from no known sender":  {dmarc.Evidence{AfluemSigned: true}, dmarc.Threat, ""},
		"an instance signature from a sender that does not forward": {
			dmarc.Evidence{Sender: sendgrid, AfluemSigned: true, HeaderFrom: "example.com"}, dmarc.NonCompliant, dmarc.FixSender,
		},
		"Workspace signing with Google's default key": {
			dmarc.Evidence{Sender: google, HeaderFrom: "example.com", Signatures: gappssmtp}, dmarc.NonCompliant, dmarc.FixWorkspaceDKIM,
		},
		"Google with the domain's own key failing": {
			dmarc.Evidence{Sender: google, HeaderFrom: "example.com", Signatures: append(ownFailing, gappssmtp...)}, dmarc.NonCompliant, dmarc.FixSender,
		},
		"Microsoft 365 without the domain's signature": {
			dmarc.Evidence{Sender: microsoft, HeaderFrom: "example.com", Signatures: []dmarc.Signature{{Domain: "contoso.onmicrosoft.com", Selector: "selector1-contoso-com", Result: "pass"}}},
			dmarc.NonCompliant, dmarc.FixMicrosoftAuth,
		},
		"Microsoft 365 with a subdomain's signature failing": {
			dmarc.Evidence{Sender: microsoft, HeaderFrom: "example.com", Signatures: []dmarc.Signature{{Domain: "news.example.com", Result: "fail"}}},
			dmarc.NonCompliant, dmarc.FixSender,
		},
		"no evidence from no known sender": {dmarc.Evidence{HeaderFrom: "example.com", Signatures: ownFailing}, dmarc.Threat, ""},
	} {
		if got := dmarc.Classify(c.e); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
		if got := dmarc.Diagnose(c.e); got != c.fix {
			t.Errorf("%s: fix %q, want %q", name, got, c.fix)
		}
	}
}

func TestReceiverForwardedReadsTheOverrideReasons(t *testing.T) {
	for name, c := range map[string]struct {
		reasons []dmarc.Reason
		want    bool
	}{
		"none":                          {nil, false},
		"forwarded, RFC 7489":           {[]dmarc.Reason{{Type: "forwarded", Comment: "looks forwarded, downgrade to quarantine with phishing warning"}}, true},
		"trusted forwarder":             {[]dmarc.Reason{{Type: "trusted_forwarder"}}, true},
		"mailing list":                  {[]dmarc.Reason{{Type: "mailing_list", Comment: "Policy ignored due to local mailing list policy"}}, true},
		"ARC passed, bare":              {[]dmarc.Reason{{Type: "local_policy", Comment: "arc=pass"}}, true},
		"ARC passed, with its chain":    {[]dmarc.Reason{{Type: "local_policy", Comment: "ARC=pass as[2].d=d2.example as[2].s=s2"}}, true},
		"ARC failed":                    {[]dmarc.Reason{{Type: "local_policy", Comment: "arc=fail as[1].d=google.com as[1].s=arc-20160816"}}, false},
		"another local policy":          {[]dmarc.Reason{{Type: "local_policy", Comment: "Sender requirement failed: 550-5.7.1"}}, false},
		"a word that only starts alike": {[]dmarc.Reason{{Type: "local_policy", Comment: "arc=passed"}}, false},
		"test mode":                     {[]dmarc.Reason{{Type: "policy_test_mode"}}, false},
		"sampled out then forwarded":    {[]dmarc.Reason{{Type: "sampled_out"}, {Type: "forwarded"}}, true},
	} {
		if got := (dmarc.Record{Reasons: c.reasons}).ReceiverForwarded(); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
