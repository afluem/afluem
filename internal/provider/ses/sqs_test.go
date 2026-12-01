package ses

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
)

const queueURL = "https://sqs.us-east-1.amazonaws.com/123456789012/afluem-ses-events"

type fakeAWS struct {
	mu        sync.Mutex
	assumed   url.Values
	sqsCalls  []map[string]any
	sqsTarget []string
	sqsAuth   []string
}

func (f *fakeAWS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	if target := r.Header.Get("X-Amz-Target"); target != "" {
		var in map[string]any
		_ = json.Unmarshal(body, &in)
		f.sqsCalls = append(f.sqsCalls, in)
		f.sqsTarget = append(f.sqsTarget, target)
		f.sqsAuth = append(f.sqsAuth, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/x-amz-json-1.0")
		if strings.HasSuffix(target, ".ReceiveMessage") {
			_, _ = io.WriteString(w, `{"Messages":[{"MessageId":"sqs-1","ReceiptHandle":"rh-1","Body":"{}"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
		return
	}
	form, _ := url.ParseQuery(string(body))
	if form.Get("Action") != "AssumeRole" {
		http.Error(w, "unexpected call", http.StatusBadRequest)
		return
	}
	f.assumed = form
	w.Header().Set("Content-Type", "text/xml")
	_, _ = io.WriteString(w, `<AssumeRoleResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleResult>`+
		`<AssumedRoleUser><Arn>arn:aws:sts::123456789012:assumed-role/afluem-observe/afluem-observe</Arn><AssumedRoleId>AROAEXAMPLE:afluem-observe</AssumedRoleId></AssumedRoleUser>`+
		`<Credentials><AccessKeyId>ASIAASSUMEDEXAMPLE</AccessKeyId><SecretAccessKey>assumed-example</SecretAccessKey><SessionToken>token-example</SessionToken><Expiration>2099-01-01T00:00:00Z</Expiration></Credentials>`+
		`</AssumeRoleResult><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></AssumeRoleResponse>`)
}

func isolateAWS(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIABASEEXAMPLE")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "base-example")
	t.Setenv("AWS_SESSION_TOKEN", "")
}

func TestSQSQueueAssumesRoleWithExternalID(t *testing.T) {
	isolateAWS(t)
	fake := &fakeAWS{}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	q, err := NewSQSQueue(t.Context(), Access{
		Region:     "us-east-1",
		QueueURL:   queueURL,
		RoleARN:    "arn:aws:iam::123456789012:role/afluem-observe",
		ExternalID: "afluem-ext-example",
	}, func(c *aws.Config) { c.BaseEndpoint = aws.String(srv.URL) })
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := q.Receive(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].ID != "sqs-1" || msgs[0].ReceiptHandle != "rh-1" || msgs[0].Body != "{}" {
		t.Fatalf("messages %+v", msgs)
	}
	if err := q.Delete(t.Context(), "rh-1"); err != nil {
		t.Fatal(err)
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.assumed.Get("ExternalId") != "afluem-ext-example" || fake.assumed.Get("RoleArn") != "arn:aws:iam::123456789012:role/afluem-observe" || fake.assumed.Get("RoleSessionName") != RoleSessionName {
		t.Errorf("AssumeRole form %v", fake.assumed)
	}
	if len(fake.sqsCalls) != 2 {
		t.Fatalf("SQS calls %v", fake.sqsTarget)
	}
	recv := fake.sqsCalls[0]
	if !strings.HasSuffix(fake.sqsTarget[0], ".ReceiveMessage") || recv["QueueUrl"] != queueURL || recv["MaxNumberOfMessages"] != float64(10) || recv["WaitTimeSeconds"] != float64(20) {
		t.Errorf("ReceiveMessage %s %v", fake.sqsTarget[0], recv)
	}
	del := fake.sqsCalls[1]
	if !strings.HasSuffix(fake.sqsTarget[1], ".DeleteMessage") || del["ReceiptHandle"] != "rh-1" || del["QueueUrl"] != queueURL {
		t.Errorf("DeleteMessage %s %v", fake.sqsTarget[1], del)
	}
	for _, auth := range fake.sqsAuth {
		if !strings.Contains(auth, "Credential=ASIAASSUMEDEXAMPLE/") {
			t.Errorf("SQS call signed with %q, want the assumed role", auth)
		}
	}
}

func TestSQSQueueDefaultChainWithoutRole(t *testing.T) {
	isolateAWS(t)
	fake := &fakeAWS{}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	q, err := NewSQSQueue(t.Context(), Access{Region: "eu-west-1", QueueURL: queueURL}, func(c *aws.Config) { c.BaseEndpoint = aws.String(srv.URL) })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.Receive(t.Context()); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.assumed != nil {
		t.Error("assumed a role without a role ARN")
	}
	if len(fake.sqsAuth) != 1 || !strings.Contains(fake.sqsAuth[0], "Credential=AKIABASEEXAMPLE/") {
		t.Errorf("signed with %v", fake.sqsAuth)
	}
}

func TestNewSQSQueueValidates(t *testing.T) {
	isolateAWS(t)
	for _, a := range []Access{
		{QueueURL: queueURL},
		{Region: "us-east-1"},
		{Region: "us-east-1", QueueURL: queueURL, RoleARN: "arn:aws:iam::123456789012:role/afluem-observe"},
	} {
		if _, err := NewSQSQueue(t.Context(), a); err == nil {
			t.Errorf("NewSQSQueue(%+v) accepted", a)
		}
	}
}
