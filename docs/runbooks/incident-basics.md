# Runbook: find a request and its trace

Every request carries `X-Request-Id` (and `X-Correlation-Id`); the gateway makes one if the caller sent none, and the services
repeat it in the response and in every log line as `request_id`. Log lines also carry `trace_id` whenever a span is active.
Traces, metrics and logs are in Grafana (local: http://127.0.0.1:3000; Tempo, Prometheus and Loki are provisioned data sources).

## From a request id to the logs (Loki)

1. Get the id: the `X-Request-Id` response header (browser dev tools, or `curl -i`), or the id the user reports. The `X-Trace-Id` response header is the trace id, so you can skip straight to Tempo.
2. Grafana, Explore, data source **Loki**:
   ```
   {namespace="invoiceflow-production"} | json | request_id="<the id>"
   ```
   Narrow with `app="gateway"` (or whatever label your log shipper sets for the service), or filter `| level="ERROR"`.
3. Read the lines in time order across services. They share `request_id`; lines inside a trace also share `trace_id`.

Limit: the services write JSON logs to stdout and do not ship them anywhere. Loki only has them if the cluster runs a log shipper
(Alloy, Promtail, the platform's own) that sends container output to Loki. That shipper is not part of this repository.
The label names above (`namespace`, `app`) depend on it; check the labels in Explore and adjust.

## From the logs to the trace (Tempo)

1. Copy `trace_id` from any log line of the request.
2. Grafana, Explore, data source **Tempo**, query type TraceQL or "TraceID", paste the id. Or click the trace link next to the field if the Loki
   data source has a derived field for `trace_id` (the local one is provisioned with Tempo's trace-to-logs link in the other direction).
3. One trace spans gateway, the service, calls between services (collections to invoice), and the broker hop to notification.
   The baggage on spans (`request.id`, `tenant.id`, `user.id`, `correlation.id`, `feature.flag.set`) tells you which request, tenant and flag set it was.

## From the trace back to the logs

In the trace view, the span's "Logs for this span" link opens Loki filtered by trace id (Tempo's `tracesToLogsV2` is provisioned locally).

## First five minutes of an incident

1. Is it one request or many? Dashboard `service-red`: error rate and p95 per service. Business dashboard: reminders sent and suppressed, open disputes, outbox backlog.
2. `kubectl -n <namespace> get pods,job` and `kubectl -n <namespace> rollout history deploy/<name>`: did something just roll?
3. `curl https://<gateway host>/readyz`: a 503 lists which check fails (database or broker) per service.
4. If a release is the cause, roll back (see [deploy.md](deploy.md)) before diagnosing further.
5. Write down request ids and trace ids of two failing and one healthy request; they are the evidence.
