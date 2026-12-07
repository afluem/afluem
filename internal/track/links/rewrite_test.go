package links_test

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/url"
	"strings"
	"testing"

	"github.com/afluem/afluem/internal/track/links"
)

func set(t *testing.T) links.Set {
	return links.Set{Keys: keys(t, 1), Host: "click.example.com", QueueID: queueID, Opens: true, Clicks: true,
		Unsubscribe: []string{"https://example.com/u/123"}}
}

func clickOf(t *testing.T, l links.Set, href string) links.Click {
	t.Helper()
	u, err := url.Parse(href)
	if err != nil || u.Host != "click.example.com" || !strings.HasPrefix(u.Path, "/c/") {
		t.Fatalf("not a tracked link: %s", href)
	}
	c, err := l.Keys.ParseClick(strings.TrimPrefix(u.Path, "/c/"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestHTMLRewritesLinksAndAddsThePixel(t *testing.T) {
	l := set(t)
	src := `<html><head><style>a{color:red}</style></head><BODY>
<p>Hi &amp; welcome</p>
<A HREF="https://example.com/pricing?a=1&amp;b=2" class=cta>Pricing</A>
<a href="mailto:ana@example.com">Mail</a>
<a href="#top">Top</a>
<a href="https://example.com/u/123">Leave</a>
<a href="https://example.com/unsubscribe?u=1">Unsubscribe</a>
<a href="https://example.com/private" data-afluem-track="false">Private</a>
<a name="anchor">No href</a>
<a href=" http://example.org/x ">Spaces</a>
</BODY></html>`
	out := string(l.HTML([]byte(src)))

	for _, kept := range []string{`<style>a{color:red}</style>`, `<p>Hi &amp; welcome</p>`, `<a href="mailto:ana@example.com">`, `<a href="#top">`,
		`<a href="https://example.com/u/123">`, `<a href="https://example.com/unsubscribe?u=1">`, `data-afluem-track="false">Private`, `<a name="anchor">`} {
		if !strings.Contains(out, kept) {
			t.Errorf("changed: %s\n%s", kept, out)
		}
	}
	if strings.Contains(out, "https://example.com/pricing") || strings.Contains(out, "http://example.org/x") {
		t.Fatalf("a link stayed untracked:\n%s", out)
	}
	var hrefs []string
	for _, part := range strings.Split(out, `href="https://click.example.com/c/`)[1:] {
		tok, _, _ := strings.Cut(part, `"`)
		hrefs = append(hrefs, "https://click.example.com/c/"+tok)
	}
	if len(hrefs) != 2 {
		t.Fatalf("tracked %d links, want 2:\n%s", len(hrefs), out)
	}
	if c := clickOf(t, l, hrefs[0]); c.URL != "https://example.com/pricing?a=1&b=2" || c.Link != 0 || c.QueueID != queueID {
		t.Errorf("first link %+v", c)
	}
	if c := clickOf(t, l, hrefs[1]); c.URL != "http://example.org/x" || c.Link != 6 {
		t.Errorf("last link %+v", c)
	}
	if !strings.Contains(out, `class="cta"`) {
		t.Errorf("the attributes of a tracked link were lost:\n%s", out)
	}
	pixel := strings.Index(out, `<img src="https://click.example.com/o/`)
	if pixel < 0 || pixel > strings.Index(out, "</BODY>") || strings.Count(out, "/o/") != 1 {
		t.Fatalf("the pixel is not before </body>:\n%s", out)
	}
}

func TestHTMLWithoutBodyOrWithTrackingOff(t *testing.T) {
	l := set(t)
	out := string(l.HTML([]byte(`<p><a href="https://example.com">x</a></p>`)))
	if !strings.HasSuffix(out, `margin:0;padding:0">`) || !strings.Contains(out, "click.example.com/c/") {
		t.Fatalf("a fragment: %s", out)
	}
	l.Opens = false
	out = string(l.HTML([]byte(`<body><a href="https://example.com">x</a></body>`)))
	if strings.Contains(out, "/o/") || !strings.Contains(out, "/c/") {
		t.Fatalf("opens off: %s", out)
	}
	l.Opens, l.Clicks = true, false
	src := `<body><a href="https://example.com">x</a></body>`
	out = string(l.HTML([]byte(src)))
	if !strings.Contains(out, `<a href="https://example.com">x</a>`) || !strings.Contains(out, "/o/") {
		t.Fatalf("clicks off: %s", out)
	}
}

const alternative = "From: news@example.com\r\n" +
	"To: ana@example.org\r\n" +
	"Subject: Hi\r\n" +
	"List-Unsubscribe: <mailto:u@example.com>, <https://example.com/u/123>\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: multipart/alternative; boundary=\"b1\"\r\n" +
	"\r\n" +
	"preamble\r\n" +
	"--b1\r\n" +
	"Content-Type: text/plain; charset=utf-8\r\n" +
	"Content-Transfer-Encoding: quoted-printable\r\n" +
	"\r\n" +
	"See https://example.com/pricing =E2=80=94 Ana\r\n" +
	"--b1\r\n" +
	"Content-Type: text/html; charset=utf-8\r\n" +
	"Content-Transfer-Encoding: quoted-printable\r\n" +
	"\r\n" +
	"<html><body><p>Ol=C3=A1</p><a href=3D\"https://example.com/pricing\">Pricing</a><a href=3D\"https://ex=\r\n" +
	"ample.com/u/123\">Leave</a></body></html>\r\n" +
	"--b1--\r\n" +
	"epilogue\r\n"

func htmlPart(t *testing.T, raw []byte) (string, string) {
	t.Helper()
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	_, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	r := multipart.NewReader(m.Body, params["boundary"])
	var text, html string
	for {
		p, err := r.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		var body io.Reader = p
		switch strings.ToLower(p.Header.Get("Content-Transfer-Encoding")) {
		case "quoted-printable":
			body = quotedprintable.NewReader(p)
		}
		b, err := io.ReadAll(body)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(p.Header.Get("Content-Type"), "text/html") {
			html = string(b)
		} else {
			text = string(b)
		}
	}
	return text, html
}

func TestRewriteChangesOnlyTheHTMLPart(t *testing.T) {
	l := set(t)
	l.Unsubscribe = links.UnsubscribeURLs([]byte(alternative))
	if len(l.Unsubscribe) != 1 || l.Unsubscribe[0] != "https://example.com/u/123" {
		t.Fatalf("unsubscribe %v", l.Unsubscribe)
	}
	out, changed, err := links.Rewrite([]byte(alternative), l.HTML)
	if err != nil || !changed {
		t.Fatalf("rewrite: %v %v", changed, err)
	}
	s := string(out)
	head, _, _ := strings.Cut(alternative, "--b1\r\nContent-Type: text/html")
	if !strings.HasPrefix(s, head) {
		t.Fatalf("the header, preamble or plain part changed:\n%s", s)
	}
	if !strings.HasSuffix(s, "--b1--\r\nepilogue\r\n") {
		t.Fatalf("the epilogue changed:\n%s", s)
	}
	for _, line := range strings.Split(s, "\r\n") {
		if len(line) > 78 {
			t.Fatalf("a line of %d bytes", len(line))
		}
	}
	text, html := htmlPart(t, out)
	if text != "See https://example.com/pricing \u2014 Ana" {
		t.Errorf("text %q", text)
	}
	if !strings.Contains(html, "<p>Ol\u00e1</p>") || !strings.Contains(html, `href="https://example.com/u/123"`) ||
		strings.Contains(html, `href="https://example.com/pricing"`) || !strings.Contains(html, "click.example.com/o/") {
		t.Errorf("html %s", html)
	}
}

func TestRewriteKeepsBase64AndLFMessages(t *testing.T) {
	l := set(t)
	raw := "From: news@example.com\nContent-Type: text/html; charset=utf-8\nContent-Transfer-Encoding: base64\n\n" +
		"PGEgaHJlZj0iaHR0cHM6Ly9leGFtcGxlLmNvbS8iPng8L2E+\n"
	out, changed, err := links.Rewrite([]byte(raw), l.HTML)
	if err != nil || !changed {
		t.Fatalf("rewrite: %v %v", changed, err)
	}
	m, err := mail.ReadMessage(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if m.Header.Get("Content-Transfer-Encoding") != "base64" || bytes.Contains(out, []byte("\r\n")) {
		t.Fatalf("encoding or line ends changed:\n%s", out)
	}
	if !strings.Contains(string(out), "\n\n") {
		t.Fatalf("no blank line:\n%s", out)
	}
}

func TestRewriteLeavesWhatHasNoHTML(t *testing.T) {
	l := set(t)
	for name, raw := range map[string]string{
		"plain":      "From: a@example.com\r\nContent-Type: text/plain\r\n\r\n<a href=\"https://example.com\">x</a>\r\n",
		"no header":  "no blank line",
		"attachment": "From: a@example.com\r\nContent-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain\r\n\r\nhi\r\n--x\r\nContent-Type: text/html\r\nContent-Disposition: attachment; filename=a.html\r\n\r\n<a href=\"https://example.com\">x</a>\r\n--x--\r\n",
		"utf-16":     "From: a@example.com\r\nContent-Type: text/html; charset=utf-16\r\n\r\nxx\r\n",
	} {
		out, changed, err := links.Rewrite([]byte(raw), l.HTML)
		if err != nil || changed || string(out) != raw {
			t.Errorf("%s: changed %v, err %v", name, changed, err)
		}
	}
}

func TestRewriteNestedParts(t *testing.T) {
	l := set(t)
	raw := "From: a@example.com\r\nContent-Type: multipart/mixed; boundary=outer\r\n\r\n" +
		"--outer\r\nContent-Type: multipart/alternative; boundary=inner\r\n\r\n" +
		"--inner\r\nContent-Type: text/plain\r\n\r\nhi\r\n" +
		"--inner\r\nContent-Type: text/html\r\nContent-Transfer-Encoding: 7bit\r\n\r\n<a href=\"https://example.com/a\">a</a>\r\n" +
		"--inner--\r\n" +
		"--outer\r\nContent-Type: application/pdf\r\nContent-Transfer-Encoding: base64\r\n\r\nJVBERi0=\r\n" +
		"--outer--\r\n"
	out, changed, err := links.Rewrite([]byte(raw), l.HTML)
	if err != nil || !changed {
		t.Fatalf("rewrite: %v %v", changed, err)
	}
	s := string(out)
	if strings.Count(s, "Content-Transfer-Encoding: quoted-printable") != 1 || strings.Contains(s, "7bit") || !strings.Contains(s, "JVBERi0=\r\n--outer--\r\n") {
		t.Fatalf("nested:\n%s", s)
	}
	if !strings.Contains(s, "click.example.com/c/") {
		t.Fatalf("the nested link stayed:\n%s", s)
	}
}
