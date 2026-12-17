package server

import (
	"context"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	requestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "yafe_http_requests_total",
		Help: "API requests by route and status code.",
	}, []string{"route", "code"})
	requestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "yafe_http_request_duration_seconds",
		Help:    "Duration of API requests by route.",
		Buckets: prometheus.DefBuckets,
	}, []string{"route"})
)

type routeKey struct{}

func routeFromContext(ctx context.Context) string {
	route, _ := ctx.Value(routeKey{}).(string)
	return route
}

// instrumentRequests counts the requests to the routes of mux. The route is the matched pattern, such as
// "GET /api/v1/jobs/{id}", or empty when none matches, so clients cannot create new series.
func instrumentRequests(mux *http.ServeMux, next http.Handler) http.Handler {
	route := promhttp.WithLabelFromCtx("route", routeFromContext)
	counted := promhttp.InstrumentHandlerDuration(requestDuration,
		promhttp.InstrumentHandlerCounter(requestsTotal, next, route), route)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		counted.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), routeKey{}, pattern)))
	})
}

// metricsHandler serves the metrics of the Go runtime, the process and the API under /metrics.
func metricsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.Handler())
	return mux
}
