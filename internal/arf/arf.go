// Package arf reads the Abuse Reporting Format (RFC 5965) reports that
// mailbox providers send through their feedback loops when a recipient
// marks a message as spam.
package arf

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/textproto"
	"strings"
)

// MaxParts is the most MIME parts a report is read through.
const MaxParts = 16

// ErrNotReport is returned for a message that is not a feedback report.
var ErrNotReport = errors.New("arf: not a feedback report")

// Report is one feedback report.
type Report struct {
	// FeedbackType is the Feedback-Type field, lowercased, such as abuse.
	FeedbackType string
	// UserAgent is the software that generated the report.
	UserAgent string
	// OriginalMailFrom is the envelope sender of the reported message,
	// without angle brackets, or "" when the report omits it.
	OriginalMailFrom string
	// OriginalRcptTo is the recipient of the reported message, or "" when
	// the report omits or redacts it.
	OriginalRcptTo string
	// SourceIP is the address the reported message came from.
	SourceIP string
	// Original is the header of the reported message, when the report
	// includes it.
	Original mail.Header
}

// ReturnPath is the envelope sender of the reported message: the
// Original-Mail-From field, else the Return-Path of the reported message.
func (r Report) ReturnPath() string {
	if r.OriginalMailFrom != "" {
		return r.OriginalMailFrom
	}
	return bare(r.Original.Get("Return-Path"))
}

// Parse reads a multipart/report whose report-type is feedback-report.
func Parse(r io.Reader) (*Report, error) {
	msg, err := mail.ReadMessage(bufio.NewReader(r))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotReport, err)
	}
	media, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || media != "multipart/report" || !strings.EqualFold(params["report-type"], "feedback-report") || params["boundary"] == "" {
		return nil, ErrNotReport
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var rep *Report
	var original mail.Header
	for range MaxParts {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("arf: part: %w", err)
		}
		media, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		switch media {
		case "message/feedback-report":
			if rep, err = fields(p); err != nil {
				return nil, err
			}
		case "message/rfc822", "text/rfc822-headers":
			if original == nil {
				original = header(p)
			}
		}
	}
	if rep == nil {
		return nil, fmt.Errorf("%w: no message/feedback-report part", ErrNotReport)
	}
	rep.Original = original
	if rep.Original == nil {
		rep.Original = mail.Header{}
	}
	return rep, nil
}

func fields(r io.Reader) (*Report, error) {
	h, err := textproto.NewReader(bufio.NewReader(io.MultiReader(r, strings.NewReader("\r\n")))).ReadMIMEHeader()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("arf: feedback-report fields: %w", err)
	}
	rep := &Report{
		FeedbackType:     strings.ToLower(strings.TrimSpace(h.Get("Feedback-Type"))),
		UserAgent:        strings.TrimSpace(h.Get("User-Agent")),
		OriginalMailFrom: bare(h.Get("Original-Mail-From")),
		OriginalRcptTo:   bare(h.Get("Original-Rcpt-To")),
		SourceIP:         strings.TrimSpace(h.Get("Source-Ip")),
	}
	if rep.FeedbackType == "" {
		return nil, fmt.Errorf("%w: the feedback-report part has no Feedback-Type", ErrNotReport)
	}
	return rep, nil
}

func header(r io.Reader) mail.Header {
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, io.LimitReader(r, 1<<20)); err != nil {
		return nil
	}
	m, err := mail.ReadMessage(io.MultiReader(&buf, strings.NewReader("\r\n\r\n")))
	if err != nil {
		return nil
	}
	return m.Header
}

func bare(addr string) string {
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(addr), "<>"))
}
