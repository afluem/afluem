package arf_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/afluem/afluem/internal/arf"
	"github.com/afluem/afluem/internal/arf/arftest"
)

func parse(t *testing.T, s string) (*arf.Report, error) {
	t.Helper()
	return arf.Parse(strings.NewReader(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")))
}

func TestParse(t *testing.T) {
	r, err := parse(t, arftest.Report("Abuse", "b+1@bounce.example.com", "ana@example.org", "b+2@bounce.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	if r.FeedbackType != "abuse" || r.UserAgent != "Yahoo!-Mail-Feedback/2.0" || r.OriginalMailFrom != "b+1@bounce.example.com" ||
		r.OriginalRcptTo != "ana@example.org" || r.SourceIP != "198.51.100.20" || r.Original.Get("Message-ID") != "<x@example.com>" {
		t.Fatalf("report %+v", r)
	}
	if got := r.ReturnPath(); got != "b+1@bounce.example.com" {
		t.Errorf("Original-Mail-From first: %q", got)
	}

	r, err = parse(t, arftest.Report("abuse", "", "", "b+2@bounce.example.com"))
	if err != nil || r.ReturnPath() != "b+2@bounce.example.com" || r.OriginalRcptTo != "" {
		t.Fatalf("the reported message's Return-Path: %+v %v", r, err)
	}
	r, err = parse(t, arftest.Report("abuse", "", "", ""))
	if err != nil || r.ReturnPath() != "" {
		t.Fatalf("no return path: %+v %v", r, err)
	}

	headers := strings.Replace(arftest.Report("abuse", "", "", "b+3@bounce.example.com"), "Content-Type: message/rfc822", "Content-Type: text/rfc822-headers", 1)
	if r, err = parse(t, headers); err != nil || r.ReturnPath() != "b+3@bounce.example.com" {
		t.Fatalf("text/rfc822-headers: %+v %v", r, err)
	}
}

func TestParseRefuses(t *testing.T) {
	report := arftest.Report("abuse", "", "", "")
	for name, s := range map[string]string{
		"plain message":         "From: a@example.org\nSubject: Hi\n\nHello.\n",
		"delivery status":       strings.Replace(report, "report-type=feedback-report", "report-type=delivery-status", 1),
		"no fields part":        strings.Replace(report, "Content-Type: message/feedback-report", "Content-Type: text/plain", 1),
		"no feedback type":      strings.Replace(report, "Feedback-Type: abuse\n", "", 1),
		"not multipart":         strings.Replace(report, "multipart/report", "text/plain", 1),
		"fields after 16 parts": strings.Replace(report, "--F\nContent-Type: message/feedback-report", strings.Repeat("--F\nContent-Type: text/plain\n\nfiller\n\n", 16)+"--F\nContent-Type: message/feedback-report", 1),
	} {
		if _, err := parse(t, s); !errors.Is(err, arf.ErrNotReport) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParseReadsSixteenParts(t *testing.T) {
	report := arftest.Report("abuse", "", "", "")
	s := strings.Replace(report, "--F\nContent-Type: message/feedback-report", strings.Repeat("--F\nContent-Type: text/plain\n\nfiller\n\n", 14)+"--F\nContent-Type: message/feedback-report", 1)
	if _, err := parse(t, s); err != nil {
		t.Fatal(err)
	}
}
