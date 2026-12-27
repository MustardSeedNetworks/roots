/**
 * The "Mustard Seed apps" menu: the other fleet products running on the
 * machine this page came from, one link each. It is a rail-footer action
 * (`RailFooter`'s `apps`), since no product has a header bar; it opens upward
 * in the expanded rail and beside the rail when it is collapsed to icons, like
 * the product slot.
 *
 * The product backend serves `GET /api/v1/fleet/siblings` (roots
 * `pkg/fleet`), discovered on the address the browser used, so every listed
 * port is reachable from here. Each link is `https://<this page's host>:<port>`
 * and opens in a new tab; every product keeps its own sign-in. With no sibling
 * running, the menu is not drawn at all.
 *
 * The answer comes after the first paint, and a button that appears then would
 * push the ones beside it from under the pointer, Sign out among them. So the
 * menu starts with what this browser heard last time, and takes in an answer
 * only while the menu is closed and neither the pointer, a touch nor the focus is
 * where something would move: on the footer's row of buttons, or in a collapsed rail,
 * where the button makes the footer taller, on the footer and the page links above
 * it. It asks again when the person comes back to the page, for a product started
 * meanwhile.
 *
 * `load` is the product's own authenticated GET of {@link SIBLINGS_PATH}: the
 * route needs a session, and only the product knows how it sends one.
 */
import { Activity, LayoutGrid, Network, Wifi } from 'lucide-react';
import {
  type KeyboardEvent,
  type ReactNode,
  useEffect,
  useEffectEvent,
  useId,
  useRef,
  useState,
} from 'react';
import { cx } from './cx.js';
import { createSafeStorage } from './storage.js';
import { Tooltip } from './Tooltip.js';
import { touchTarget } from './touchTarget.js';

export const SIBLINGS_PATH = '/api/v1/fleet/siblings';

export interface FleetSibling {
  product: string;
  displayName: string;
  port: number;
  version: string;
}

export interface AppSwitcherProps {
  /** The menu's name and tooltip, "Mustard Seed apps". Already translated. */
  label: string;
  /** The product's authenticated GET of SIBLINGS_PATH, returning the JSON body. */
  load: () => Promise<unknown>;
  'data-testid'?: string;
}

/** Seed's mark, a hub with eight spokes, at the weight its favicon uses at 16px. */
const seedMark = (
  <svg
    aria-hidden="true"
    viewBox="0 0 48 48"
    fill="none"
    stroke="currentColor"
    strokeLinecap="round"
    strokeWidth="3"
  >
    <path d="M24 10v8M24 30v8M10 24h8M30 24h8" />
    <path d="M14.1 14.1l5 5M28.9 28.9l5 5M33.9 14.1l-5 5M14.1 33.9l5-5" />
    <g fill="currentColor" stroke="none">
      <circle cx="24" cy="24" r="5" />
      <circle cx="24" cy="8" r="3.5" />
      <circle cx="24" cy="40" r="3.5" />
      <circle cx="8" cy="24" r="3.5" />
      <circle cx="40" cy="24" r="3.5" />
      <circle cx="12.3" cy="12.3" r="3" />
      <circle cx="35.7" cy="35.7" r="3" />
      <circle cx="35.7" cy="12.3" r="3" />
      <circle cx="12.3" cy="35.7" r="3" />
    </g>
  </svg>
);

const icons: Record<string, ReactNode> = {
  seed: seedMark,
  stem: <Activity />,
  niac: <Network />,
  trellis: <Wifi />,
};

function isSibling(value: unknown): value is FleetSibling {
  if (typeof value !== 'object' || value === null) {
    return false;
  }
  const s = value as Record<string, unknown>;
  return (
    typeof s.product === 'string' &&
    typeof s.displayName === 'string' &&
    typeof s.version === 'string' &&
    typeof s.port === 'number' &&
    Number.isInteger(s.port) &&
    s.port > 0 &&
    s.port < 65536
  );
}

/** The siblings in a SIBLINGS_PATH body; anything malformed is dropped. */
export function parseSiblings(body: unknown): FleetSibling[] {
  if (typeof body !== 'object' || body === null) {
    return [];
  }
  const list = (body as { siblings?: unknown }).siblings;
  return Array.isArray(list) ? list.filter(isSibling) : [];
}

/** The desktop rail and the phone drawer, in ui-shared's shell and in a product's own. */
const RAIL = 'aside, [role="dialog"]';

/** What a button that comes or goes would move: all of the rail, unless RailFooter drew it. */
function movedBy(rail: HTMLElement, collapsed: boolean): Element[] {
  const parts = rail.querySelectorAll(
    collapsed ? 'nav, [data-rail-footer]' : '[data-rail-actions]',
  );
  return parts.length > 0 ? [...parts] : [rail];
}

const HEARD_KEY = 'msn-fleet-siblings';
const storage = createSafeStorage(() => {});

function lastHeard(): FleetSibling[] {
  try {
    return parseSiblings(JSON.parse(storage.getItem(HEARD_KEY) ?? 'null'));
  } catch {
    return [];
  }
}

/** Where a sibling answers, on the host this page was loaded from. */
export function siblingURL(sibling: FleetSibling, hostname = window.location.hostname): string {
  return `https://${hostname}:${sibling.port}/`;
}

export function AppSwitcher({
  label,
  load,
  collapsed,
  'data-testid': testId = 'app-switcher',
}: AppSwitcherProps & { collapsed: boolean }) {
  const menuId = useId();
  const [siblings, setSiblings] = useState(lastHeard);
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const placeRef = useRef<HTMLSpanElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const items = useRef<(HTMLAnchorElement | null)[]>([]);
  const menuOpen = useRef(false);
  const railCollapsed = useRef(collapsed);
  const settleNow = useRef(() => {});

  // An effect event, so a product passing an inline arrow does not refetch on
  // every render.
  const lookUp = useEffectEvent(load);

  useEffect(() => {
    // Outside a rail the whole page counts as one, so nothing moves there.
    const rail = placeRef.current?.closest<HTMLElement>(RAIL) ?? document.body;
    let mounted = true;
    // What the pointer is on. Unknown until it does something: it may rest there
    // since before the page loaded, and only `:hover` tells.
    let under: Node | null | undefined;
    let heard: FleetSibling[] | undefined;
    const settle = () => {
      if (!mounted || !heard) {
        return;
      }
      const inUse = movedBy(rail, railCollapsed.current).some(
        (part) =>
          (under === undefined ? part.matches(':hover') : part.contains(under)) ||
          part.contains(document.activeElement),
      );
      if (!menuOpen.current && !inUse) {
        setSiblings(heard);
        heard = undefined;
      }
    };
    settleNow.current = settle;
    const ask = () => {
      lookUp().then(
        (body) => {
          heard = parseSiblings(body);
          storage.setItem(HEARD_KEY, JSON.stringify({ siblings: heard }));
          settle();
        },
        // A failed lookup says nothing about what runs, so the last answer stays.
        () => {},
      );
    };
    // On the document, because a pointer that rested in the rail may turn up outside
    // it without having left it.
    const over = (event: PointerEvent) => {
      under = event.target instanceof Node ? event.target : null;
      settle();
    };
    // A touch leaves when it ends.
    const leave = () => {
      under = null;
      settle();
    };
    const blur = (event: FocusEvent) => {
      const next = event.relatedTarget;
      const stays =
        next instanceof Node &&
        movedBy(rail, railCollapsed.current).some((part) => part.contains(next));
      if (!stays) {
        settle();
      }
    };
    const back = () => {
      if (document.visibilityState === 'visible') {
        ask();
      }
    };
    document.addEventListener('pointerover', over);
    rail.addEventListener('pointerleave', leave);
    rail.addEventListener('focusout', blur);
    document.addEventListener('visibilitychange', back);
    ask();
    return () => {
      mounted = false;
      document.removeEventListener('pointerover', over);
      rail.removeEventListener('pointerleave', leave);
      rail.removeEventListener('focusout', blur);
      document.removeEventListener('visibilitychange', back);
    };
  }, []);

  useEffect(() => {
    railCollapsed.current = collapsed;
    settleNow.current();
  }, [collapsed]);

  useEffect(() => {
    menuOpen.current = open;
    if (!open) {
      settleNow.current();
      return;
    }
    items.current[0]?.focus();
    const away = (event: MouseEvent) => {
      if (event.target instanceof Node && !rootRef.current?.contains(event.target)) {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', away);
    return () => document.removeEventListener('mousedown', away);
  }, [open]);

  // Marks the place, so that the effect finds the rail while no menu is drawn.
  const place = <span ref={placeRef} hidden />;
  if (siblings.length === 0) {
    return place;
  }

  const close = (restoreFocus: boolean) => {
    setOpen(false);
    if (restoreFocus) {
      triggerRef.current?.focus();
    }
  };
  const onMenuKey = (event: KeyboardEvent<HTMLDivElement>) => {
    const refs = items.current.filter((item): item is HTMLAnchorElement => item !== null);
    const at = refs.indexOf(document.activeElement as HTMLAnchorElement);
    const move = (to: number) => {
      event.preventDefault();
      refs[(to + refs.length) % refs.length]?.focus();
    };
    if (event.key === 'ArrowDown') {
      move(at + 1);
    } else if (event.key === 'ArrowUp') {
      move(at - 1);
    } else if (event.key === 'Home') {
      move(0);
    } else if (event.key === 'End') {
      move(refs.length - 1);
    } else if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      close(true);
    } else if (event.key === 'Tab') {
      close(false);
    }
  };

  return (
    // The minimum width sits here, not on the button: there it would become this
    // item's starting size, and the rail footer's other actions would lose their
    // share of the spare width to it.
    <div ref={rootRef} className="relative flex min-w-10 shrink-0 grow">
      {place}
      <Tooltip text={open ? undefined : label}>
        <button
          ref={triggerRef}
          type="button"
          aria-haspopup="menu"
          aria-expanded={open}
          aria-controls={open ? menuId : undefined}
          aria-label={label}
          data-testid={testId}
          onClick={() => setOpen((current) => !current)}
          onKeyDown={(event) => {
            if (event.key === 'ArrowUp' || event.key === 'ArrowDown') {
              event.preventDefault();
              setOpen(true);
            }
          }}
          className={cx(
            'inline-flex h-10 min-h-10 w-full items-center justify-center rounded-lg text-text-secondary hover:bg-surface-hover hover:text-text-primary focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand-primary',
            touchTarget,
          )}
        >
          <LayoutGrid className="h-5 w-5" aria-hidden="true" />
        </button>
      </Tooltip>
      {open ? (
        <div
          id={menuId}
          role="menu"
          aria-label={label}
          data-testid={`${testId}-menu`}
          onKeyDown={onMenuKey}
          className={cx(
            'absolute z-50 min-w-48 rounded-lg border border-surface-border bg-surface-raised p-1 shadow-xl',
            collapsed ? 'bottom-0 left-full ml-2' : 'bottom-full left-0 mb-1',
          )}
        >
          {siblings.map((sibling, index) => (
            <a
              key={sibling.product}
              ref={(node) => {
                items.current[index] = node;
              }}
              role="menuitem"
              tabIndex={-1}
              href={siblingURL(sibling)}
              target="_blank"
              rel="noopener noreferrer"
              data-testid={`${testId}-${sibling.product}`}
              onClick={() => close(false)}
              className="flex min-h-9 w-full pointer-coarse:min-h-11 min-w-0 items-center gap-2 rounded-md px-2 text-sm text-text-primary hover:bg-surface-hover focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-brand-primary"
            >
              <span className="shrink-0 text-text-muted [&>svg]:h-4 [&>svg]:w-4" aria-hidden="true">
                {icons[sibling.product] ?? <LayoutGrid />}
              </span>
              <span className="truncate">{sibling.displayName}</span>
            </a>
          ))}
        </div>
      ) : null}
    </div>
  );
}
