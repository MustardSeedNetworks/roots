/**
 * Whether an element's content outruns its box, kept current as it changes. A
 * scroller that overflows must be reachable from the keyboard (axe
 * `scrollable-region-focusable`): either it holds something tabbable, or it is
 * itself focusable.
 *
 * - `scrolls`: the content overflows, so the caller gives the region
 *   `tabIndex={0}` and a name (DataTable does, always, so a keyboard user can pan
 *   it with the arrow keys even when it holds buttons).
 * - `needsFocus`, only with `{ trackTabbables: true }`: it overflows AND holds
 *   nothing tabbable, the minimum a modal body needs (a long read-only panel).
 * - `moreLeft`, `moreRight`: how far it is scrolled hides content on that side,
 *   for a mark that says so where the scrollbar does not show (a phone, macOS).
 *
 * Observers attach once on mount: a ResizeObserver on the element and its direct
 * children (a child growing is what changes `scrollHeight` when the element's own
 * box is fixed), and a MutationObserver that re-attaches when the children are
 * replaced. Nothing runs per render, and a scroll renders only when a flag
 * changes. jsdom has no layout, so the flags are false there unless a test stubs
 * the sizes.
 */
import { type RefObject, useEffect, useRef, useState } from 'react';
import { tabbables } from './useDialog.js';

export interface ScrollState {
  scrolls: boolean;
  needsFocus: boolean;
  moreLeft: boolean;
  moreRight: boolean;
}

const FITS: ScrollState = {
  scrolls: false,
  needsFocus: false,
  moreLeft: false,
  moreRight: false,
};

export function useScrollable<T extends HTMLElement>({
  trackTabbables = false,
}: {
  trackTabbables?: boolean;
} = {}): [RefObject<T | null>, ScrollState] {
  const ref = useRef<T>(null);
  const [state, setState] = useState<ScrollState>(FITS);

  useEffect(() => {
    const { current: element } = ref;
    if (!element) {
      return;
    }
    const measure = () => {
      const scrolls =
        element.scrollWidth > element.clientWidth || element.scrollHeight > element.clientHeight;
      const needsFocus = trackTabbables && scrolls && tabbables(element).length === 0;
      // Browsers round scrollLeft, so the end can be a pixel short.
      const moreLeft = element.scrollLeft > 1;
      const moreRight = element.scrollLeft + element.clientWidth < element.scrollWidth - 1;
      setState((previous) =>
        previous.scrolls === scrolls &&
        previous.needsFocus === needsFocus &&
        previous.moreLeft === moreLeft &&
        previous.moreRight === moreRight
          ? previous
          : { scrolls, needsFocus, moreLeft, moreRight },
      );
    };
    const resize =
      typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(() => measure());
    const watchChildren = () => {
      resize?.disconnect();
      resize?.observe(element);
      for (const child of element.children) {
        resize?.observe(child);
      }
    };
    const mutation = new MutationObserver(() => {
      watchChildren();
      measure();
    });
    mutation.observe(element, { childList: true });
    watchChildren();
    measure();
    element.addEventListener('scroll', measure, { passive: true });
    return () => {
      element.removeEventListener('scroll', measure);
      resize?.disconnect();
      mutation.disconnect();
    };
  }, [trackTabbables]);

  // The ref and the render state stay apart: in one object, the React Compiler
  // treats every field as a ref and bails out of the component reading them.
  return [ref, state];
}
