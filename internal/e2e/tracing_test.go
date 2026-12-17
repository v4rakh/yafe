package e2e

import (
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// testTracing runs a daemon which exports its traces to a collector, and follows a failing job from the request which
// enqueued it to its steps.
func testTracing(t *testing.T) {
	var mu sync.Mutex
	var spans []*tracepb.Span
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var req coltracepb.ExportTraceServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for _, rs := range req.GetResourceSpans() {
			for _, ss := range rs.GetScopeSpans() {
				spans = append(spans, ss.GetSpans()...)
			}
		}
	}))
	// a cleanup, so it runs after the daemon's, which exports the last spans when it stops
	t.Cleanup(collector.Close)

	dir := t.TempDir()
	d := startDaemonEnv(t, dir, []string{"OTEL_EXPORTER_OTLP_ENDPOINT=" + collector.URL, "OTEL_BSP_SCHEDULE_DELAY=50",
		"LOGGING_LEVEL=debug"})
	env := d.env()

	mustYafe(t, env, "flows", "add", "traced", writeFlow(t, dir, "traced",
		"runs-on: host\nsteps:\n  - kind: shell\n    name: ok\n    cmd: \"true\"\n  - kind: shell\n    cmd: exit 3\n"))
	job := waitForStatus(t, env, enqueue(t, env, "traced"), "done", "failed")
	require.Equal(t, "failed", job.Status)
	hasAttr := func(attrs []*commonpb.KeyValue, key, value string) bool {
		return slices.ContainsFunc(attrs, func(kv *commonpb.KeyValue) bool {
			return kv.GetKey() == key && kv.GetValue().GetStringValue() == value
		})
	}

	// the request which enqueued the job, the file accesses of both, and the job with its steps, by name and error
	want := []string{"POST /api/v1/jobs ", "jobs.Create ", "registry.Get ", "jobs.Move ", "step ", "job " + job.Error,
		"step " + job.Error}
	var traceID string
	var names []string
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		// as in a tracing backend, the job span with its job.id leads to the trace
		for _, span := range spans {
			if span.GetName() == "job" && hasAttr(span.GetAttributes(), "job.id", job.ID) {
				traceID = hex.EncodeToString(span.GetTraceId())
			}
		}
		names = names[:0]
		for _, span := range spans {
			if traceID != "" && hex.EncodeToString(span.GetTraceId()) == traceID {
				names = append(names, span.GetName()+" "+span.GetStatus().GetMessage())
			}
		}
		return !slices.ContainsFunc(want, func(name string) bool { return !slices.Contains(names, name) })
	}, 10*time.Second, 50*time.Millisecond, "spans of trace %s: %v", traceID, &names)
	mu.Lock()
	polled := slices.ContainsFunc(spans, func(span *tracepb.Span) bool { return span.GetName() == "jobs.Claim" })
	hasSpan := func(name, key, value string) bool {
		return slices.ContainsFunc(spans, func(span *tracepb.Span) bool {
			return span.GetName() == name && hasAttr(span.GetAttributes(), key, value)
		})
	}
	named := hasSpan("jobs.Move", "job.id", job.ID)
	routed := hasSpan("POST /api/v1/jobs", "http.route", "/api/v1/jobs")
	excepted := slices.ContainsFunc(spans, func(span *tracepb.Span) bool {
		return span.GetName() == "step" && slices.ContainsFunc(span.GetEvents(), func(event *tracepb.Span_Event) bool {
			return event.GetName() == "exception" && hasAttr(event.GetAttributes(), "exception.message", job.Error)
		})
	})
	mu.Unlock()
	assert.False(t, polled, "polling for jobs starts no traces")
	assert.True(t, named, "file accesses name what they operate on")
	assert.True(t, routed, "requests name their route")
	assert.True(t, excepted, "failed steps record their error as an exception event")

	out, err := os.ReadFile(d.logPath)
	require.NoError(t, err)
	for line := range strings.Lines(string(out)) {
		if strings.Contains(line, "Executing step") {
			assert.Contains(t, line, traceID, "debug lines of the job name its trace")
		}
	}
	assert.Contains(t, string(out), "Executing step")

	resp, err := http.Get(d.httpURL + "/api/v1/jobs/" + job.ID) //nolint:noctx
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, err)
	assert.NotContains(t, string(body), "traceparent", "only the worker needs the job's traceparent")
	assert.Regexp(t, `^00-[0-9a-f]{32}-[0-9a-f]{16}-0[01]$`, resp.Header.Get("traceresponse"))

	// the web interface asks for these on every page load
	for _, path := range []string{"/api/v1/profile", "/api/v1/auth/config"} {
		resp, err := http.Get(d.httpURL + path) //nolint:noctx
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Empty(t, resp.Header.Get("traceresponse"), "%s starts no trace", path)
	}
}
