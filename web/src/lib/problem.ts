export interface FieldError {
  field: string;
  code?: string;
  message: string;
}

/** An RFC 9457 problem document as the gateway and services return it. */
export interface ProblemDoc {
  type?: string;
  title?: string;
  status: number;
  code?: string;
  detail?: string;
  request_id?: string;
  trace_id?: string;
  errors?: FieldError[];
}

export class ApiError extends Error {
  readonly problem: ProblemDoc;
  constructor(problem: ProblemDoc) {
    super(problem.detail ?? problem.title ?? `Request failed (${problem.status})`);
    this.name = 'ApiError';
    this.problem = problem;
  }
  get status(): number {
    return this.problem.status;
  }
  get requestId(): string | undefined {
    return this.problem.request_id;
  }
}

/** Turns anything thrown into the text and request id the UI shows. */
export function describeError(err: unknown): { title: string; detail: string; requestId?: string; fields: FieldError[] } {
  if (err instanceof ApiError) {
    return {
      title: err.problem.title ?? 'Request failed',
      detail: err.problem.detail ?? err.problem.title ?? 'The request failed.',
      requestId: err.problem.request_id,
      fields: err.problem.errors ?? [],
    };
  }
  const detail = err instanceof Error ? err.message : 'Something went wrong.';
  return { title: 'Something went wrong', detail, fields: [] };
}
