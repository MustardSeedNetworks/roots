import { Card } from '@mustardseednetworks/ui-shared/Card';
import { type ReactNode, useLayoutEffect, useRef } from 'react';
import type { ApiError } from '../errors.js';
import type { SetupCopy } from './adapter.js';

interface StepFrameProps {
  title: string;
  /** "Step 2 of 5". */
  position: string;
  /** Moves focus to the heading on mount, so a step change is announced and Tab starts at the top. */
  focusHeading: boolean;
  headingTestId: string;
  children: ReactNode;
}

export function StepFrame({
  title,
  position,
  focusHeading,
  headingTestId,
  children,
}: StepFrameProps) {
  const heading = useRef<HTMLHeadingElement>(null);
  // A layout effect, so focus moves in the commit that shows the step. A step
  // change after the claim resolves outside any event, and a passive effect
  // would run a task later: in between, focus sits on body.
  useLayoutEffect(() => {
    if (focusHeading) heading.current?.focus();
  }, [focusHeading]);
  return (
    <Card padding="lg">
      <section aria-labelledby={`${headingTestId}-title`} className="flex flex-col gap-4">
        <p className="text-xs text-text-muted">{position}</p>
        <h2
          ref={heading}
          id={`${headingTestId}-title`}
          tabIndex={-1}
          data-testid={headingTestId}
          className="text-lg font-semibold text-text-primary focus:outline-none"
        >
          {title}
        </h2>
        {children}
      </section>
    </Card>
  );
}

/** The words for a failure: the rate-limit sentence, otherwise the server's message. */
export function errorText(error: ApiError, copy: Pick<SetupCopy, 'rateLimited'>): string {
  return error.code === 'rate_limited' ? copy.rateLimited(error.retryAfter) : error.message;
}
