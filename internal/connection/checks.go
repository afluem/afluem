package connection

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/afluem/afluem/internal/provider/ses"
)

// CredentialsRole is the credentials of a connection that assumes a role.
const CredentialsRole = "role"

// Check statuses.
const (
	StatusOK   = "ok"
	StatusFail = "fail"
)

// Check groups.
const (
	GroupRole        = "role"
	GroupAccount     = "account"
	GroupEventStream = "event_stream"
)

// Actions the checks call.
const (
	ActionAssumeRole        = "sts:AssumeRole"
	ActionCallerIdentity    = "sts:GetCallerIdentity"
	ActionGetAccount        = "ses:GetAccount"
	ActionListIdentities    = "ses:ListEmailIdentities"
	ActionGetIdentity       = "ses:GetEmailIdentity"
	ActionListSets          = "ses:ListConfigurationSets"
	ActionEventDestinations = "ses:GetConfigurationSetEventDestinations"
	ActionQueueAttributes   = "sqs:GetQueueAttributes"
)

var effects = map[string]string{
	ActionAssumeRole:        "Afluem cannot read this account.",
	ActionCallerIdentity:    "Afluem cannot read this account.",
	ActionGetAccount:        "The quota, the max send rate and production access will not show.",
	ActionListIdentities:    "Identities will not show.",
	ActionGetIdentity:       "The default configuration set of each identity will not show.",
	ActionListSets:          "Configuration sets will not show, so the event stream cannot be set.",
	ActionEventDestinations: "The event destinations of configuration sets will not show.",
	ActionQueueAttributes:   "Messages in queue will not show.",
}

// Check is one result of a run, as stored in provider_check_runs.checks.
type Check struct {
	Group  string `json:"group"`
	ID     string `json:"id"`
	Status string `json:"status"`
	Title  string `json:"title"`
	// Detail is, for a failure, its consequence and the statement that
	// fixes it.
	Detail string `json:"detail,omitempty"`
	// Value is what AWS answered, or the regions the check passed in.
	Value string `json:"value,omitempty"`
	// Action is the IAM action checked.
	Action string `json:"action"`
	// Effect is, for a failure, what does not show while it fails.
	Effect string `json:"effect,omitempty"`
	// Regions are the regions a failure applies to; none means every
	// region.
	Regions []string `json:"regions,omitempty"`
}

// Target is what a run checks.
type Target struct {
	Credentials string
	RoleARN     string
	ExternalID  string
	// Principal names the principal in the fix of a refused role.
	Principal string
	Regions   []string
	// QueueURL is checked with sqs:GetQueueAttributes when set.
	QueueURL string
}

func (t Target) access() ses.Access {
	a := ses.Access{Region: t.Regions[0]}
	if t.Credentials == CredentialsRole {
		a.RoleARN, a.ExternalID = t.RoleARN, t.ExternalID
	}
	return a
}

func (t Target) roleName() string {
	if t.Credentials != CredentialsRole {
		return "the instance's role"
	}
	return t.RoleARN[strings.LastIndex(t.RoleARN, "/")+1:]
}

// Result is what a run found.
type Result struct {
	Checks []Check
	// AccountID is the account the access reached, or "" when the role or
	// the instance credentials failed.
	AccountID string
	// Accounts holds ses:GetAccount for each region where it passed.
	Accounts map[string]ses.Account
	// Identities holds the identities of each region where they were read.
	Identities map[string][]ses.Identity
	// QueueDepth is the queue's ApproximateNumberOfMessages when it was
	// read.
	QueueDepth *int
}

// Passed reports whether no check failed.
func (r Result) Passed() bool {
	return !slices.ContainsFunc(r.Checks, func(c Check) bool { return c.Status != StatusOK })
}

// Probe runs every check of t: the role with and without the external
// ID, or the instance's own identity, then each read action once per
// region. It returns the checks it ran; an unusable role ends the run
// after the role checks.
func Probe(ctx context.Context, aws AWS, t Target) Result {
	res := Result{Accounts: map[string]ses.Account{}, Identities: map[string][]ses.Identity{}}
	if len(t.Regions) == 0 {
		return res
	}
	role, account := probeRole(ctx, aws, t)
	res.Checks = role
	if account == "" {
		return res
	}
	res.AccountID = account

	regions := make([]regionResult, len(t.Regions))
	queueRegion := QueueRegion(t.QueueURL)
	if t.QueueURL != "" && !slices.Contains(t.Regions, queueRegion) {
		regions = append(regions, regionResult{})
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i := range regions {
		region := queueRegion
		if i < len(t.Regions) {
			region = t.Regions[i]
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			regions[i] = probeRegion(ctx, aws, t, region, i < len(t.Regions), region == queueRegion)
		})
	}
	wg.Wait()

	for _, action := range []string{ActionGetAccount, ActionListIdentities, ActionGetIdentity, ActionListSets, ActionEventDestinations, ActionQueueAttributes} {
		if c, ok := summarize(action, regions, t.roleName()); ok {
			res.Checks = append(res.Checks, c)
		}
	}
	for _, r := range regions {
		if r.account != nil {
			res.Accounts[r.region] = *r.account
		}
		if r.identities != nil {
			res.Identities[r.region] = r.identities
		}
		if r.depth != nil {
			res.QueueDepth = r.depth
		}
	}
	return res
}

func probeRole(ctx context.Context, aws AWS, t Target) ([]Check, string) {
	region := t.Regions[0]
	if t.Credentials != CredentialsRole {
		arn, err := aws.CallerIdentity(ctx, region)
		if err != nil {
			return []Check{failed(GroupRole, "instance", ActionCallerIdentity, "The instance has no AWS credentials",
				effects[ActionCallerIdentity]+" Give the instance a role or credentials, then verify again.", err, nil)}, ""
		}
		return []Check{{Group: GroupRole, ID: "instance", Status: StatusOK, Action: ActionCallerIdentity,
			Title: "Called as " + RoleOf(arn), Value: ActionCallerIdentity}}, AccountOf(arn)
	}

	name := t.roleName()
	var checks []Check
	if _, err := aws.AssumeRole(ctx, region, t.RoleARN, t.ExternalID); err != nil {
		return []Check{failed(GroupRole, "assume", ActionAssumeRole, "Could not assume "+name+" with the external ID",
			effects[ActionAssumeRole]+" Let "+cmp.Or(t.Principal, "the Afluem principal")+" assume "+name+" on the condition sts:ExternalId "+t.ExternalID+", then verify again.", err, nil)}, ""
	}
	checks = append(checks, Check{Group: GroupRole, ID: "assume", Status: StatusOK, Action: ActionAssumeRole,
		Title: "Assumed " + name + " with the external ID", Value: ActionAssumeRole})

	_, err := aws.AssumeRole(ctx, region, t.RoleARN, "")
	switch {
	case err != nil && ses.IsAccessDenied(err):
		checks = append(checks, Check{Group: GroupRole, ID: "refused", Status: StatusOK, Action: ActionAssumeRole,
			Title: "Refused without the external ID", Value: cmp.Or(ses.ErrorCode(err), "AccessDenied")})
	case err != nil:
		checks = append(checks, failed(GroupRole, "refused", ActionAssumeRole, "Could not try "+name+" without the external ID",
			"Afluem stores the role only once it refuses a call without the external ID. Verify again.", err, nil))
	default:
		checks = append(checks, Check{Group: GroupRole, ID: "refused", Status: StatusFail, Action: ActionAssumeRole,
			Title:  name + " accepts sts:AssumeRole without the external ID",
			Detail: "Anyone who learns the role ARN can assume it. Add the condition sts:ExternalId " + t.ExternalID + " to its trust policy, then verify again.",
			Effect: "Afluem does not store a role that accepts calls without the external ID.", Value: "assumed"})
	}
	return checks, AccountOf(t.RoleARN)
}

type regionResult struct {
	region     string
	account    *ses.Account
	identities []ses.Identity
	depth      *int
	// errs holds the result of each action tried in the region.
	errs map[string]error
}

func probeRegion(ctx context.Context, aws AWS, t Target, region string, inRegions, queue bool) regionResult {
	r := regionResult{region: region, errs: map[string]error{}}
	reader, err := aws.Reader(ctx, t.access(), region)
	if err != nil {
		for _, a := range []string{ActionGetAccount, ActionListIdentities, ActionListSets} {
			r.errs[a] = err
		}
		return r
	}
	if inRegions {
		acct, err := reader.Account(ctx)
		if r.errs[ActionGetAccount] = err; err == nil {
			r.account = &acct
		}
		ids, err := reader.Identities(ctx)
		if r.errs[ActionListIdentities] = err; err == nil {
			r.identities = ids
			if r.identities == nil {
				r.identities = []ses.Identity{}
			}
			if len(ids) > 0 {
				_, r.errs[ActionGetIdentity] = reader.IdentityConfigurationSet(ctx, ids[0].Name)
			}
		}
		sets, err := reader.ConfigurationSets(ctx)
		if r.errs[ActionListSets] = err; err == nil && len(sets) > 0 {
			_, r.errs[ActionEventDestinations] = reader.EventDestinations(ctx, sets[0])
		}
	}
	if queue && t.QueueURL != "" {
		n, err := reader.QueueDepth(ctx, t.QueueURL)
		if r.errs[ActionQueueAttributes] = err; err == nil {
			r.depth = &n
		}
	}
	return r
}

func summarize(action string, regions []regionResult, roleName string) (Check, bool) {
	var passed, denied, failedIn []string
	var lastErr error
	for _, r := range regions {
		err, tried := r.errs[action]
		switch {
		case !tried:
		case err == nil:
			passed = append(passed, r.region)
		case ses.IsAccessDenied(err):
			denied = append(denied, r.region)
			lastErr = err
		default:
			failedIn = append(failedIn, r.region)
			lastErr = err
		}
	}
	if len(passed)+len(denied)+len(failedIn) == 0 {
		return Check{}, false
	}
	group := GroupAccount
	if action == ActionQueueAttributes {
		group = GroupEventStream
	}
	if len(denied)+len(failedIn) == 0 {
		return Check{Group: group, ID: action, Status: StatusOK, Action: action, Title: action, Value: strings.Join(passed, ", ")}, true
	}
	bad := slices.Concat(denied, failedIn)
	if len(denied) > 0 {
		return failed(group, action, action, action+" is denied in "+strings.Join(bad, ", "),
			effects[action]+" Add "+action+" to the policy of "+roleName+", then verify again.", lastErr, bad), true
	}
	return failed(group, action, action, action+" failed in "+strings.Join(bad, ", "),
		effects[action]+" Verify again; if it keeps failing, check the AWS answer.", lastErr, bad), true
}

func failed(group, id, action, title, detail string, err error, regions []string) Check {
	return Check{Group: group, ID: id, Status: StatusFail, Action: action, Title: title, Detail: detail,
		Effect: effects[action], Value: cmp.Or(ses.ErrorCode(err), "error"), Regions: regions}
}
