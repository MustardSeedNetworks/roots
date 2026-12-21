import { type RefObject, useLayoutEffect, useRef } from 'react';

/**
 * A ref for a heading that takes focus whenever `request` changes to a truthy
 * value, so a screen change is announced and Tab starts at the top.
 *
 * Focus moves in a layout effect, in the commit that shows the new screen. A
 * screen change after a request resolves happens outside any event, and a
 * passive effect would run a task later: in between, focus sits on body.
 */
export function useHeadingFocus(request: boolean | number): RefObject<HTMLHeadingElement | null> {
  const heading = useRef<HTMLHeadingElement>(null);
  useLayoutEffect(() => {
    if (request) heading.current?.focus();
  }, [request]);
  return heading;
}
