/**
 * The Suspense fallback for lazy routes, sized near a page header so the
 * layout does not jump when the chunk lands.
 */
import { Spinner } from './Spinner.js';

export interface PageLoaderProps {
  /** What is announced and shown, e.g. "Loading". */
  label: string;
  className?: string;
}

export function PageLoader({ label, className = '' }: PageLoaderProps) {
  return (
    <div role="status" className={`flex min-h-[400px] items-center justify-center ${className}`}>
      <div className="flex flex-col items-center gap-3">
        <Spinner size="lg" className="text-brand-primary" />
        <p className="text-sm text-text-muted">{label}</p>
      </div>
    </div>
  );
}
