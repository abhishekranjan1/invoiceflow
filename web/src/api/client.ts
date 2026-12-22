import { env } from '../env';
import { ApiError, type ProblemDoc } from '../lib/problem';
import { startHttpSpan } from '../telemetry/telemetry';
import { SpanStatusCode, type Span } from '@opentelemetry/api';

export interface AuthHooks {
  getToken: () => string | undefined;
  /** Called on a 401 so the app can start sign-in again. */
  onUnauthorized: () => void;
}

let hooks: AuthHooks = { getToken: () => undefined, onUnauthorized: () => undefined };

export function configureApi(h: AuthHooks): void {
  hooks = h;
}

export interface RequestOptions {
  query?: Record<string, string | number | boolean | undefined | null>;
  body?: unknown;
  idempotencyKey?: string;
  ifMatch?: string;
  /** The user-action span this call belongs to. */
  span?: Span;
  signal?: AbortSignal;
}

export interface ApiResponse<T> {
  data: T;
  etag?: string;
}

function buildUrl(path: string, query?: RequestOptions['query']): string {
  const params = new URLSearchParams();
  for (const [k, v] of Object.entries(query ?? {})) {
    if (v !== undefined && v !== null && v !== '') params.set(k, String(v));
  }
  const qs = params.toString();
  return `${env.apiBaseUrl}${path}${qs ? `?${qs}` : ''}`;
}

async function readProblem(res: Response): Promise<ProblemDoc> {
  try {
    const p = (await res.json()) as Partial<ProblemDoc>;
    return { ...p, status: p.status ?? res.status };
  } catch {
    return { status: res.status, title: res.statusText || 'Request failed', detail: `The server answered ${res.status}.` };
  }
}

/** The one typed fetch wrapper: bearer token, traceparent, problem+json errors, 401 handling. */
export async function request<T>(method: 'GET' | 'POST' | 'PUT', path: string, opts: RequestOptions = {}): Promise<ApiResponse<T>> {
  const { span, traceparent } = startHttpSpan(method, path, opts.span);
  const headers: Record<string, string> = { Accept: 'application/json', traceparent };
  const token = hooks.getToken();
  if (token) headers.Authorization = `Bearer ${token}`;
  if (opts.body !== undefined) headers['Content-Type'] = 'application/json';
  if (opts.idempotencyKey) headers['Idempotency-Key'] = opts.idempotencyKey;
  if (opts.ifMatch) headers['If-Match'] = opts.ifMatch;

  try {
    let res: Response;
    try {
      res = await fetch(buildUrl(path, opts.query), {
        method,
        headers,
        body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
        signal: opts.signal,
      });
    } catch (e) {
      if (e instanceof DOMException && e.name === 'AbortError') throw e;
      throw new ApiError({ status: 0, title: 'Network error', detail: 'The server could not be reached. Check your connection and try again.' });
    }
    span.setAttribute('http.response.status_code', res.status);
    if (!res.ok) {
      if (res.status === 401) hooks.onUnauthorized();
      throw new ApiError(await readProblem(res));
    }
    const etag = res.headers.get('ETag') ?? undefined;
    const data = res.status === 204 ? (undefined as T) : ((await res.json()) as T);
    return { data, etag };
  } catch (e) {
    span.setStatus({ code: SpanStatusCode.ERROR });
    throw e;
  } finally {
    span.end();
  }
}

export const api = {
  get: async <T>(path: string, opts?: RequestOptions) => (await request<T>('GET', path, opts)).data,
  getWithEtag: <T>(path: string, opts?: RequestOptions) => request<T>('GET', path, opts),
  post: <T>(path: string, opts?: RequestOptions) => request<T>('POST', path, opts),
};
