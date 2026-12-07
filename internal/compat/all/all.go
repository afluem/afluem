// Package all lists the provider-compatible APIs the instance serves and
// registers their webhook formats with internal/webhooks. A provider
// package joins by adding its Provider to Providers.
package all

import (
	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/compat/mailgun"
	"github.com/afluem/afluem/internal/compat/postmark"
	"github.com/afluem/afluem/internal/compat/resend"
	"github.com/afluem/afluem/internal/compat/sendgrid"
	"github.com/afluem/afluem/internal/webhooks"
)

// Providers are the compatible APIs, each served at compat.Prefix and
// its name.
var Providers = []compat.Provider{
	resend.Provider{},
	sendgrid.Provider{},
	postmark.Provider{},
	mailgun.Provider{},
}

func init() {
	for _, p := range Providers {
		if f := p.Format(); f != nil {
			webhooks.Register(f)
		}
	}
}
