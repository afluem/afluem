package ses

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"

	"github.com/afluem/afluem/internal/delivery"
)

type fakeSES struct {
	sts      fakeAWS
	mu       sync.Mutex
	status   int
	errType  string
	requests []map[string]any
	auth     []string
}

func (f *fakeSES) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/v2/email/outbound-emails") {
		f.sts.ServeHTTP(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, in)
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	w.Header().Set("Content-Type", "application/json")
	if f.status != 0 {
		w.Header().Set("X-Amzn-ErrorType", f.errType)
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, `{"message":"refused for the test"}`)
		return
	}
	_, _ = io.WriteString(w, `{"MessageId":"0100019a-ses-message-1"}`)
}

func newSender(t *testing.T, f *fakeSES, role string) *Sender {
	t.Helper()
	isolateAWS(t)
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	a := Access{Region: "us-east-1"}
	if role != "" {
		a.RoleARN, a.ExternalID = role, "afluem-ext-example"
	}
	s, err := NewSender(t.Context(), a, "afluem-events", func(c *aws.Config) { c.BaseEndpoint = aws.String(srv.URL) })
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func rawMessage() delivery.Message {
	return delivery.Message{ID: "0193-outbox", From: "news@example.com", To: []string{"alice@example.net"}, Raw: []byte("From: news@example.com\r\nTo: alice@example.net\r\nSubject: Hi\r\n\r\nHi\r\n")}
}

func TestSenderSendsRawWithConfigurationSet(t *testing.T) {
	f := &fakeSES{}
	s := newSender(t, f, "arn:aws:iam::123456789012:role/afluem-send")

	reply, err := s.Send(t.Context(), rawMessage())
	if err != nil {
		t.Fatal(err)
	}
	if reply.ProviderMessageID != "0100019a-ses-message-1" || reply.Code != 0 || reply.RemoteMTA != RemoteMTA {
		t.Fatalf("reply %+v", reply)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) != 1 {
		t.Fatalf("%d SendEmail calls", len(f.requests))
	}
	in := f.requests[0]
	content, _ := in["Content"].(map[string]any)
	raw, _ := content["Raw"].(map[string]any)
	if in["ConfigurationSetName"] != "afluem-events" || raw["Data"] != "RnJvbTogbmV3c0BleGFtcGxlLmNvbQ0KVG86IGFsaWNlQGV4YW1wbGUubmV0DQpTdWJqZWN0OiBIaQ0KDQpIaQ0K" {
		t.Errorf("SendEmail input %v", in)
	}
	if f.sts.assumed.Get("RoleSessionName") != SendRoleSessionName || f.sts.assumed.Get("ExternalId") != "afluem-ext-example" {
		t.Errorf("AssumeRole form %v", f.sts.assumed)
	}
	if !strings.Contains(f.auth[0], "Credential=ASIAASSUMEDEXAMPLE/") {
		t.Errorf("SendEmail signed with %q, want the assumed role", f.auth[0])
	}
}

func TestSenderMapsErrors(t *testing.T) {
	for _, tc := range []struct {
		status    int
		errType   string
		temporary bool
	}{
		{http.StatusTooManyRequests, "TooManyRequestsException", true},
		{http.StatusBadRequest, "Throttling", true},
		{http.StatusBadRequest, "SendingPausedException", true},
		{http.StatusInternalServerError, "InternalServiceErrorException", true},
		{http.StatusForbidden, "AccessDeniedException", true},
		{http.StatusBadRequest, "MessageRejected", false},
		{http.StatusBadRequest, "MailFromDomainNotVerifiedException", false},
		{http.StatusBadRequest, "BadRequestException", false},
	} {
		t.Run(tc.errType, func(t *testing.T) {
			s := newSender(t, &fakeSES{status: tc.status, errType: tc.errType}, "")
			_, err := s.Send(t.Context(), rawMessage())
			var se *delivery.SendError
			if !errors.As(err, &se) {
				t.Fatalf("err %v is not a SendError", err)
			}
			if se.Temporary != tc.temporary || !strings.HasPrefix(se.Reply.Text, tc.errType+": ") {
				t.Errorf("temporary %v, reply %+v; want temporary %v", se.Temporary, se.Reply, tc.temporary)
			}
		})
	}
}

func TestNewSenderValidates(t *testing.T) {
	isolateAWS(t)
	for _, tc := range []struct {
		a   Access
		set string
	}{
		{Access{}, "afluem-events"},
		{Access{Region: "us-east-1"}, ""},
		{Access{Region: "us-east-1", RoleARN: "arn:aws:iam::123456789012:role/afluem-send"}, "afluem-events"},
	} {
		if _, err := NewSender(t.Context(), tc.a, tc.set); err == nil {
			t.Errorf("NewSender(%+v, %q) accepted", tc.a, tc.set)
		}
	}
}
