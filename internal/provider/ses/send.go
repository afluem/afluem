package ses

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"
	"github.com/aws/smithy-go"

	"github.com/afluem/afluem/internal/delivery"
)

// SendRoleSessionName names the sessions the sender opens on an assumed
// role, as CloudTrail shows them.
const SendRoleSessionName = "afluem-send"

// RemoteMTA is the RemoteMTA of the replies the sender returns.
const RemoteMTA = "email.amazonaws.com"

// Sender sends raw messages through Amazon SES and implements
// delivery.Transport.
type Sender struct {
	client           *sesv2.Client
	configurationSet string
}

var _ delivery.Transport = (*Sender)(nil)

// NewSender returns the sender of a connection in send mode. It reaches
// SES as NewSQSQueue reaches SQS, with a.Region and, when a.RoleARN is
// set, that role assumed with a.ExternalID; a.QueueURL is not used. Every
// message names configurationSet, so SES publishes its events to the
// connection's event stream. The SDK does not retry: a throttled send
// returns at once and the outbox schedules it again.
func NewSender(ctx context.Context, a Access, configurationSet string, opts ...func(*aws.Config)) (*Sender, error) {
	if a.Region == "" {
		return nil, errors.New("ses: a connection needs a region")
	}
	if configurationSet == "" {
		return nil, errors.New("ses: sending needs a configuration set, or SES publishes no event for the mail")
	}
	cfg, err := awsConfig(ctx, a, SendRoleSessionName, opts)
	if err != nil {
		return nil, err
	}
	cfg.RetryMaxAttempts = 1
	return &Sender{client: sesv2.NewFromConfig(cfg), configurationSet: configurationSet}, nil
}

// Name returns "ses".
func (s *Sender) Name() string { return Name }

// Send calls SendEmail with m.Raw as raw content. On success the reply
// carries no SMTP code, since SES returns none, and the SES message ID as
// ProviderMessageID, the ID SES events report. A rejected message, an unverified MAIL FROM domain, a bad
// request and an unknown configuration set are permanent; every other
// error is temporary.
func (s *Sender) Send(ctx context.Context, m delivery.Message) (delivery.Reply, error) {
	out, err := s.client.SendEmail(ctx, &sesv2.SendEmailInput{
		Content:              &types.EmailContent{Raw: &types.RawMessage{Data: m.Raw}},
		Destination:          &types.Destination{ToAddresses: m.To},
		ConfigurationSetName: aws.String(s.configurationSet),
	})
	if err != nil {
		return delivery.Reply{}, sendError(err)
	}
	id := aws.ToString(out.MessageId)
	return delivery.Reply{RemoteMTA: RemoteMTA, ProviderMessageID: id}, nil
}

// sendError maps a SendEmail error. Only a refusal of the message itself
// is permanent; throttling, a paused or suspended account, a denied
// permission, a 5xx answer and a network failure are temporary, so the
// message waits until the account or the role is fixed or the outbox
// gives up.
func sendError(err error) error {
	se := &delivery.SendError{Temporary: true, Err: fmt.Errorf("ses: send: %w", err)}
	var (
		rejected   *types.MessageRejected
		mailFrom   *types.MailFromDomainNotVerifiedException
		badRequest *types.BadRequestException
		notFound   *types.NotFoundException
		apiErr     smithy.APIError
	)
	if errors.As(err, &rejected) || errors.As(err, &mailFrom) || errors.As(err, &badRequest) || errors.As(err, &notFound) {
		se.Temporary = false
	}
	if errors.As(err, &apiErr) {
		se.Reply = delivery.Reply{Text: apiErr.ErrorCode() + ": " + apiErr.ErrorMessage(), RemoteMTA: RemoteMTA}
	}
	return se
}
