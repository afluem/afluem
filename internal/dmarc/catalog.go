package dmarc

import (
	"slices"
	"strings"
)

// Sender is a service that sends mail as its customers' domains or passes
// mail on for its users, named by the reverse DNS of its outbound servers.
type Sender struct {
	ID   string
	Name string
	// Suffixes are the domains its outbound servers' reverse DNS names end
	// in, matched on a DNS label boundary.
	Suffixes []string
	// Mailbox marks a mailbox provider, whose users can forward the mail
	// they receive. Its address alone does not tell a forward from mail it
	// sent for a customer: Google and Microsoft use the same servers and
	// reverse DNS names for both.
	Mailbox bool
	// ForwardingOnly marks servers that only forward: Google routes
	// unverified forwarding through addresses that resolve to names ending
	// in unverified-forwarding.1e100.net and leaves them out of its SPF
	// record ("IP address ranges for outbound mail servers", Google
	// Workspace Admin Help).
	ForwardingOnly bool
}

// Catalog is the senders Afluem recognizes. A source whose confirmed
// reverse DNS matches none of them is unknown.
var Catalog = []Sender{
	{ID: "google", Name: "Google", Suffixes: []string{"google.com"}, Mailbox: true},
	{ID: "google-forwarding", Name: "Google forwarding", Suffixes: []string{"unverified-forwarding.1e100.net"}, Mailbox: true, ForwardingOnly: true},
	{ID: "microsoft", Name: "Microsoft 365", Suffixes: []string{"outbound.protection.outlook.com"}, Mailbox: true},
	{ID: "yahoo", Name: "Yahoo", Suffixes: []string{"yahoo.com"}, Mailbox: true},
	{ID: "apple", Name: "Apple iCloud", Suffixes: []string{"me.com", "icloud.com"}, Mailbox: true},
	{ID: "fastmail", Name: "Fastmail", Suffixes: []string{"messagingengine.com"}, Mailbox: true},
	{ID: "proton", Name: "Proton", Suffixes: []string{"protonmail.ch"}, Mailbox: true},
	{ID: "zoho", Name: "Zoho Mail", Suffixes: []string{"zoho.com"}, Mailbox: true},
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
			if under(name, suffix) && len(suffix) > length {
				best, length = s, len(suffix)
			}
		}
	}
	return best, length > 0
}

func under(name, domain string) bool { return name == domain || strings.HasSuffix(name, "."+domain) }

// Class is what a share of a source's mail is to the domain owner.
type Class string

// The classes of DMARC results, as the console's tabs show them.
const (
	// Compliant mail passed DMARC: DKIM or SPF passed and aligned.
	Compliant Class = "compliant"
	// Forwarded mail failed DMARC with evidence that it was passed on by a
	// forwarder or a mailing list.
	Forwarded Class = "forwarded"
	// NonCompliant mail failed DMARC from the instance or a known sender,
	// without evidence of forwarding: a setting the domain owner can fix.
	NonCompliant Class = "noncompliant"
	// Threat mail failed DMARC from a source no one recognizes, without
	// evidence of forwarding: likely someone else using the domain.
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
	// ReceiverForwarded is whether the receiver says the mail was
	// forwarded (Record.ReceiverForwarded).
	ReceiverForwarded bool
	// AfluemSigned is whether the mail carried a signature of the domain
	// with the instance's selector (Record.SignedBy).
	AfluemSigned bool
	// HeaderFrom is the domain of the mail's From header.
	HeaderFrom string
	// Signatures are the DKIM results the receiver reports.
	Signatures []Signature
}

// Classify puts a share of mail in its class. Mail that failed DMARC is
// forwarded only on evidence: the receiver says so, the source only
// forwards, or the instance signed the mail and a mailbox provider
// delivered it. A failing signature alone is no evidence, since anyone can
// write one; from a mailbox provider it means mail the instance sent was
// changed on the way, as forwarding and mailing lists do. Without
// evidence, failing mail from the instance or a known sender is
// non-compliant, even from a mailbox provider, and from anyone else a
// threat, so a sender set up wrong is never taken for a forward.
func Classify(e Evidence) Class {
	switch {
	case e.Passed:
		return Compliant
	case e.Ours:
		return NonCompliant
	case e.ReceiverForwarded,
		e.Sender != nil && e.Sender.ForwardingOnly,
		e.Sender != nil && e.Sender.Mailbox && e.AfluemSigned:
		return Forwarded
	case e.Sender != nil:
		return NonCompliant
	default:
		return Threat
	}
}

// Fix is what to change so non-compliant mail passes.
type Fix string

// The fixes Diagnose names.
const (
	// FixInstance: the instance's own mail failed; check the domain's DKIM
	// and Return-Path records.
	FixInstance Fix = "instance"
	// FixWorkspaceDKIM: Google signed the mail only with its default key, a
	// domain under gappssmtp.com that never aligns; turn on DKIM for the
	// domain in Google Workspace.
	FixWorkspaceDKIM Fix = "workspace_dkim"
	// FixMicrosoftAuth: Microsoft 365 sent the mail with no signature of the
	// domain; Microsoft signs custom domains only once DKIM is set up for
	// them, and SPF needs include:spf.protection.outlook.com.
	FixMicrosoftAuth Fix = "microsoft_auth"
	// FixSender: a known sender sent the mail without a signature or SPF
	// that aligns with the domain; set up DKIM for the domain there.
	FixSender Fix = "sender"
)

// Diagnose names the fix for non-compliant mail, and "" for any other.
func Diagnose(e Evidence) Fix {
	if Classify(e) != NonCompliant {
		return ""
	}
	if e.Ours {
		return FixInstance
	}
	aligned := slices.ContainsFunc(e.Signatures, func(s Signature) bool {
		return s.Domain != "" && (under(e.HeaderFrom, s.Domain) || under(s.Domain, e.HeaderFrom))
	})
	switch {
	case e.Sender.ID == "google" && !aligned && slices.ContainsFunc(e.Signatures, func(s Signature) bool {
		return s.Result == "pass" && strings.HasSuffix(s.Domain, ".gappssmtp.com")
	}):
		return FixWorkspaceDKIM
	case e.Sender.ID == "microsoft" && !aligned:
		return FixMicrosoftAuth
	default:
		return FixSender
	}
}
