// Package connectiontest provides a fake connection.AWS for tests: an
// Amazon SES account held in memory, with permissions that can be denied
// one action at a time.
package connectiontest

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/aws/smithy-go"

	"github.com/afluem/afluem/internal/connection"
	"github.com/afluem/afluem/internal/provider/ses"
)

// Account is the account ID of the fake.
const Account = "123456789012"

// RoleARN is the role the fake lets in.
const RoleARN = "arn:aws:iam::" + Account + ":role/afluem-observe"

// AWS is a fake connection.AWS. Its zero value refuses everything; New
// returns a working account.
type AWS struct {
	mu sync.Mutex
	// AcceptsWithoutExternalID lets the role in without the external ID.
	AcceptsWithoutExternalID bool
	// Denied holds the IAM actions that answer AccessDenied.
	Denied map[string]bool
	// Accounts holds ses:GetAccount by region; a region without one
	// answers as a sandbox.
	Accounts map[string]ses.Account
	// Identities and Sets hold the identities and configuration sets by
	// region.
	Identities map[string][]ses.Identity
	Sets       map[string][]string
	// Destinations holds the event destinations by configuration set.
	Destinations map[string][]ses.EventDestination
	// Queues holds ApproximateNumberOfMessages by queue URL.
	Queues map[string]int
	// Calls lists every call as "<action> <region>".
	Calls []string
}

var _ connection.AWS = (*AWS)(nil)

// New returns an account with us-east-1 in production and eu-west-1 in
// the sandbox, two identities, the sets prod-transactional (to SNS) and
// prod-marketing (no destination) in us-east-1, and the queue
// afluem-ses-events with 12 messages.
func New() *AWS {
	return &AWS{
		Denied: map[string]bool{},
		Accounts: map[string]ses.Account{
			"us-east-1": {Production: true, SendingEnabled: true, EnforcementStatus: "healthy", SentLast24Hours: 16432, Max24HourSend: 100000, MaxSendRate: 50},
		},
		Identities: map[string][]ses.Identity{
			"us-east-1": {
				{Name: "example.net", Kind: "domain", Status: "verified", ConfigurationSet: "prod-transactional"},
				{Name: "billing@example.net", Kind: "email_address", Status: "verified"},
			},
			"eu-west-1": {{Name: "eu.example.net", Kind: "domain", Status: "pending"}},
		},
		Sets: map[string][]string{"us-east-1": {"prod-transactional", "prod-marketing"}},
		Destinations: map[string][]ses.EventDestination{
			"prod-transactional": {{Name: "afluem", Kind: "sns", Target: "ses-events", EventTypes: []string{"SEND", "DELIVERY", "BOUNCE", "COMPLAINT"}}},
		},
		Queues: map[string]int{"https://sqs.us-east-1.amazonaws.com/" + Account + "/afluem-ses-events": 12},
	}
}

func (f *AWS) call(action, region string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, action+" "+region)
	if f.Denied[action] {
		return &smithy.GenericAPIError{Code: "AccessDenied", Message: "not authorized to perform " + action}
	}
	return nil
}

// Count returns how many calls of action were made.
func (f *AWS) Count(action string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.Calls {
		if strings.HasPrefix(c, action+" ") {
			n++
		}
	}
	return n
}

// AssumeRole lets a role named afluem-observe in any account in with any
// external ID and, only when AcceptsWithoutExternalID, without one.
func (f *AWS) AssumeRole(_ context.Context, region, roleARN, externalID string) (string, error) {
	if err := f.call(connection.ActionAssumeRole, region); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasSuffix(roleARN, ":role/afluem-observe") || (externalID == "" && !f.AcceptsWithoutExternalID) {
		return "", &smithy.GenericAPIError{Code: "AccessDenied", Message: "not authorized to perform sts:AssumeRole"}
	}
	return "arn:aws:sts::" + connection.AccountOf(roleARN) + ":assumed-role/afluem-observe/" + ses.CheckRoleSessionName, nil
}

// CallerIdentity answers an instance role of Account.
func (f *AWS) CallerIdentity(_ context.Context, region string) (string, error) {
	if err := f.call(connection.ActionCallerIdentity, region); err != nil {
		return "", err
	}
	return "arn:aws:sts::" + Account + ":assumed-role/afluem-instance/i-0abc", nil
}

// Reader returns the fake region.
func (f *AWS) Reader(_ context.Context, _ ses.Access, region string) (connection.Reader, error) {
	return reader{f: f, region: region}, nil
}

type reader struct {
	f      *AWS
	region string
}

func (r reader) Account(context.Context) (ses.Account, error) {
	if err := r.f.call(connection.ActionGetAccount, r.region); err != nil {
		return ses.Account{}, err
	}
	r.f.mu.Lock()
	defer r.f.mu.Unlock()
	if a, ok := r.f.Accounts[r.region]; ok {
		return a, nil
	}
	return ses.Account{SendingEnabled: true, EnforcementStatus: "healthy", Max24HourSend: 200, MaxSendRate: 1}, nil
}

func (r reader) ConfigurationSets(context.Context) ([]string, error) {
	if err := r.f.call(connection.ActionListSets, r.region); err != nil {
		return nil, err
	}
	r.f.mu.Lock()
	defer r.f.mu.Unlock()
	return slices.Clone(r.f.Sets[r.region]), nil
}

func (r reader) Identities(context.Context) ([]ses.Identity, error) {
	if err := r.f.call(connection.ActionListIdentities, r.region); err != nil {
		return nil, err
	}
	r.f.mu.Lock()
	defer r.f.mu.Unlock()
	var out []ses.Identity
	for _, i := range r.f.Identities[r.region] {
		i.ConfigurationSet = ""
		out = append(out, i)
	}
	return out, nil
}

func (r reader) IdentityConfigurationSet(_ context.Context, identity string) (string, error) {
	if err := r.f.call(connection.ActionGetIdentity, r.region); err != nil {
		return "", err
	}
	r.f.mu.Lock()
	defer r.f.mu.Unlock()
	for _, i := range r.f.Identities[r.region] {
		if i.Name == identity {
			return i.ConfigurationSet, nil
		}
	}
	return "", &smithy.GenericAPIError{Code: "NotFoundException"}
}

func (r reader) EventDestinations(_ context.Context, set string) ([]ses.EventDestination, error) {
	if err := r.f.call(connection.ActionEventDestinations, r.region); err != nil {
		return nil, err
	}
	r.f.mu.Lock()
	defer r.f.mu.Unlock()
	if !slices.Contains(r.f.Sets[r.region], set) {
		return nil, &smithy.GenericAPIError{Code: "NotFoundException"}
	}
	return slices.Clone(r.f.Destinations[set]), nil
}

func (r reader) QueueDepth(_ context.Context, queueURL string) (int, error) {
	if err := r.f.call(connection.ActionQueueAttributes, r.region); err != nil {
		return 0, err
	}
	r.f.mu.Lock()
	defer r.f.mu.Unlock()
	n, ok := r.f.Queues[queueURL]
	if !ok {
		return 0, &smithy.GenericAPIError{Code: "AWS.SimpleQueueService.NonExistentQueue"}
	}
	return n, nil
}
