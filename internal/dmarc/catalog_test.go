package dmarc_test

import (
	"testing"

	"github.com/afluem/afluem/internal/dmarc"
)

func TestIdentifyMatchesASuffixOnALabelBoundary(t *testing.T) {
	for ptr, want := range map[string]string{
		"o1.ptr4021.sendgrid.net.":                            "sendgrid",
		"MAIL-SOR-F41.Google.com":                             "google",
		"mail-dm6nam10on2041.outbound.protection.outlook.com": "microsoft",
		"mail180-1.suw11.mcsv.net":                            "mailchimp",
		"a8-30.smtp-out.amazonses.com":                        "amazonses",
		"sendgrid.net":                                        "sendgrid",
		"notsendgrid.net":                                     "",
		"sendgrid.net.attacker.example":                       "",
		"outlook.com":                                         "",
		"":                                                    "",
	} {
		s, ok := dmarc.Identify(ptr)
		if ok != (want != "") || s.ID != want {
			t.Errorf("Identify(%q) = %q, %v; want %q", ptr, s.ID, ok, want)
		}
	}
}

func TestClassify(t *testing.T) {
	google, _ := dmarc.Identify("mail-sor-f41.google.com")
	sendgrid, _ := dmarc.Identify("o1.ptr4021.sendgrid.net")
	for name, c := range map[string]struct {
		e    dmarc.Evidence
		want dmarc.Class
	}{
		"passed from anyone":               {dmarc.Evidence{Passed: true}, dmarc.Compliant},
		"passed from an unknown":           {dmarc.Evidence{Passed: true, SPFResult: "fail"}, dmarc.Compliant},
		"failed from the instance":         {dmarc.Evidence{Ours: true, Sender: &google, SPFResult: "fail"}, dmarc.NonCompliant},
		"failed from no known sender":      {dmarc.Evidence{SPFResult: "pass"}, dmarc.Threat},
		"failed from a known sender":       {dmarc.Evidence{Sender: &sendgrid, SPFResult: "pass"}, dmarc.NonCompliant},
		"known sender failing SPF":         {dmarc.Evidence{Sender: &sendgrid, SPFResult: "fail"}, dmarc.NonCompliant},
		"forwarded by a mailbox":           {dmarc.Evidence{Sender: &google, SPFResult: "softfail"}, dmarc.Forwarded},
		"mailbox without SPF result":       {dmarc.Evidence{Sender: &google}, dmarc.Forwarded},
		"sent by a mailbox for a customer": {dmarc.Evidence{Sender: &google, SPFResult: "pass"}, dmarc.NonCompliant},
	} {
		if got := dmarc.Classify(c.e); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
