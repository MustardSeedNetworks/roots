/**
 * SkipLink: the first tab stop of every page, visible only while focused. It
 * jumps past the navigation to `<main id="main-content" tabIndex={-1}>`; the
 * `tabIndex` is what moves the focus there and not only the scroll position.
 */
export function SkipLink({ label }: { label: string }) {
  return (
    <a
      href="#main-content"
      data-testid="skip-to-content"
      className="sr-only focus:not-sr-only focus:fixed focus:left-2 focus:top-2 focus:z-[100] focus:rounded-lg focus:bg-brand-primary focus:px-4 focus:py-2 focus:text-on-brand focus:outline-none"
    >
      {label}
    </a>
  );
}
