package dmarc

import "strings"

// Sender is a service that sends mail as its customers' domains or passes
// mail on for its users, named by the reverse DNS of its outbound servers.
type Sender struct {
	ID   string
	Name string
	// Suffixes are the domains its outbound servers' reverse DNS names end
	// in, matched on a DNS label boundary.
	Suffixes []string
	// Forwarder marks a mailbox provider: besides sending for its
	// customers, it passes mail on for its users, so mail from it that
	// fails SPF was most likely forwarded.
	Forwarder bool
}

// Catalog is the senders Afluem recognizes. A source whose confirmed
// reverse DNS matches none of them is unknown.
var Catalog = []Sender{
	{ID: "google", Name: "Google", Suffixes: []string{"google.com"}, Forwarder: true},
	{ID: "microsoft", Name: "Microsoft 365", Suffixes: []string{"outbound.protection.outlook.com"}, Forwarder: true},
	{ID: "yahoo", Name: "Yahoo", Suffixes: []string{"yahoo.com"}, Forwarder: true},
	{ID: "apple", Name: "Apple iCloud", Suffixes: []string{"me.com", "icloud.com"}, Forwarder: true},
	{ID: "fastmail", Name: "Fastmail", Suffixes: []string{"messagingengine.com"}, Forwarder: true},
	{ID: "proton", Name: "Proton", Suffixes: []string{"protonmail.ch"}, Forwarder: true},
	{ID: "zoho", Name: "Zoho Mail", Suffixes: []string{"zoho.com"}, Forwarder: true},
	{ID: "amazonses", Name: "Amazon SES", Suffixes: []string{"amazonses.com"}},
	{ID: "sendgrid", Name: "SendGrid", Suffixes: []string{"sendgrid.net"}},
	{ID: "mailchimp", Name: "Mailchimp", Suffixes: []string{"mcsv.net", "mcdlv.net", "mandrillapp.com"}},
	{ID: "mailgun", Name: "Mailgun", Suffixes: []string{"mailgun.net"}},
	{ID: "postmark", Name: "Postmark", Suffixes: []string{"mtasv.net"}},
	{ID: "sparkpost", Name: "SparkPost", Suffixes: []string{"sparkpostmail.com"}},
	{ID: "hubspot", Name: "HubSpot", Suffixes: []string{"hubspotemail.net"}},
	{ID: "salesforce", Name: "Salesforce Marketing Cloud", Suffixes: []string{"exacttarget.com"}},
}

// Identify returns the sender whose suffix the reverse DNS name ptr ends
// in, the longest suffix first, and whether there is one.
func Identify(ptr string) (Sender, bool) {
	name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(ptr)), ".")
	if name == "" {
		return Sender{}, false
	}
	var best Sender
	length := 0
	for _, s := range Catalog {
		for _, suffix := range s.Suffixes {
			if (name == suffix || strings.HasSuffix(name, "."+suffix)) && len(suffix) > length {
				best, length = s, len(suffix)
			}
		}
	}
	return best, length > 0
}

// Class is what a share of a source's mail is to the domain owner.
type Class string

// The classes of DMARC results, as the console's tabs show them.
const (
	// Compliant mail passed DMARC: DKIM or SPF passed and aligned.
	Compliant Class = "compliant"
	// Forwarded mail failed DMARC after a mailbox provider passed it on.
	Forwarded Class = "forwarded"
	// NonCompliant mail failed DMARC from the instance or a known sender:
	// a setting the domain owner can fix.
	NonCompliant Class = "noncompliant"
	// Threat mail failed DMARC from a source no one recognizes: likely
	// someone else using the domain.
	Threat Class = "threat"
)

// Evidence is what is known about one share of a source's mail.
type Evidence struct {
	// Passed is whether DMARC passed: the aligned DKIM or SPF result.
	Passed bool
	// Ours is whether the source is one of the instance's addresses.
	Ours bool
	// Sender is the catalog entry of the source's confirmed reverse DNS,
	// nil when it has none or matches none.
	Sender *Sender
	// SPFResult is the receiver's SPF result before alignment.
	SPFResult string
}

// Classify puts a share of mail in its class. Failing mail from a mailbox
// provider whose SPF did not pass is forwarded: the provider's address is
// not one the original sender authorized. Failing mail from it that did
// pass SPF was sent by the provider for a customer, under its own domain,
// so it is non-compliant like any known sender's.
func Classify(e Evidence) Class {
	switch {
	case e.Passed:
		return Compliant
	case e.Ours:
		return NonCompliant
	case e.Sender == nil:
		return Threat
	case e.Sender.Forwarder && e.SPFResult != "pass":
		return Forwarded
	default:
		return NonCompliant
	}
}
