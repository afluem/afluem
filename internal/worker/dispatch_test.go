package worker

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/afluem/afluem/internal/provider/ses"
	"github.com/afluem/afluem/internal/provider/smtp"
	"github.com/afluem/afluem/internal/store"
)

func TestTransportByProvider(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	password := filepath.Join(dir, "smtp-password")
	if err := os.WriteFile(password, []byte("secret-example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := func(v string) *string { return &v }
	port := int32(2525)

	tr, err := Transport(t.Context(), store.ProviderConnection{Provider: smtp.Name, SmtpHost: s("relay.example.com"), SmtpPort: &port, SmtpUsername: s("afluem"), SmtpPasswordFile: &password}, 2)
	if err != nil || tr.Name() != smtp.Name {
		t.Fatalf("smtp transport %v, %v", tr, err)
	}
	if _, err := Transport(t.Context(), store.ProviderConnection{Provider: smtp.Name, SmtpHost: s("relay.example.com"), SmtpUsername: s("afluem"), SmtpPasswordFile: s(filepath.Join(dir, "missing"))}, 2); err == nil {
		t.Error("built an SMTP transport without its password file")
	}
	tr, err = Transport(t.Context(), store.ProviderConnection{Provider: ses.Name, Region: s("us-east-1"), SesConfigurationSet: s("afluem-events")}, 2)
	if err != nil || tr.Name() != ses.Name {
		t.Fatalf("ses transport %v, %v", tr, err)
	}
	if _, err := Transport(t.Context(), store.ProviderConnection{Provider: "postmark"}, 2); err == nil {
		t.Error("built a transport for a provider that cannot send")
	}
}
