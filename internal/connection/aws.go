// Package connection checks the access of provider connections and keeps
// their account health: the permission probes Verify access, Verify now
// and the 15-minute schedule share, the history of check runs, and the
// cached health of each region. Every AWS call it makes is a read.
package connection

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/afluem/afluem/internal/provider/ses"
)

// AWS opens what the checks, discovery and the event stream read in a
// provider account. Tests replace it with a fake.
type AWS interface {
	// AssumeRole calls sts:AssumeRole on roleARN, with externalID when it
	// is not empty, and returns the assumed-role ARN.
	AssumeRole(ctx context.Context, region, roleARN, externalID string) (string, error)
	// CallerIdentity returns the ARN of the instance's own credentials.
	CallerIdentity(ctx context.Context, region string) (string, error)
	// Reader returns the read-only clients of a connection in region.
	Reader(ctx context.Context, a ses.Access, region string) (Reader, error)
}

// Reader reads one region of a provider account.
type Reader interface {
	Account(ctx context.Context) (ses.Account, error)
	ConfigurationSets(ctx context.Context) ([]string, error)
	Identities(ctx context.Context) ([]ses.Identity, error)
	IdentityConfigurationSet(ctx context.Context, identity string) (string, error)
	EventDestinations(ctx context.Context, set string) ([]ses.EventDestination, error)
	QueueDepth(ctx context.Context, queueURL string) (int, error)
}

// SES is the AWS of Amazon SES connections over the AWS SDK.
type SES struct{ *ses.AWS }

var _ AWS = SES{}

// Reader returns the ses.Reader of a in region.
func (s SES) Reader(ctx context.Context, a ses.Access, region string) (Reader, error) {
	return s.AWS.Reader(ctx, a, region)
}

// Principal is the AWS principal that assumes the roles of connections,
// as the trust policy of each role must name it.
type Principal struct {
	// ARN is the configured principal; when empty, Get asks STS once.
	ARN string
	AWS AWS

	mu     sync.Mutex
	cached string
}

// ErrNoPrincipal means neither the configuration nor STS named the
// principal.
var ErrNoPrincipal = errors.New("the AWS principal of this instance is unknown: set AFLUEM_AWS_PRINCIPAL_ARN or give the instance AWS credentials")

// Get returns ARN, or the instance's own principal from
// sts:GetCallerIdentity, cached after the first success. An assumed-role
// session becomes the ARN of its role.
func (p *Principal) Get(ctx context.Context) (string, error) {
	if p.ARN != "" {
		return p.ARN, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cached != "" {
		return p.cached, nil
	}
	if p.AWS == nil {
		return "", ErrNoPrincipal
	}
	arn, err := p.AWS.CallerIdentity(ctx, "")
	if err != nil || arn == "" {
		return "", ErrNoPrincipal
	}
	p.cached = RoleOf(arn)
	return p.cached, nil
}

// RoleOf returns the IAM role ARN of an assumed-role session ARN,
// arn:aws:sts::<account>:assumed-role/<name>/<session>, and any other ARN
// unchanged. A role with a path loses it, as STS does not report it.
func RoleOf(arn string) string {
	parts := strings.SplitN(arn, ":", 6)
	if len(parts) != 6 || parts[2] != "sts" {
		return arn
	}
	rest, ok := strings.CutPrefix(parts[5], "assumed-role/")
	if !ok {
		return arn
	}
	name, _, _ := strings.Cut(rest, "/")
	return "arn:" + parts[1] + ":iam::" + parts[4] + ":role/" + name
}

// AccountOf returns the account ID of an ARN, or "".
func AccountOf(arn string) string {
	parts := strings.SplitN(arn, ":", 6)
	if len(parts) != 6 {
		return ""
	}
	return parts[4]
}

// QueueRegion returns the region of an SQS queue URL,
// https://sqs.<region>.amazonaws.com/<account>/<name>, or "".
func QueueRegion(queueURL string) string {
	host, _, _ := strings.Cut(strings.TrimPrefix(queueURL, "https://"), "/")
	region, ok := strings.CutPrefix(strings.TrimSuffix(host, ".amazonaws.com"), "sqs.")
	if !ok || strings.Contains(region, ".") {
		return ""
	}
	return region
}
