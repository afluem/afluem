// Package arftest builds feedback reports for tests.
package arftest

// Report is a feedback report in the shape Yahoo and Microsoft send:
// a text part, the feedback-report fields and the reported message with
// returnPath as its Return-Path. An empty mailFrom omits
// Original-Mail-From, and an empty returnPath omits the Return-Path.
func Report(feedbackType, mailFrom, rcptTo, returnPath string) string {
	fields := "Feedback-Type: " + feedbackType + "\nUser-Agent: Yahoo!-Mail-Feedback/2.0\nVersion: 1\n"
	if mailFrom != "" {
		fields += "Original-Mail-From: <" + mailFrom + ">\n"
	}
	if rcptTo != "" {
		fields += "Original-Rcpt-To: " + rcptTo + "\n"
	}
	fields += "Source-IP: 198.51.100.20\nReported-Domain: example.com\n"
	original := ""
	if returnPath != "" {
		original += "Return-Path: <" + returnPath + ">\n"
	}
	original += "From: billing@example.com\nTo: redacted@example.org\nSubject: Invoice\nMessage-ID: <x@example.com>\n\nHi.\n"
	return `From: feedback@arf.mail.yahoo.com
To: fbl@mail.example.com
Subject: FW: Invoice
MIME-Version: 1.0
Content-Type: multipart/report; report-type=feedback-report; boundary="F"

--F
Content-Type: text/plain

This is an email abuse report for an email message received from IP 198.51.100.20.

--F
Content-Type: message/feedback-report

` + fields + `
--F
Content-Type: message/rfc822

` + original + `
--F--
`
}
