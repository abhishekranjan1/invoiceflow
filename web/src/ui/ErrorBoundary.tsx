import { Component, type ErrorInfo, type ReactNode } from 'react';

interface State {
  error: Error | null;
}

/** Last line of defence: a render error shows a calm message and a reload, not a blank page. */
export class ErrorBoundary extends Component<{ children: ReactNode }, State> {
  state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo): void {
    console.error('UI error', error, info.componentStack);
  }

  render() {
    if (!this.state.error) return this.props.children;
    return (
      <div role="alert" data-testid="error-boundary" className="mx-auto max-w-lg mt-16 p-6 rounded-lg border border-rose-ink/30 bg-rose-tint text-rose-ink">
        <h1 className="font-heading text-xl mb-2">Something went wrong</h1>
        <p className="mb-4 text-sm">{this.state.error.message}</p>
        <button type="button" className="btn-secondary" onClick={() => window.location.reload()}>
          Reload the page
        </button>
      </div>
    );
  }
}
