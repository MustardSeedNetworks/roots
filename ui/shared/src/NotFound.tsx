/**
 * The 404 panel for a route no page claims. The product passes its header and
 * the link home (its router's `ButtonLink`), so this file knows no router.
 */
import { FileQuestion } from 'lucide-react';
import type { ReactNode } from 'react';
import { EmptyState } from './EmptyState.js';

export interface NotFoundProps {
  title: string;
  /** What to do next, e.g. "Check the address or go back to the dashboard." */
  hint: string;
  /** The way out, usually a `ButtonLink` home. */
  action: ReactNode;
  /** The product's page header, above the panel. */
  header?: ReactNode;
}

export function NotFound({ title, hint, action, header }: NotFoundProps) {
  return (
    <section data-testid="not-found" aria-label={title}>
      {header}
      <EmptyState
        icon={<FileQuestion className="h-10 w-10 text-text-muted" aria-hidden="true" />}
        title={title}
        hint={hint}
        action={action}
      />
    </section>
  );
}
