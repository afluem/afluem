package requestlog

import (
	"bytes"
	"io"
	"net"
	"net/http"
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
		out := &writer{ResponseWriter: w, status: http.StatusOK, body: capped{limit: rec.Limit()}}
		next.ServeHTTP(out, r.WithContext(WithNote(r.Context(), note)))
		e := Entry{
			At:             start,
			Source:         source,
			Method:         r.Method,
			Path:           r.URL.Path,
			Status:         out.status,
			Duration:       rec.now().Sub(start),
			IP:             host(r.RemoteAddr),
			UserAgent:      clean(r.UserAgent()),
			Query:          Query(r.URL.RawQuery),
			RequestHeaders: Headers(r.Header),
			RequestBody:    RequestBody(in.buf.String()),
			RequestCut:     in.cut,
			ResponseBody:   ResponseBody(out.body.buf.String()),
			ResponseCut:    out.body.cut,
		}
		if out.header != nil {
			e.ResponseHeaders = Headers(out.header)
		} else {
			e.ResponseHeaders = Headers(w.Header())
		}
		if !note.apply(&e) {
			return
		}
		e.ID = NewID(e.At)
		rec.Record(e)
	})
}

func host(addr string) string {
	h, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return h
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

type writer struct {
	http.ResponseWriter
	status int
	header http.Header
	wrote  bool
	body   capped
}

func (w *writer) WriteHeader(code int) {
	if !w.wrote {
		w.wrote = true
		w.status = code
		w.header = w.ResponseWriter.Header().Clone()
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *writer) Write(p []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	_, _ = w.body.Write(p)
	return w.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach Flush and deadlines.
func (w *writer) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Flush passes a flush through, for a streamed response.
func (w *writer) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
