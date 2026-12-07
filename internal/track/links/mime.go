package links

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/textproto"
	"strings"
)

// maxDepth is how deep Rewrite follows nested multipart bodies.
const maxDepth = 8

// errNoHTML means a message has no HTML part to rewrite.
var errNoHTML = errors.New("links: no HTML part")

// Rewrite passes each text/html part of the RFC 5322 message raw through
// f, decoding and encoding its transfer encoding, and keeps every other
// byte. A rewritten part is written in base64 when it came so, else in
// quoted-printable, since a longer link could pass the 998-byte line
// limit of 7bit and 8bit. It reports false when there is no HTML part,
// and leaves attachments, message/rfc822 parts and charsets that are not
// ASCII-compatible (UTF-16, UTF-32) as they are.
func Rewrite(raw []byte, f func([]byte) []byte) ([]byte, bool, error) {
	out, err := rewriteEntity(raw, f, 0)
	if errors.Is(err, errNoHTML) {
		return raw, false, nil
	}
	if err != nil {
		return raw, false, err
	}
	return out, true, nil
}

// UnsubscribeURLs returns the http and https addresses of the message's
// List-Unsubscribe header.
func UnsubscribeURLs(raw []byte) []string {
	head, _, _ := splitEntity(raw)
	h, err := readHeader(head)
	if err != nil {
		return nil
	}
	var out []string
	for _, part := range strings.Split(h.Get("List-Unsubscribe"), ",") {
		u := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(part), "<"), ">")
		if strings.HasPrefix(strings.ToLower(u), "http") {
			out = append(out, u)
		}
	}
	return out
}

// splitEntity splits an entity into its header, with the line ending
// that ends the last field, the blank line, and the body.
func splitEntity(raw []byte) (head, blank, body []byte) {
	if i := bytes.Index(raw, []byte("\r\n\r\n")); i >= 0 && (!bytes.Contains(raw, []byte("\n\n")) || bytes.Index(raw, []byte("\n\n")) > i) {
		return raw[:i+2], raw[i+2 : i+4], raw[i+4:]
	}
	if i := bytes.Index(raw, []byte("\n\n")); i >= 0 {
		return raw[:i+1], raw[i+1 : i+2], raw[i+2:]
	}
	return raw, nil, nil
}

func readHeader(head []byte) (textproto.MIMEHeader, error) {
	r := textproto.NewReader(bufio.NewReader(io.MultiReader(bytes.NewReader(head), strings.NewReader("\r\n"))))
	h, err := r.ReadMIMEHeader()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return h, nil
}

func rewriteEntity(raw []byte, f func([]byte) []byte, depth int) ([]byte, error) {
	head, blank, body := splitEntity(raw)
	if blank == nil {
		return nil, errNoHTML
	}
	h, err := readHeader(head)
	if err != nil {
		return nil, errNoHTML
	}
	ctype := h.Get("Content-Type")
	if ctype == "" {
		ctype = "text/plain"
	}
	media, params, err := mime.ParseMediaType(ctype)
	if err != nil {
		return nil, errNoHTML
	}
	if disp, _, _ := mime.ParseMediaType(h.Get("Content-Disposition")); disp == "attachment" {
		return nil, errNoHTML
	}
	switch {
	case strings.HasPrefix(media, "multipart/") && params["boundary"] != "" && depth < maxDepth:
		parts, err := rewriteMultipart(body, params["boundary"], f, depth)
		if err != nil {
			return nil, err
		}
		return concat(head, blank, parts), nil
	case media == "text/html" && asciiCompatible(params["charset"]):
		return rewriteHTML(head, blank, body, h, f)
	}
	return nil, errNoHTML
}

func asciiCompatible(charset string) bool {
	c := strings.ToLower(charset)
	return !strings.HasPrefix(c, "utf-16") && !strings.HasPrefix(c, "utf-32") && !strings.HasPrefix(c, "ucs-")
}

func concat(parts ...[]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// rewriteMultipart rewrites each part between the delimiter lines of
// boundary and keeps the preamble, the delimiters and the epilogue.
func rewriteMultipart(body []byte, boundary string, f func([]byte) []byte, depth int) ([]byte, error) {
	delim := []byte("--" + boundary)
	var out bytes.Buffer
	out.Grow(len(body) + 4096)
	changed := false
	part := func(p []byte) error {
		eol := lineEnding(p)
		next, err := rewriteEntity(p[:len(p)-len(eol)], f, depth+1)
		switch {
		case err == nil:
			out.Write(next)
			out.Write(eol)
			changed = true
		case errors.Is(err, errNoHTML):
			out.Write(p)
		default:
			return err
		}
		return nil
	}
	start := -1
	for offset := 0; offset < len(body); {
		line := body[offset:]
		if end := bytes.IndexByte(line, '\n'); end >= 0 {
			line = line[:end+1]
		}
		trimmed := bytes.TrimRight(line, "\r\n \t")
		if bytes.HasPrefix(trimmed, delim) && (len(trimmed) == len(delim) || string(trimmed[len(delim):]) == "--") {
			if start < 0 {
				out.Write(body[:offset])
			} else if err := part(body[start:offset]); err != nil {
				return nil, err
			}
			out.Write(line)
			start = offset + len(line)
			if len(trimmed) > len(delim) {
				out.Write(body[start:])
				start = len(body)
				break
			}
		}
		offset += len(line)
	}
	if start < 0 {
		return nil, errNoHTML
	}
	if start < len(body) {
		if err := part(body[start:]); err != nil {
			return nil, err
		}
	}
	if !changed {
		return nil, errNoHTML
	}
	return out.Bytes(), nil
}

func lineEnding(part []byte) []byte {
	switch {
	case bytes.HasSuffix(part, []byte("\r\n")):
		return part[len(part)-2:]
	case bytes.HasSuffix(part, []byte("\n")):
		return part[len(part)-1:]
	}
	return nil
}

func rewriteHTML(head, blank, body []byte, h textproto.MIMEHeader, f func([]byte) []byte) ([]byte, error) {
	eol := "\r\n"
	if !bytes.HasSuffix(head, []byte("\r\n")) {
		eol = "\n"
	}
	cte := strings.ToLower(strings.TrimSpace(h.Get("Content-Transfer-Encoding")))
	var decoded []byte
	var err error
	switch cte {
	case "base64":
		decoded, err = io.ReadAll(base64.NewDecoder(base64.StdEncoding, bytes.NewReader(stripSpace(body))))
	case "quoted-printable":
		decoded, err = io.ReadAll(quotedprintable.NewReader(bytes.NewReader(body)))
	default:
		decoded = body
	}
	if err != nil {
		return nil, errNoHTML
	}
	html := f(decoded)
	var enc bytes.Buffer
	newCTE := "quoted-printable"
	if cte == "base64" {
		newCTE = "base64"
		s := base64.StdEncoding.EncodeToString(html)
		for len(s) > 76 {
			enc.WriteString(s[:76] + eol)
			s = s[76:]
		}
		enc.WriteString(s + eol)
	} else {
		w := quotedprintable.NewWriter(&enc)
		if _, err := w.Write(html); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
		b := enc.Bytes()
		if eol == "\n" {
			b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
		}
		enc.Reset()
		enc.Write(b)
		if !bytes.HasSuffix(b, []byte(eol)) {
			enc.WriteString(eol)
		}
	}
	return concat(setTransferEncoding(head, newCTE, eol), blank, enc.Bytes()), nil
}

func stripSpace(b []byte) []byte {
	return bytes.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, b)
}

// setTransferEncoding drops every Content-Transfer-Encoding field of head,
// folded lines included, and adds one with cte at its end.
func setTransferEncoding(head []byte, cte, eol string) []byte {
	var out bytes.Buffer
	drop := false
	for _, line := range bytes.SplitAfter(head, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if !drop {
				out.Write(line)
			}
			continue
		}
		name, _, _ := bytes.Cut(line, []byte(":"))
		drop = strings.EqualFold(strings.TrimSpace(string(name)), "Content-Transfer-Encoding")
		if !drop {
			out.Write(line)
		}
	}
	out.WriteString("Content-Transfer-Encoding: " + cte + eol)
	return out.Bytes()
}
