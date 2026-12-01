package delivery

import (
	"net/mail"
	"slices"
	"strings"
)

// Mailbox is a mailbox provider a recipient's domain names.
type Mailbox struct {
	ID, Label string
	Domains   []string
}

// Mailboxes are the mailbox providers known by domain. A domain that
// hosts its mail elsewhere, such as on Google Workspace or Microsoft 365,
// is Other.
var Mailboxes = []Mailbox{
	{"gmail", "Gmail", []string{"gmail.com", "googlemail.com"}},
	{"outlook", "Outlook.com", []string{"outlook.com", "hotmail.com", "live.com", "msn.com"}},
	{"yahoo", "Yahoo", []string{"yahoo.com", "ymail.com", "rocketmail.com"}},
	{"icloud", "Apple iCloud", []string{"icloud.com", "me.com", "mac.com"}},
	{"proton", "Proton", []string{"proton.me", "protonmail.com", "pm.me"}},
}

// OtherMailbox is every recipient domain not in Mailboxes.
var OtherMailbox = Mailbox{ID: "other", Label: "Other"}

// MailboxOf returns the mailbox provider of a recipient address.
func MailboxOf(recipient string) Mailbox {
	_, domain, _ := strings.Cut(recipient, "@")
	domain = strings.ToLower(domain)
	for _, m := range Mailboxes {
		if slices.Contains(m.Domains, domain) {
			return m
		}
	}
	return OtherMailbox
}

// SendingDomain returns the domain a message was sent from: its sending
// identity's domain, or the domain of from, an address with or without a
// display name, when there is no identity.
func SendingDomain(identity, from string) string {
	d := identity
	if d == "" {
		d = from
		if a, err := mail.ParseAddress(from); err == nil {
			d = a.Address
		}
	}
	if _, after, ok := strings.Cut(d, "@"); ok {
		d = after
	}
	return strings.ToLower(d)
}
