package e2e

import (
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testMetrics scrapes the metrics of a daemon on their own listener, with the API requests counted by route.
func testMetrics(t *testing.T) {
	metricsAddr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	d := startDaemon(t, t.TempDir(), "--metrics", "--metrics-listen", metricsAddr)

	// without keep-alive: a spare connection the client opens between requests holds up the daemon's shutdown for 5s
	c := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	get := func(url string) (int, string, error) {
		resp, err := c.Get(url) //nolint:noctx
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close() //nolint:errcheck
		body, err := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body), err
	}

	code, _, err := get(d.httpURL + "/api/v1/jobs")
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)
	code, _, err = get(d.httpURL + "/api/v1/unknown-route")
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, code)

	var body string
	require.Eventually(t, func() bool {
		code, body, err = get("http://" + metricsAddr + "/metrics")
		return err == nil && code == http.StatusOK
	}, 5*time.Second, 50*time.Millisecond, "metrics server did not answer")

	assert.Contains(t, body, "go_goroutines")
	assert.Contains(t, body, `yafe_http_requests_total{code="200",route="GET /api/v1/jobs"} 1`)
	assert.Contains(t, body, `yafe_http_request_duration_seconds_count{route="GET /api/v1/jobs"} 1`)
	// a request without a route counts without its path, so clients cannot create series
	assert.Contains(t, body, `yafe_http_requests_total{code="404",route=""} 1`)
	assert.NotContains(t, body, "unknown-route")

	_, apiBody, err := get(d.httpURL + "/metrics")
	require.NoError(t, err)
	assert.NotContains(t, apiBody, "go_goroutines", "the API listener must not serve the metrics")
}
