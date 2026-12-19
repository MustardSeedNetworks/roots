/**
 * The Suspense fallback for lazy routes, sized near a page header so the
 * layout does not jump when the chunk lands.
 */
export interface PageLoaderProps {
  /** What is announced and shown, e.g. "Loading". */
  label: string;
  className?: string;
}

export function PageLoader({ label, className = '' }: PageLoaderProps) {
  return (
    <div role="status" className={`flex min-h-[400px] items-center justify-center ${className}`}>
      <div className="flex flex-col items-center gap-3">
        <div
          aria-hidden="true"
          className="h-8 w-8 rounded-full border-4 border-brand-primary border-t-transparent motion-safe:animate-spin"
        />
        <p className="text-sm text-text-muted">{label}</p>
      </div>
    </div>
  );
}
