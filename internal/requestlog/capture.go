package requestlog

import (
	"bytes"
	"io"
	"net/http"

	"github.com/afluem/afluem/internal/clientip"
	"github.com/afluem/afluem/internal/statuswriter"
)

// Capture records each request next answers with source, unless a handler
// calls Skip on its note. A nil recorder serves next unchanged.
func Capture(rec *Recorder, source string, next http.Handler) http.Handler {
	if rec == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := rec.now()
		note := &Note{}
		in := &capped{limit: rec.Limit()}
		if r.Body != nil {
			r.Body = &teeBody{ReadCloser: r.Body, buf: in}
		}
		body := &capped{limit: rec.Limit()}
		out := &statuswriter.Writer{ResponseWriter: w, Tee: body}
		next.ServeHTTP(out, r.WithContext(WithNote(r.Context(), note)))
		e := Entry{
			At:              start,
			Source:          source,
			Method:          r.Method,
			Path:            r.URL.Path,
			Status:          out.Status(),
			Duration:        rec.now().Sub(start),
			IP:              clientip.Host(r.RemoteAddr),
			UserAgent:       clean(r.UserAgent()),
			Query:           Query(r.URL.RawQuery),
			RequestHeaders:  Headers(r.Header),
			RequestBody:     RequestBody(in.buf.String()),
			RequestCut:      in.cut,
			ResponseBody:    ResponseBody(body.buf.String()),
			ResponseCut:     body.cut,
			ResponseHeaders: Headers(w.Header()),
		}
		if note.sends() && !rec.SendBodies {
			e.RequestBody, e.RequestCut = "", e.RequestBody != "" || e.RequestCut
		}
		if !note.apply(&e) {
			return
		}
		e.ID = NewID(e.At)
		rec.Record(e)
	})
}

// capped keeps the first limit bytes written to it and whether more came.
type capped struct {
	buf   bytes.Buffer
	cut   bool
	limit int
}

func (c *capped) Write(p []byte) (int, error) {
	room := c.limit - c.buf.Len()
	if len(p) > room {
		c.cut = true
		p = p[:max(room, 0)]
	}
	c.buf.Write(p)
	return len(p), nil
}

type teeBody struct {
	io.ReadCloser
	buf *capped
}

func (t *teeBody) Read(p []byte) (int, error) {
	n, err := t.ReadCloser.Read(p)
	if n > 0 {
		_, _ = t.buf.Write(p[:n])
	}
	return n, err
}
