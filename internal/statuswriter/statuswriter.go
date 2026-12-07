// Package statuswriter keeps the status code of an HTTP response, for the
// handlers that act on it after the response is written: metrics, the
// request log and the per-client limits.
package statuswriter

import (
	"io"
	"net/http"
)

// Writer passes a response through and keeps its status code.
type Writer struct {
	http.ResponseWriter
	// Tee, when set, gets a copy of the body.
	Tee  io.Writer
	code int
}

// Status is the status code written, 200 when the handler wrote none.
func (w *Writer) Status() int {
	if w.code == 0 {
		return http.StatusOK
	}
	return w.code
}

// WriteHeader keeps the first code written.
func (w *Writer) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *Writer) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	if w.Tee != nil {
		_, _ = w.Tee.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach Flush and deadlines.
func (w *Writer) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Flush passes a flush through, for a streamed response.
func (w *Writer) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
