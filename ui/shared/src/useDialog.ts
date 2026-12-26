/**
 * The focus handling every modal surface shares (RightDrawer, Modal): focus
 * moves in on open (to the element marked `data-autofocus`, else the first
 * tabbable one, else the panel), Tab stays inside, Escape closes, focus returns
 * to the opener on close, and the page behind cannot scroll while it is open.
 * It folds in stem's and niac's `useFocusTrap` so these files import no product
 * code.
 *
 * A browser drops focus from an element that is disabled or removed, and gives
 * it to the page, where neither Tab nor Escape reaches the panel. A button that
 * is disabled while it works does that, so the panel takes the focus instead;
 * with one dialog over another, the top one's panel.
 *
 * Focus moves in a layout effect, so it is inside the dialog from the commit
 * that shows it: no frame, and no passive-effect gap an e2e can land in.
 *
 * The opener is the element that had focus when the dialog opened. Safari and
 * Firefox on macOS do not focus a button on click, so `document.activeElement`
 * is the body there; the hook then falls back to the target of the click or
 * Enter/Space press that opened the dialog. That target comes from one
 * module-level capture-phase document listener, installed when this module is
 * imported and alive for the page's life, so a dialog that mounts in the click
 * handler (Help or Settings rendered on demand) still finds its opener: a
 * listener owned by the dialog would not exist yet. The record lasts one task.
 * A caller that opens from somewhere else (a timer, a route change) passes
 * `returnFocusRef`, which wins over both.
 *
 * Between stops Tab is the browser's. Safari skips links unless a setting is
 * changed, so with a link at either end its Tab leaves the panel; focus then
 * comes back to that end. It can also end up outside in other ways: a toast
 * above the dialog takes it on a click and drops it on the page when it closes.
 * The keys still go to the open dialog then: Escape closes it, Tab comes in.
 *
 * "Tabbable" excludes `tabindex="-1"`, so a roving-tabindex tab list as the
 * last stop does not hide the real last stop from the wrap, and a panel with
 * nothing tabbable still traps: focus stays on the panel.
 */
import {
  type KeyboardEvent as ReactKeyboardEvent,
  type RefObject,
  useLayoutEffect,
  useRef,
} from 'react';

const TABBABLE = [
  'a[href]',
  'button:not([disabled])',
  'input:not([disabled]):not([type="hidden"])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  '[tabindex]',
]
  .map((selector) => `${selector}:not([tabindex^="-"])`)
  .join(', ');

const FOCUSABLE_ANCESTOR =
  'button, a[href], input, select, textarea, summary, [role="button"], [tabindex]';

let activation: Element | null = null;
let activationReset: ReturnType<typeof setTimeout> | undefined;

function rememberActivation(event: Event) {
  if (event instanceof KeyboardEvent) {
    const activates = event.key === 'Enter' || event.key === ' ';
    if (!activates) {
      return;
    }
  }
  activation = event.target instanceof Element ? event.target : null;
  clearTimeout(activationReset);
  activationReset = setTimeout(() => {
    activation = null;
  }, 0);
}

if (typeof document !== 'undefined') {
  document.addEventListener('click', rememberActivation, true);
  document.addEventListener('keydown', rememberActivation, true);
}

interface OpenDialog {
  panel: HTMLElement;
  close: () => void;
}

/** The open dialogs, the top one last. */
const openDialogs: OpenDialog[] = [];

function keepFocus() {
  const { activeElement } = document;
  if (!activeElement || activeElement === document.body || activeElement.matches(':disabled')) {
    openDialogs.at(-1)?.panel.focus();
  }
}

/** Elements Tab can reach inside `root`, in document order; hidden subtrees do not count. */
export function tabbables(root: HTMLElement): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>(TABBABLE)).filter(
    (element) => !element.closest('[hidden], [inert]'),
  );
}

const inDialog = (element: Element | null) =>
  Boolean(element?.closest('[role="dialog"], [role="alertdialog"]'));

function focusEnd(panel: HTMLElement, end: 'first' | 'last') {
  (tabbables(panel).at(end === 'first' ? 0 : -1) ?? panel).focus();
}

/** A key pressed outside the dialogs. Whatever has handled it already keeps it. */
function reachDialog(event: KeyboardEvent) {
  const top = openDialogs.at(-1);
  if (
    !top ||
    event.defaultPrevented ||
    !(event.target instanceof Element) ||
    inDialog(event.target)
  ) {
    return;
  }
  if (event.key === 'Escape') {
    top.close();
  } else if (event.key === 'Tab') {
    event.preventDefault();
    focusEnd(top.panel, event.shiftKey ? 'last' : 'first');
  }
}

if (typeof document !== 'undefined') {
  document.addEventListener('keydown', reachDialog);
}

export interface DialogOptions {
  /** Where focus goes on close, when the opener cannot be found from focus or the click. */
  returnFocusRef?: RefObject<HTMLElement | null>;
}

export interface Dialog {
  panelRef: RefObject<HTMLDivElement | null>;
  onKeyDown: (event: ReactKeyboardEvent<HTMLDivElement>) => void;
}

function leavesPanel(
  active: Element | null,
  panel: HTMLElement,
  first: HTMLElement,
  last: HTMLElement,
  backwards: boolean,
): boolean {
  if (!active || active === panel || !panel.contains(active)) {
    return true;
  }
  if (backwards) {
    return (
      active === first ||
      Boolean(active.compareDocumentPosition(first) & Node.DOCUMENT_POSITION_FOLLOWING)
    );
  }
  return (
    active === last ||
    Boolean(active.compareDocumentPosition(last) & Node.DOCUMENT_POSITION_PRECEDING)
  );
}

export function useDialog(
  open: boolean,
  onClose: () => void,
  { returnFocusRef }: DialogOptions = {},
): Dialog {
  const panelRef = useRef<HTMLDivElement>(null);
  const closeRef = useRef(onClose);
  useLayoutEffect(() => {
    closeRef.current = onClose;
  });
  useLayoutEffect(() => {
    const { current: panel } = panelRef;
    if (!open || !panel) {
      return;
    }
    const { activeElement } = document;
    const focused =
      activeElement instanceof HTMLElement && activeElement !== document.body
        ? activeElement
        : null;
    const opener =
      returnFocusRef?.current ?? focused ?? activation?.closest<HTMLElement>(FOCUSABLE_ANCESTOR);
    const { overflow } = document.body.style;
    document.body.style.overflow = 'hidden';
    const target =
      panel.querySelector<HTMLElement>('[data-autofocus]') ?? tabbables(panel)[0] ?? panel;
    target.focus();
    const observer = new MutationObserver(keepFocus);
    const dialog = { panel, close: () => closeRef.current() };
    openDialogs.push(dialog);
    observer.observe(panel, {
      subtree: true,
      childList: true,
      attributes: true,
      attributeFilter: ['disabled'],
    });
    return () => {
      observer.disconnect();
      openDialogs.splice(openDialogs.indexOf(dialog), 1);
      document.body.style.overflow = overflow;
      if (opener?.isConnected) {
        opener.focus();
      }
      if (document.activeElement !== opener) {
        openDialogs.at(-1)?.panel.focus();
      }
    };
  }, [open, returnFocusRef]);

  const onKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (event.key === 'Escape') {
      event.stopPropagation();
      onClose();
      return;
    }
    if (event.key !== 'Tab') {
      return;
    }
    const panel = event.currentTarget;
    const items = tabbables(panel);
    const [first] = items;
    const last = items.at(-1);
    if (!first || !last) {
      event.preventDefault();
      panel.focus();
      return;
    }
    if (leavesPanel(document.activeElement, panel, first, last, event.shiftKey)) {
      event.preventDefault();
      (event.shiftKey ? last : first).focus();
      return;
    }
    const end = event.shiftKey ? 'first' : 'last';
    // The browser moves focus once this event is over.
    setTimeout(() => {
      if (openDialogs.at(-1)?.panel === panel && !inDialog(document.activeElement)) {
        focusEnd(panel, end);
      }
    });
  };

  return { panelRef, onKeyDown };
}
