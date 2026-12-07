package metrics

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/afluem/afluem/internal/statuswriter"
)

type routeKey struct{}

// SetRoute names the route of the request ctx belongs to, such as the API
// operation, in afluem_http_request_duration_seconds; without it the
// route is the pattern that matched, or other.
func SetRoute(ctx context.Context, name string) {
	if p, ok := ctx.Value(routeKey{}).(*string); ok {
		*p = name
	}
}

var methods = map[string]bool{
	http.MethodGet: true, http.MethodHead: true, http.MethodPost: true, http.MethodPut: true,
	http.MethodPatch: true, http.MethodDelete: true, http.MethodOptions: true,
}

// HTTP observes the duration, route, method and status of each request
// next serves.
func HTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		route := ""
		r = r.WithContext(context.WithValue(r.Context(), routeKey{}, &route))
		sw := &statuswriter.Writer{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if route == "" {
			route = r.Pattern
		}
		if route == "" {
			route = "other"
		}
		method := r.Method
		if !methods[method] {
			method = "other"
		}
		HTTPRequests.WithLabelValues(route, method, strconv.Itoa(sw.Status())).Observe(time.Since(start).Seconds())
	})
}
