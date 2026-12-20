/**
 * The render-error boundaries every product mounts: one around the whole app
 * and one per page.
 *
 * A boundary has to be a class, so it cannot call `useTranslation`. Its labels
 * are React nodes for that reason: a product passes `<Trans>` elements, which
 * subscribe to language changes, and the fallback still follows the locale.
 *
 * `app` sits outside the router and providers, so a render error anywhere
 * below lands here rather than on a white screen. Its Home is a plain link for
 * the same reason: there is no router above it, and a full load is what a
 * recovery wants anyway. `page` keeps the rail and header up and offers Retry;
 * the caller keys it by path so the error does not follow the operator to the
 * next page.
 */
import { CircleAlert, RefreshCw } from 'lucide-react';
import { Component, type ErrorInfo, type ReactNode, useId } from 'react';
import { useScrollable } from './useScrollable.js';

export interface ErrorBoundaryLabels {
  title: ReactNode;
  description: ReactNode;
  reload: ReactNode;
  /** The page boundary's Retry. */
  retry?: ReactNode;
  /** The app boundary's Home link, shown with `homeHref`. */
  home?: ReactNode;
  /** Names the error-message block that `showDetails` prints. Default: the title. */
  details?: ReactNode;
}

export interface ErrorFallbackProps {
  error: Error;
  retry: () => void;
  reload: () => void;
}

export interface ErrorBoundaryProps {
  children: ReactNode;
  labels: ErrorBoundaryLabels;
  /** Default `app`. */
  variant?: 'app' | 'page';
  /** Where the error goes: the product's logger. */
  onError?: (error: Error, info: ErrorInfo) => void;
  /** Replaces the standard fallback, e.g. for an error the product classifies (a stale build). Return null for the standard one. */
  fallback?: (props: ErrorFallbackProps) => ReactNode;
  /** The app boundary's Home target. */
  homeHref?: string;
  /** Prints the error message; for development builds only, as it can name internals. */
  showDetails?: boolean;
}

interface State {
  error: Error | null;
}

// A long message scrolls sideways, and a scroller must be reachable from the
// keyboard (axe scrollable-region-focusable). While it overflows it takes
// focus and a name, as DataTable's frame does; the name comes from a hidden
// element, which aria-labelledby still reads.
function ErrorDetails({ message, label }: { message: string; label: ReactNode }): ReactNode {
  const labelId = useId();
  const block = useScrollable<HTMLPreElement>();
  const focusable = block.scrolls ? { tabIndex: 0, role: 'group', 'aria-labelledby': labelId } : {};
  return (
    <>
      <span id={labelId} hidden>
        {label}
      </span>
      <pre
        ref={block.ref}
        data-testid="error-boundary-details"
        {...focusable}
        className="mt-3 overflow-x-auto rounded text-left text-text-muted text-xs focus-visible:outline focus-visible:outline-2 focus-visible:outline-brand-primary focus-visible:outline-offset-2"
      >
        {message}
      </pre>
    </>
  );
}

export class ErrorBoundary extends Component<ErrorBoundaryProps, State> {
  override state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  override componentDidCatch(error: Error, info: ErrorInfo): void {
    this.props.onError?.(error, info);
  }

  private retry = (): void => {
    this.setState({ error: null });
  };

  private reload = (): void => {
    window.location.reload();
  };

  override render(): ReactNode {
    const { error } = this.state;
    if (!error) return this.props.children;
    const custom = this.props.fallback?.({ error, retry: this.retry, reload: this.reload }) ?? null;
    if (custom !== null) return custom;
    return this.props.variant === 'page' ? this.renderPage(error) : this.renderApp(error);
  }

  private details(error: Error): ReactNode {
    if (!this.props.showDetails) return null;
    const { labels } = this.props;
    return <ErrorDetails message={error.message} label={labels.details ?? labels.title} />;
  }

  private renderApp(error: Error): ReactNode {
    const { labels, homeHref } = this.props;
    return (
      <div
        role="alert"
        data-testid="error-boundary-fallback"
        className="flex h-screen items-center justify-center bg-surface-base px-4 text-text-primary"
      >
        <div className="panel w-full max-w-md p-6 text-center">
          <CircleAlert className="mx-auto h-12 w-12 text-status-error" aria-hidden="true" />
          <h1 className="mt-4 font-semibold text-lg">{labels.title}</h1>
          <p className="mt-2 text-sm text-text-secondary">{labels.description}</p>
          {this.details(error)}
          <div className="mt-6 flex justify-center gap-3">
            <button
              type="button"
              onClick={this.reload}
              data-testid="error-boundary-reload"
              className="inline-flex min-h-11 items-center gap-2 rounded bg-brand-primary px-4 py-2 font-medium text-on-brand text-sm hover:bg-brand-accent"
            >
              <RefreshCw className="h-4 w-4" aria-hidden="true" />
              {labels.reload}
            </button>
            {homeHref && labels.home ? (
              <a
                href={homeHref}
                data-testid="error-boundary-home"
                className="inline-flex min-h-11 items-center rounded border border-hairline px-4 py-2 text-sm text-text-primary hover:bg-surface-raised"
              >
                {labels.home}
              </a>
            ) : null}
          </div>
        </div>
      </div>
    );
  }

  private renderPage(error: Error): ReactNode {
    const { labels } = this.props;
    return (
      <div className="p-6">
        <div
          role="alert"
          data-testid="page-error-boundary-fallback"
          className="panel flex items-start gap-3 p-4"
        >
          <CircleAlert className="h-6 w-6 shrink-0 text-status-error" aria-hidden="true" />
          <div className="flex-1">
            <h2 className="font-medium text-sm text-text-primary">{labels.title}</h2>
            <p className="mt-1 text-sm text-text-secondary">{labels.description}</p>
            {this.details(error)}
            <div className="mt-3 flex gap-4">
              {labels.retry ? (
                <button
                  type="button"
                  onClick={this.retry}
                  data-testid="page-error-boundary-retry"
                  className="min-h-11 font-medium text-sm text-text-primary hover:underline"
                >
                  {labels.retry}
                </button>
              ) : null}
              <button
                type="button"
                onClick={this.reload}
                className="min-h-11 font-medium text-sm text-text-primary hover:underline"
              >
                {labels.reload}
              </button>
            </div>
          </div>
        </div>
      </div>
    );
  }
}
