import { SpanStatusCode, trace, context, type Span } from '@opentelemetry/api';
import { WebTracerProvider } from '@opentelemetry/sdk-trace-web';
import { BatchSpanProcessor } from '@opentelemetry/sdk-trace-base';
import { OTLPTraceExporter } from '@opentelemetry/exporter-trace-otlp-http';
import { resourceFromAttributes } from '@opentelemetry/resources';

const SERVICE = 'invoiceflow-web';
let started = false;

/**
 * Registers the tracer provider. Spans always exist (so every API call carries a traceparent);
 * they are exported only when an OTLP/HTTP endpoint is configured.
 */
export function initTelemetry(otlpEndpoint: string): void {
  if (started) return;
  started = true;
  const provider = new WebTracerProvider({
    resource: resourceFromAttributes({ 'service.name': SERVICE }),
    spanProcessors: otlpEndpoint ? [new BatchSpanProcessor(new OTLPTraceExporter({ url: otlpEndpoint }))] : [],
  });
  provider.register();
}

const tracer = () => trace.getTracer(SERVICE);

/** Starts the span for one user action (a click, a form submit). Call span.end() when it is done. */
export function startAction(name: string, attributes?: Record<string, string>): Span {
  return tracer().startSpan(`ui.${name}`, { attributes: { 'ui.action': name, ...attributes } });
}

export function endAction(span: Span, error?: unknown): void {
  if (error) {
    span.setStatus({ code: SpanStatusCode.ERROR, message: error instanceof Error ? error.message : String(error) });
  }
  span.end();
}

/** One client span per API call, child of the action span when there is one. */
export function startHttpSpan(method: string, path: string, parent?: Span): { span: Span; traceparent: string } {
  const ctx = parent ? trace.setSpan(context.active(), parent) : context.active();
  const span = tracer().startSpan(`HTTP ${method}`, { attributes: { 'http.request.method': method, 'url.path': path } }, ctx);
  const sc = span.spanContext();
  const flags = (sc.traceFlags & 0x01) === 0x01 ? '01' : '00';
  return { span, traceparent: `00-${sc.traceId}-${sc.spanId}-${flags}` };
}
