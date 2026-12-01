package ses

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"
)

// CheckRoleSessionName names the sessions the permission checks and
// discovery open on an assumed role, as CloudTrail shows them.
const CheckRoleSessionName = "afluem-check"

// maxPages bounds every paginated read, so a huge account cannot hold a
// request open.
const maxPages = 20

// defaultSTSRegion is the region of STS calls when neither the caller nor
// the environment names one.
const defaultSTSRegion = "us-east-1"

// AWS opens the read-only clients of connections. It keeps one set of
// credentials per role and external ID, so the checks, discovery and the
// event stream of a connection share one assumed-role session. It is safe
// for concurrent use.
type AWS struct {
	opts []func(*aws.Config)

	mu       sync.Mutex
	sessions map[string]aws.Config
}

// NewAWS returns an AWS whose clients load the default AWS configuration
// and then apply opts, such as one setting BaseEndpoint in tests.
func NewAWS(opts ...func(*aws.Config)) *AWS {
	return &AWS{opts: opts, sessions: map[string]aws.Config{}}
}

// AssumeRole calls sts:AssumeRole on roleARN in region with the process's
// own credentials, with externalID when it is not empty, and returns the
// ARN of the assumed-role session. It keeps no credentials: it only tells
// whether the role's trust policy lets Afluem in.
func (x *AWS) AssumeRole(ctx context.Context, region, roleARN, externalID string) (string, error) {
	cfg, err := x.load(ctx, region)
	if err != nil {
		return "", err
	}
	in := &sts.AssumeRoleInput{RoleArn: aws.String(roleARN), RoleSessionName: aws.String(CheckRoleSessionName), DurationSeconds: aws.Int32(900)}
	if externalID != "" {
		in.ExternalId = aws.String(externalID)
	}
	out, err := sts.NewFromConfig(cfg).AssumeRole(ctx, in)
	if err != nil {
		return "", fmt.Errorf("ses: assume role: %w", err)
	}
	if out.AssumedRoleUser == nil {
		return "", nil
	}
	return aws.ToString(out.AssumedRoleUser.Arn), nil
}

// CallerIdentity returns the ARN of the process's own AWS credentials,
// from sts:GetCallerIdentity in region.
func (x *AWS) CallerIdentity(ctx context.Context, region string) (string, error) {
	cfg, err := x.load(ctx, region)
	if err != nil {
		return "", err
	}
	out, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return "", fmt.Errorf("ses: get caller identity: %w", err)
	}
	return aws.ToString(out.Arn), nil
}

// Reader returns the read-only clients of a connection in region: a's
// role assumed with a.ExternalID, or the process's own credentials when
// a.RoleARN is empty. a.Region is the region of STS; a.QueueURL is not
// used. It makes no AWS call itself.
func (x *AWS) Reader(ctx context.Context, a Access, region string) (*Reader, error) {
	if region == "" {
		return nil, errors.New("ses: a reader needs a region")
	}
	if a.Region == "" {
		a.Region = region
	}
	key := a.RoleARN + "\x00" + a.ExternalID
	x.mu.Lock()
	cfg, ok := x.sessions[key]
	x.mu.Unlock()
	if !ok {
		var err error
		if cfg, err = awsConfig(ctx, a, CheckRoleSessionName, x.opts); err != nil {
			return nil, err
		}
		x.mu.Lock()
		if existing, found := x.sessions[key]; found {
			cfg = existing
		} else {
			x.sessions[key] = cfg
		}
		x.mu.Unlock()
	}
	cfg = cfg.Copy()
	cfg.Region = region
	return &Reader{ses: sesv2.NewFromConfig(cfg), sqs: sqs.NewFromConfig(cfg)}, nil
}

func (x *AWS) load(ctx context.Context, region string) (aws.Config, error) {
	var load []func(*config.LoadOptions) error
	if region != "" {
		load = append(load, config.WithRegion(region))
	}
	cfg, err := config.LoadDefaultConfig(ctx, load...)
	if err != nil {
		return aws.Config{}, fmt.Errorf("ses: load AWS configuration: %w", err)
	}
	if cfg.Region == "" {
		cfg.Region = defaultSTSRegion
	}
	for _, o := range x.opts {
		o(&cfg)
	}
	return cfg, nil
}

// Reader reads one region of a connection. Every method is a read; none
// changes anything in AWS.
type Reader struct {
	ses *sesv2.Client
	sqs *sqs.Client
}

// Account is what ses:GetAccount reports for one region.
type Account struct {
	Production        bool
	SendingEnabled    bool
	EnforcementStatus string
	SentLast24Hours   float64
	Max24HourSend     float64
	MaxSendRate       float64
}

// Identity is one SES identity of a region.
type Identity struct {
	Name string `json:"name"`
	// Kind is "domain" or "email_address".
	Kind string `json:"kind"`
	// Status is "verified", "pending" or "failed".
	Status string `json:"status"`
	// ConfigurationSet is the identity's default configuration set, or "".
	ConfigurationSet string `json:"configuration_set,omitempty"`
}

// EventDestination is one enabled event destination of a configuration
// set.
type EventDestination struct {
	Name string `json:"name"`
	// Kind is "sns", "eventbridge", "cloudwatch", "firehose" or "pinpoint".
	Kind string `json:"kind"`
	// Target is the topic or bus name, or "".
	Target string `json:"target,omitempty"`
	// EventTypes are the SES event types it publishes, such as "BOUNCE".
	EventTypes []string `json:"event_types"`
}

// Label is how the console shows the destination, such as
// "SNS ses-events".
func (d EventDestination) Label() string {
	name := map[string]string{"sns": "SNS", "eventbridge": "EventBridge", "cloudwatch": "CloudWatch", "firehose": "Firehose", "pinpoint": "Pinpoint"}[d.Kind]
	if d.Target == "" {
		return name
	}
	return name + " " + d.Target
}

// Account calls ses:GetAccount.
func (r *Reader) Account(ctx context.Context) (Account, error) {
	out, err := r.ses.GetAccount(ctx, &sesv2.GetAccountInput{})
	if err != nil {
		return Account{}, fmt.Errorf("ses: get account: %w", err)
	}
	a := Account{
		Production:        out.ProductionAccessEnabled,
		SendingEnabled:    out.SendingEnabled,
		EnforcementStatus: strings.ToLower(aws.ToString(out.EnforcementStatus)),
	}
	if q := out.SendQuota; q != nil {
		a.SentLast24Hours, a.Max24HourSend, a.MaxSendRate = q.SentLast24Hours, q.Max24HourSend, q.MaxSendRate
	}
	return a, nil
}

// ConfigurationSets calls ses:ListConfigurationSets and returns the names.
func (r *Reader) ConfigurationSets(ctx context.Context) ([]string, error) {
	var names []string
	var token *string
	for range maxPages {
		out, err := r.ses.ListConfigurationSets(ctx, &sesv2.ListConfigurationSetsInput{NextToken: token, PageSize: aws.Int32(1000)})
		if err != nil {
			return nil, fmt.Errorf("ses: list configuration sets: %w", err)
		}
		names = append(names, out.ConfigurationSets...)
		if token = out.NextToken; token == nil {
			break
		}
	}
	return names, nil
}

// Identities calls ses:ListEmailIdentities. The identities carry no
// ConfigurationSet; IdentityConfigurationSet reads it.
func (r *Reader) Identities(ctx context.Context) ([]Identity, error) {
	var ids []Identity
	var token *string
	for range maxPages {
		out, err := r.ses.ListEmailIdentities(ctx, &sesv2.ListEmailIdentitiesInput{NextToken: token, PageSize: aws.Int32(1000)})
		if err != nil {
			return nil, fmt.Errorf("ses: list email identities: %w", err)
		}
		for _, i := range out.EmailIdentities {
			id := Identity{Name: aws.ToString(i.IdentityName), Kind: "domain", Status: "pending"}
			if i.IdentityType == types.IdentityTypeEmailAddress {
				id.Kind = "email_address"
			}
			switch i.VerificationStatus {
			case types.VerificationStatusSuccess:
				id.Status = "verified"
			case types.VerificationStatusFailed, types.VerificationStatusTemporaryFailure:
				id.Status = "failed"
			}
			ids = append(ids, id)
		}
		if token = out.NextToken; token == nil {
			break
		}
	}
	return ids, nil
}

// IdentityConfigurationSet calls ses:GetEmailIdentity and returns the
// identity's default configuration set, or "".
func (r *Reader) IdentityConfigurationSet(ctx context.Context, identity string) (string, error) {
	out, err := r.ses.GetEmailIdentity(ctx, &sesv2.GetEmailIdentityInput{EmailIdentity: aws.String(identity)})
	if err != nil {
		return "", fmt.Errorf("ses: get email identity: %w", err)
	}
	return aws.ToString(out.ConfigurationSetName), nil
}

// EventDestinations calls ses:GetConfigurationSetEventDestinations and
// returns the enabled destinations of set. A set that does not exist in
// the region returns an error for which IsNotFound is true.
func (r *Reader) EventDestinations(ctx context.Context, set string) ([]EventDestination, error) {
	out, err := r.ses.GetConfigurationSetEventDestinations(ctx, &sesv2.GetConfigurationSetEventDestinationsInput{ConfigurationSetName: aws.String(set)})
	if err != nil {
		return nil, fmt.Errorf("ses: get configuration set event destinations: %w", err)
	}
	var ds []EventDestination
	for _, d := range out.EventDestinations {
		if !d.Enabled {
			continue
		}
		e := EventDestination{Name: aws.ToString(d.Name)}
		switch {
		case d.SnsDestination != nil:
			e.Kind, e.Target = "sns", lastPart(aws.ToString(d.SnsDestination.TopicArn), ":")
		case d.EventBridgeDestination != nil:
			e.Kind, e.Target = "eventbridge", lastPart(aws.ToString(d.EventBridgeDestination.EventBusArn), "/")
		case d.CloudWatchDestination != nil:
			e.Kind = "cloudwatch"
		case d.KinesisFirehoseDestination != nil:
			e.Kind, e.Target = "firehose", lastPart(aws.ToString(d.KinesisFirehoseDestination.DeliveryStreamArn), "/")
		case d.PinpointDestination != nil:
			e.Kind = "pinpoint"
		default:
			continue
		}
		for _, t := range d.MatchingEventTypes {
			e.EventTypes = append(e.EventTypes, string(t))
		}
		ds = append(ds, e)
	}
	return ds, nil
}

// QueueDepth calls sqs:GetQueueAttributes on queueURL and returns its
// ApproximateNumberOfMessages.
func (r *Reader) QueueDepth(ctx context.Context, queueURL string) (int, error) {
	out, err := r.sqs.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{
		QueueUrl:       aws.String(queueURL),
		AttributeNames: []sqstypes.QueueAttributeName{sqstypes.QueueAttributeNameApproximateNumberOfMessages},
	})
	if err != nil {
		return 0, fmt.Errorf("ses: get queue attributes: %w", err)
	}
	var n int
	if _, err := fmt.Sscan(out.Attributes[string(sqstypes.QueueAttributeNameApproximateNumberOfMessages)], &n); err != nil {
		return 0, errors.New("ses: get queue attributes: ApproximateNumberOfMessages is not a number")
	}
	return n, nil
}

func lastPart(s, sep string) string {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[i+1:]
	}
	return s
}

// ErrorCode returns the AWS error code of err, such as "AccessDenied", or
// "" when err carries none.
func ErrorCode(err error) string {
	if apiErr, ok := errors.AsType[smithy.APIError](err); ok {
		return apiErr.ErrorCode()
	}
	return ""
}

// IsAccessDenied reports whether AWS refused err's call for lack of
// permission.
func IsAccessDenied(err error) bool {
	switch code := ErrorCode(err); {
	case code == "":
		return false
	case strings.Contains(code, "AccessDenied"), code == "AuthorizationError", code == "UnauthorizedOperation", code == "NotAuthorized":
		return true
	}
	return false
}

// IsNotFound reports whether err's call named a resource that does not
// exist, such as a configuration set or a queue.
func IsNotFound(err error) bool {
	if _, ok := errors.AsType[*types.NotFoundException](err); ok {
		return true
	}
	if _, ok := errors.AsType[*sqstypes.QueueDoesNotExist](err); ok {
		return true
	}
	code := ErrorCode(err)
	return code == "NotFoundException" || code == "AWS.SimpleQueueService.NonExistentQueue" || code == "QueueDoesNotExist"
}
