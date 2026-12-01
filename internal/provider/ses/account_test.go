package ses

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
)

type fakeAccount struct {
	mu        sync.Mutex
	assumes   []url.Values
	paths     []string
	auth      []string
	denyPaths map[string]bool
}

const stsError = `<ErrorResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><Error><Type>Sender</Type><Code>AccessDenied</Code>` +
	`<Message>not authorized to perform sts:AssumeRole</Message></Error><RequestId>1</RequestId></ErrorResponse>`

func (f *fakeAccount) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	if target := r.Header.Get("X-Amz-Target"); target != "" {
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/x-amz-json-1.0")
		if strings.HasSuffix(target, ".GetQueueAttributes") && strings.Contains(string(body), "ApproximateNumberOfMessages") {
			_, _ = io.WriteString(w, `{"Attributes":{"ApproximateNumberOfMessages":"7"}}`)
			return
		}
		http.Error(w, "unexpected call", http.StatusBadRequest)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/v2/email/") {
		f.paths = append(f.paths, r.Method+" "+r.URL.RequestURI())
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if f.denyPaths[r.URL.Path] {
			w.Header().Set("X-Amzn-ErrorType", "AccessDeniedException")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"message":"denied for the test"}`)
			return
		}
		switch r.URL.Path {
		case "/v2/email/account":
			_, _ = io.WriteString(w, `{"ProductionAccessEnabled":true,"SendingEnabled":true,"EnforcementStatus":"PROBATION",`+
				`"SendQuota":{"Max24HourSend":50000,"MaxSendRate":14,"SentLast24Hours":1200}}`)
		case "/v2/email/list-identities":
			if !strings.Contains(string(body), `"NextToken":"p2"`) {
				_, _ = io.WriteString(w, `{"EmailIdentities":[{"IdentityName":"example.net","IdentityType":"DOMAIN","VerificationStatus":"SUCCESS","SendingEnabled":true}],"NextToken":"p2"}`)
				return
			}
			_, _ = io.WriteString(w, `{"EmailIdentities":[{"IdentityName":"ops@example.net","IdentityType":"EMAIL_ADDRESS","VerificationStatus":"TEMPORARY_FAILURE"},`+
				`{"IdentityName":"new.example.net","IdentityType":"MANAGED_DOMAIN","VerificationStatus":"PENDING"}]}`)
		case "/v2/email/identities/example.net":
			_, _ = io.WriteString(w, `{"IdentityType":"DOMAIN","ConfigurationSetName":"prod"}`)
		case "/v2/email/list-configuration-sets":
			_, _ = io.WriteString(w, `{"ConfigurationSets":["prod","staging"]}`)
		case "/v2/email/configuration-sets/prod/event-destinations":
			_, _ = io.WriteString(w, `{"EventDestinations":[`+
				`{"Name":"afluem","Enabled":true,"MatchingEventTypes":["SEND","BOUNCE"],"SnsDestination":{"TopicArn":"arn:aws:sns:us-east-1:123456789012:ses-events"}},`+
				`{"Name":"bus","Enabled":true,"MatchingEventTypes":["DELIVERY"],"EventBridgeDestination":{"EventBusArn":"arn:aws:events:us-east-1:123456789012:event-bus/default"}},`+
				`{"Name":"metrics","Enabled":true,"MatchingEventTypes":["SEND"],"CloudWatchDestination":{"DimensionConfigurations":[]}},`+
				`{"Name":"old","Enabled":false,"MatchingEventTypes":["SEND"],"SnsDestination":{"TopicArn":"arn:aws:sns:us-east-1:123456789012:old"}}]}`)
		default:
			w.Header().Set("X-Amzn-ErrorType", "NotFoundException")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"not found"}`)
		}
		return
	}
	form, _ := url.ParseQuery(string(body))
	w.Header().Set("Content-Type", "text/xml")
	switch form.Get("Action") {
	case "GetCallerIdentity":
		_, _ = io.WriteString(w, `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult>`+
			`<Arn>arn:aws:sts::111122223333:assumed-role/afluem/i-0abc</Arn><UserId>AROA:i-0abc</UserId><Account>111122223333</Account>`+
			`</GetCallerIdentityResult><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></GetCallerIdentityResponse>`)
	case "AssumeRole":
		f.assumes = append(f.assumes, form)
		if form.Get("ExternalId") == "" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, stsError)
			return
		}
		_, _ = io.WriteString(w, `<AssumeRoleResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleResult>`+
			`<AssumedRoleUser><Arn>arn:aws:sts::123456789012:assumed-role/afluem-observe/afluem-check</Arn><AssumedRoleId>AROA:afluem-check</AssumedRoleId></AssumedRoleUser>`+
			`<Credentials><AccessKeyId>ASIAASSUMEDEXAMPLE</AccessKeyId><SecretAccessKey>assumed-example</SecretAccessKey><SessionToken>token-example</SessionToken><Expiration>2099-01-01T00:00:00Z</Expiration></Credentials>`+
			`</AssumeRoleResult><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></AssumeRoleResponse>`)
	default:
		http.Error(w, "unexpected call", http.StatusBadRequest)
	}
}

func newFakeAccount(t *testing.T) (*fakeAccount, *AWS) {
	t.Helper()
	isolateAWS(t)
	f := &fakeAccount{denyPaths: map[string]bool{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, NewAWS(func(c *aws.Config) { c.BaseEndpoint = aws.String(srv.URL) })
}

const observeRole = "arn:aws:iam::123456789012:role/afluem-observe"

func TestAssumeRoleWithAndWithoutExternalID(t *testing.T) {
	f, x := newFakeAccount(t)
	arn, err := x.AssumeRole(t.Context(), "us-east-1", observeRole, "afl-ext-1")
	if err != nil || arn != "arn:aws:sts::123456789012:assumed-role/afluem-observe/afluem-check" {
		t.Fatalf("with the external ID: %q %v", arn, err)
	}
	_, err = x.AssumeRole(t.Context(), "us-east-1", observeRole, "")
	if err == nil || !IsAccessDenied(err) || ErrorCode(err) != "AccessDenied" {
		t.Fatalf("without the external ID: %v", err)
	}
	caller, err := x.CallerIdentity(t.Context(), "")
	if err != nil || caller != "arn:aws:sts::111122223333:assumed-role/afluem/i-0abc" {
		t.Errorf("caller %q %v", caller, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.assumes) != 2 || f.assumes[0].Get("ExternalId") != "afl-ext-1" || f.assumes[1].Has("ExternalId") ||
		f.assumes[0].Get("RoleSessionName") != CheckRoleSessionName {
		t.Errorf("AssumeRole forms %v", f.assumes)
	}
}

func TestReaderReadsTheAccount(t *testing.T) {
	f, x := newFakeAccount(t)
	r, err := x.Reader(t.Context(), Access{Region: "us-east-1", RoleARN: observeRole, ExternalID: "afl-ext-1"}, "eu-west-1")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	acct, err := r.Account(ctx)
	if err != nil || acct != (Account{Production: true, SendingEnabled: true, EnforcementStatus: "probation", SentLast24Hours: 1200, Max24HourSend: 50000, MaxSendRate: 14}) {
		t.Errorf("account %+v %v", acct, err)
	}
	ids, err := r.Identities(ctx)
	want := []Identity{{Name: "example.net", Kind: "domain", Status: "verified"}, {Name: "ops@example.net", Kind: "email_address", Status: "failed"}, {Name: "new.example.net", Kind: "domain", Status: "pending"}}
	if err != nil || !slices.Equal(ids, want) {
		t.Errorf("identities %+v %v", ids, err)
	}
	if set, err := r.IdentityConfigurationSet(ctx, "example.net"); err != nil || set != "prod" {
		t.Errorf("default set %q %v", set, err)
	}
	if sets, err := r.ConfigurationSets(ctx); err != nil || !slices.Equal(sets, []string{"prod", "staging"}) {
		t.Errorf("sets %v %v", sets, err)
	}
	ds, err := r.EventDestinations(ctx, "prod")
	if err != nil || len(ds) != 3 {
		t.Fatalf("destinations %+v %v", ds, err)
	}
	if ds[0].Label() != "SNS ses-events" || !slices.Equal(ds[0].EventTypes, []string{"SEND", "BOUNCE"}) || ds[1].Label() != "EventBridge default" || ds[2].Label() != "CloudWatch" {
		t.Errorf("destinations %+v", ds)
	}
	if _, err := r.EventDestinations(ctx, "missing"); !IsNotFound(err) {
		t.Errorf("a missing set: %v", err)
	}
	if n, err := r.QueueDepth(ctx, queueURL); err != nil || n != 7 {
		t.Errorf("queue depth %d %v", n, err)
	}

	f.mu.Lock()
	f.denyPaths["/v2/email/account"] = true
	f.mu.Unlock()
	if _, err := r.Account(ctx); !IsAccessDenied(err) || IsNotFound(err) {
		t.Errorf("a denied GetAccount: %v", err)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	for _, auth := range f.auth {
		if !strings.Contains(auth, "Credential=ASIAASSUMEDEXAMPLE/") || !strings.Contains(auth, "/eu-west-1/") {
			t.Errorf("signed with %q, want the assumed role in eu-west-1", auth)
		}
	}
	reads := []string{"GET /v2/email/account", "POST /v2/email/list-identities", "GET /v2/email/identities/example.net",
		"POST /v2/email/list-configuration-sets", "GET /v2/email/configuration-sets/prod/event-destinations",
		"GET /v2/email/configuration-sets/missing/event-destinations"}
	for _, p := range f.paths {
		if !slices.Contains(reads, p) {
			t.Errorf("a call outside the read operations: %s", p)
		}
	}
	if len(f.assumes) != 1 {
		t.Errorf("assumed the role %d times, want once for every call", len(f.assumes))
	}
}

func TestReaderSharesCredentialsAcrossRegions(t *testing.T) {
	f, x := newFakeAccount(t)
	a := Access{Region: "us-east-1", RoleARN: observeRole, ExternalID: "afl-ext-1"}
	for _, region := range []string{"us-east-1", "eu-west-1", "ap-southeast-2"} {
		r, err := x.Reader(t.Context(), a, region)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Account(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.assumes) != 1 {
		t.Errorf("assumed the role %d times across regions, want 1", len(f.assumes))
	}
	if _, err := x.Reader(t.Context(), a, ""); err == nil {
		t.Error("a reader without a region")
	}
}
