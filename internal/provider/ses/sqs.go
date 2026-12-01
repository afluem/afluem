package ses

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

// RoleSessionName names the sessions Afluem opens on an assumed role, as
// CloudTrail shows them.
const RoleSessionName = "afluem-observe"

// Access is how a connection reaches its queue.
type Access struct {
	Region   string
	QueueURL string
	// RoleARN is the role to assume with ExternalID; when empty, the
	// default credential chain of the process is used, as when the
	// instance runs in the same AWS account with its own role.
	RoleARN    string
	ExternalID string
}

// SQSQueue is a Queue on Amazon SQS.
type SQSQueue struct {
	client *sqs.Client
	url    string
}

var _ Queue = (*SQSQueue)(nil)

// NewSQSQueue returns the queue of a connection. It loads the default AWS
// configuration for a.Region and, when a.RoleARN is set, assumes that role
// with a.ExternalID through STS, refreshing the credentials before they
// expire. It makes no AWS call itself; the first Receive does. Each
// option, such as one setting BaseEndpoint, edits the loaded aws.Config.
func NewSQSQueue(ctx context.Context, a Access, opts ...func(*aws.Config)) (*SQSQueue, error) {
	if a.Region == "" || a.QueueURL == "" {
		return nil, errors.New("ses: a connection needs a region and a queue URL")
	}
	cfg, err := awsConfig(ctx, a, RoleSessionName, opts)
	if err != nil {
		return nil, err
	}
	return &SQSQueue{client: sqs.NewFromConfig(cfg), url: a.QueueURL}, nil
}

// Receive long-polls for 20 seconds and returns up to 10 messages.
func (q *SQSQueue) Receive(ctx context.Context) ([]QueueMessage, error) {
	out, err := q.client.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
		QueueUrl:            aws.String(q.url),
		MaxNumberOfMessages: 10,
		WaitTimeSeconds:     20,
	})
	if err != nil {
		return nil, fmt.Errorf("ses: receive: %w", err)
	}
	msgs := make([]QueueMessage, 0, len(out.Messages))
	for _, m := range out.Messages {
		msgs = append(msgs, QueueMessage{ID: aws.ToString(m.MessageId), Body: aws.ToString(m.Body), ReceiptHandle: aws.ToString(m.ReceiptHandle)})
	}
	return msgs, nil
}

// Delete deletes one received message.
func (q *SQSQueue) Delete(ctx context.Context, receiptHandle string) error {
	if _, err := q.client.DeleteMessage(ctx, &sqs.DeleteMessageInput{QueueUrl: aws.String(q.url), ReceiptHandle: aws.String(receiptHandle)}); err != nil {
		return fmt.Errorf("ses: delete: %w", err)
	}
	return nil
}

// awsConfig loads the default AWS configuration for a.Region, applies
// opts, and, when a.RoleARN is set, assumes that role with a.ExternalID
// under session, refreshing the credentials before they expire.
func awsConfig(ctx context.Context, a Access, session string, opts []func(*aws.Config)) (aws.Config, error) {
	if a.RoleARN != "" && a.ExternalID == "" {
		return aws.Config{}, errors.New("ses: a role needs an external ID")
	}
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(a.Region))
	if err != nil {
		return aws.Config{}, fmt.Errorf("ses: load AWS configuration: %w", err)
	}
	for _, o := range opts {
		o(&cfg)
	}
	if a.RoleARN != "" {
		cfg.Credentials = aws.NewCredentialsCache(stscreds.NewAssumeRoleProvider(sts.NewFromConfig(cfg), a.RoleARN, func(o *stscreds.AssumeRoleOptions) {
			o.ExternalID = aws.String(a.ExternalID)
			o.RoleSessionName = session
		}))
	}
	return cfg, nil
}
