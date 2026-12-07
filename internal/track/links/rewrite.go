package links

import (
	"bytes"
	"html"
	"strings"

	"github.com/google/uuid"
	xhtml "golang.org/x/net/html"
)

// OptOut is the attribute that keeps a link out of click tracking:
// <a href="..." data-afluem-track="false">.
const OptOut = "data-afluem-track"

// Set rewrites the HTML of one recipient's message: the http and https
// links through the tracking host when Clicks is on, and the open pixel
// before </body> when Opens is on.
type Set struct {
	Keys *Keys
	// Host is the tracking host, <subdomain>.<domain>.
	Host    string
	QueueID uuid.UUID
	Opens   bool
	Clicks  bool
	// Unsubscribe lists the addresses of the message's List-Unsubscribe
	// header, which stay as they are.
	Unsubscribe []string
}

// OpenURL is the address of the message's open pixel.
func (l Set) OpenURL() string {
	return "https://" + l.Host + "/o/" + l.Keys.OpenToken(l.QueueID)
}

// ClickURL is the tracked address of the link at position link.
func (l Set) ClickURL(link int, target string) string {
	return "https://" + l.Host + "/c/" + l.Keys.ClickToken(Click{QueueID: l.QueueID, Link: link, URL: target})
}

// Pixel is the image tag of the open pixel.
func (l Set) Pixel() string {
	return `<img src="` + html.EscapeString(l.OpenURL()) + `" width="1" height="1" alt="" style="display:block;width:1px;height:1px;border:0;margin:0;padding:0">`
}

// skip reports whether a link stays as it is: not http or https (mailto:,
// tel:, an anchor, a relative or templated address), too long, marked
// with OptOut, or an unsubscribe link, which a scanner must not follow and
// a person expects to work without the tracking host.
func (l Set) skip(href string, attrs []xhtml.Attribute) bool {
	for _, a := range attrs {
		if a.Key == OptOut && strings.EqualFold(strings.TrimSpace(a.Val), "false") {
			return true
		}
	}
	if !Trackable(href) || strings.Contains(strings.ToLower(href), "unsubscribe") {
		return true
	}
	for _, u := range l.Unsubscribe {
		if href == u {
			return true
		}
	}
	return false
}

// HTML returns src with the links and the pixel rewritten; every other
// byte stays as it was. Set count from 0 in the order of their <a href>
// tags, whether tracked or not.
func (l Set) HTML(src []byte) []byte {
	z := xhtml.NewTokenizer(bytes.NewReader(src))
	var out bytes.Buffer
	out.Grow(len(src) + 1024)
	link := 0
	pixel := l.Opens
	lastBody := -1
	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			break
		}
		raw := z.Raw()
		if tt == xhtml.EndTagToken {
			if name, _ := z.TagName(); string(name) == "body" {
				lastBody = out.Len()
			}
			out.Write(raw)
			continue
		}
		if (tt != xhtml.StartTagToken && tt != xhtml.SelfClosingTagToken) || !isAnchor(raw) {
			out.Write(raw)
			continue
		}
		kept := append([]byte(nil), raw...)
		t := z.Token()
		i := hrefIndex(t.Attr)
		if i < 0 {
			out.Write(kept)
			continue
		}
		position := link
		link++
		href := strings.TrimSpace(t.Attr[i].Val)
		if !l.Clicks || l.skip(href, t.Attr) {
			out.Write(kept)
			continue
		}
		t.Attr[i].Val = l.ClickURL(position, href)
		out.WriteString(t.String())
	}
	if !pixel {
		return out.Bytes()
	}
	b := out.Bytes()
	if lastBody < 0 {
		return append(b, l.Pixel()...)
	}
	return append(b[:lastBody], append([]byte(l.Pixel()), b[lastBody:]...)...)
}

func isAnchor(raw []byte) bool {
	if len(raw) < 3 || raw[0] != '<' || (raw[1] != 'a' && raw[1] != 'A') {
		return false
	}
	c := raw[2]
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '>' || c == '/'
}

func hrefIndex(attrs []xhtml.Attribute) int {
	for i, a := range attrs {
		if a.Namespace == "" && a.Key == "href" {
			return i
		}
	}
	return -1
}
