# Monitoring

With `YAFE_METRICS_ENABLED=true`, `yafe serve` serves [Prometheus](https://prometheus.io) metrics under `/metrics` on a
listener of its own, `YAFE_METRICS_LISTEN`. It is not protected, so it listens on `127.0.0.1:9090` by default, and on
`:9090` in the container image. Keep the port off public networks: the chart adds it to the pod and the service, but the
ingress does not route to it.

Besides the metrics of the Go runtime and the process (`go_*`, `process_*`), there are the requests to the API:

| Metric                               | Labels          | Description                          |
| ------------------------------------ | --------------- | ------------------------------------ |
| `yafe_http_requests_total`           | `route`, `code` | API requests by status code          |
| `yafe_http_request_duration_seconds` | `route`         | Duration of API requests (histogram) |

`route` is the matched route, such as `GET /api/v1/jobs/{id}`, and empty for requests no route matches. There is a
[Grafana dashboard](./grafana/yafe.json) for these metrics: create a new dashboard and replace its JSON model with the
file's contents, which keeps the data source selectable.

```yaml
scrape_configs:
    - job_name: yafe
      static_configs:
          - targets: ["<address of yafe>:9090"]
```

## Tracing

`yafe serve` exports traces over OTLP/HTTP to any backend which takes OTLP, such as Jaeger, Grafana Tempo or an
OpenTelemetry Collector. Tracing is off unless `OTEL_EXPORTER_OTLP_ENDPOINT` or `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` is
set. The other [OpenTelemetry environment variables](https://opentelemetry.io/docs/languages/sdk-configuration/) apply
as well, e.g., `OTEL_SERVICE_NAME` (default `yafe`) or `OTEL_TRACES_SAMPLER`.
`OTEL_BSP_EXPORT_TIMEOUT` (default 30000 ms) limits each export, also of the last spans when `yafe serve` stops. Lower
it if an unreachable backend must not delay the stop, e.g., beyond the termination grace period of a pod.

```yaml
env:
    - name: OTEL_EXPORTER_OTLP_ENDPOINT
      value: http://jaeger-collector.observability:4318
```

A job's trace starts at the API request or schedule which enqueued it, and has a span for the tool downloads and one for
each step. Failed jobs and steps are marked as errors, with the job's error message. Within a trace, reading and writing
flows, jobs, schedules, API keys and secrets, and checking an API key, have spans of their own. Step commands, outputs
and logs are not exported. Requests to the API continue the trace of a `traceparent` header, and answer with a
`traceresponse` header naming their trace. Their spans have the attributes of the
[HTTP semantic conventions](https://opentelemetry.io/docs/specs/semconv/http/http-spans/), such as the route, the
client's address and the user agent, but no headers. The profile and the auth configuration, which the web interface
asks for on every page load, are not traced.

A job's trace is found by the `job.id` attribute of its `job` span, e.g., in Jaeger with the operation `job` and the tag
`job.id=<id>`, or in Tempo with `{ name = "job" && span.job.id = "<id>" }`. Its trace ID is in the `trace_id` field of
the daemon's log lines for the job. The web interface's messages for server errors name their trace.
