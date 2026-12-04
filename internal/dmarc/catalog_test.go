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
			dmarc.Evidence{Sender: sendgrid, AfluemSigned: true, AlignedSignature: true}, dmarc.NonCompliant, dmarc.FixSender,
		},
		"Workspace signing with Google's default key": {
			dmarc.Evidence{Sender: google, GoogleDefaultKey: true}, dmarc.NonCompliant, dmarc.FixWorkspaceDKIM,
		},
		"Google with the domain's own key failing": {
			dmarc.Evidence{Sender: google, AlignedSignature: true, GoogleDefaultKey: true}, dmarc.NonCompliant, dmarc.FixSender,
		},
		"Microsoft 365 without the domain's signature": {
			dmarc.Evidence{Sender: microsoft}, dmarc.NonCompliant, dmarc.FixMicrosoftAuth,
		},
		"Microsoft 365 with the domain's signature failing": {dmarc.Evidence{Sender: microsoft, AlignedSignature: true}, dmarc.NonCompliant, dmarc.FixSender},
		"Google without its default key":                    {dmarc.Evidence{Sender: google}, dmarc.NonCompliant, dmarc.FixSender},
		"no evidence from no known sender":                  {dmarc.Evidence{AlignedSignature: true}, dmarc.Threat, ""},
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

func TestRecordTellsTheSignaturesApart(t *testing.T) {
	for name, c := range map[string]struct {
		from               string
		signatures         []dmarc.Signature
		aligned, googleKey bool
	}{
		"none":                         {"example.com", nil, false, false},
		"the domain, failing":          {"example.com", []dmarc.Signature{{Domain: "example.com", Result: "fail"}}, true, false},
		"a parent domain":              {"news.example.com", []dmarc.Signature{{Domain: "example.com", Result: "pass"}}, true, false},
		"a subdomain":                  {"example.com", []dmarc.Signature{{Domain: "mail.example.com", Result: "fail"}}, true, false},
		"a lookalike":                  {"example.com", []dmarc.Signature{{Domain: "badexample.com", Result: "pass"}}, false, false},
		"Microsoft's tenant":           {"example.com", []dmarc.Signature{{Domain: "contoso.onmicrosoft.com", Result: "pass"}}, false, false},
		"Google's default key":         {"example.com", []dmarc.Signature{{Domain: "example-com.20230601.gappssmtp.com", Result: "pass"}}, false, true},
		"Google's default key failing": {"example.com", []dmarc.Signature{{Domain: "example-com.20230601.gappssmtp.com", Result: "fail"}}, false, false},
		"a domain named like the key":  {"example.com", []dmarc.Signature{{Domain: "gappssmtp.com.example", Result: "pass"}}, false, false},
		"no From domain":               {"", []dmarc.Signature{{Domain: "example.com", Result: "pass"}}, false, false},
	} {
		r := dmarc.Record{HeaderFrom: c.from, Signatures: c.signatures}
		if r.AlignedSignature() != c.aligned || r.GoogleDefaultKey() != c.googleKey {
			t.Errorf("%s: aligned %v, Google's key %v", name, r.AlignedSignature(), r.GoogleDefaultKey())
		}
	}
}
