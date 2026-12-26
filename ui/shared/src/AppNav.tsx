/**
 * AppNav: what `AppRail` and `MobileNav` share, the product's mark and its
 * grouped pages. A product passes one `AppNavProps` to both.
 *
 * Pages are links, so they open in a new tab and a screen reader calls them
 * links. `renderLink` wraps the product's own router Link (seed uses wouter, the
 * others react-router), so its guards for unsaved work still see every
 * navigation, and nothing here knows which router is in play.
 */
import { ChevronDown, type LucideIcon } from 'lucide-react';
import { type ReactNode, useEffect, useId, useRef, useState } from 'react';
import { cx } from './cx.js';
import type { RailFooterProps } from './RailFooter.js';
import { Tooltip } from './Tooltip.js';

export interface AppNavItem {
  path: string;
  /** Already translated. */
  label: string;
  icon: LucideIcon;
}

export interface AppNavGroup {
  id: string;
  /** The heading, already translated; empty for none. A group of one page shows none. */
  label: string;
  items: readonly AppNavItem[];
  /** Folded under its heading until opened, or while one of its pages is current. */
  collapsible?: boolean;
}

/** Every one of these belongs on the router's Link. */
export interface AppNavLinkProps {
  href: string;
  className: string;
  children: ReactNode;
  onClick: () => void;
  'aria-current': 'page' | undefined;
  'aria-label': string | undefined;
  'aria-describedby': string | undefined;
  'data-testid': string;
}

export interface AppNavProps {
  groups: readonly AppNavGroup[];
  currentPath: string;
  renderLink: (props: AppNavLinkProps) => ReactNode;
  /** The product's mark and name, and optionally what this device is called. */
  brand: { mark: ReactNode; name: string; deviceName?: string };
  footer: Omit<RailFooterProps, 'collapsed' | 'variant' | 'collapse'>;
  /** Already translated. */
  labels: {
    /** Names the rail, e.g. "Navigation". */
    navigation: string;
    /** Names the phone menu, e.g. "Navigation menu". */
    menu: string;
    openMenu: string;
    closeMenu: string;
    collapse: string;
    expand: string;
  };
}

const focusRing =
  'focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand-primary';

function isCurrent(path: string, currentPath: string): boolean {
  return currentPath === path || (path !== '/' && currentPath.startsWith(`${path}/`));
}

export function AppBrand({
  brand,
  collapsed,
  place,
}: {
  brand: AppNavProps['brand'];
  collapsed: boolean;
  place: 'rail' | 'topbar';
}) {
  return (
    <div className="flex min-w-0 items-center gap-2">
      {brand.mark}
      {collapsed ? null : (
        <span className="flex min-w-0 flex-col">
          <span className="text-lg font-bold tracking-tight text-text-primary">{brand.name}</span>
          {brand.deviceName ? (
            <span data-testid={`${place}-device-name`} className="truncate text-xs text-text-muted">
              {brand.deviceName}
            </span>
          ) : null}
        </span>
      )}
    </div>
  );
}

interface ListProps extends Pick<AppNavProps, 'currentPath' | 'renderLink'> {
  collapsed: boolean;
  onNavigate?: (() => void) | undefined;
}

/**
 * The bar on the current page, which also scrolls the list, never the page, just
 * far enough to show it. A key per path and rail state mounts it anew when either
 * changes. The observer reports each later size of the list: a footer that grows,
 * a lower window, the rail appearing as the window widens.
 */
function CurrentBar() {
  const bar = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    const entry = bar.current?.parentElement;
    const list = entry?.closest('nav');
    if (!entry || !list) {
      return;
    }
    const show = () => {
      const shown = entry.getBoundingClientRect();
      const view = list.getBoundingClientRect();
      if (shown.top < view.top) {
        list.scrollTop -= Math.ceil(view.top - shown.top);
      } else if (shown.bottom > view.bottom) {
        list.scrollTop += Math.ceil(shown.bottom - view.bottom);
      }
    };
    // Measured before it is observed: otherwise WebKit's first report has the
    // size 0 x 0, and the real one in the same frame raises a loop error.
    show();
    const observer = new ResizeObserver(show);
    observer.observe(list);
    return () => observer.disconnect();
  }, []);
  return (
    <span
      ref={bar}
      aria-hidden="true"
      className="absolute inset-y-1 left-0 w-[3px] rounded-full bg-brand-primary"
    />
  );
}

function NavLink({
  item,
  currentPath,
  renderLink,
  collapsed,
  onNavigate,
}: ListProps & { item: AppNavItem }) {
  const current = isCurrent(item.path, currentPath);
  const Icon = item.icon;
  return (
    <Tooltip text={collapsed ? item.label : undefined}>
      {(description) =>
        renderLink({
          href: item.path,
          onClick: () => {
            description.onClick();
            onNavigate?.();
          },
          'aria-current': current ? 'page' : undefined,
          'aria-label': collapsed ? item.label : undefined,
          'aria-describedby': description['aria-describedby'],
          'data-testid': `nav-item-${item.path === '/' ? 'root' : item.path.slice(1)}`,
          // The bar carries the state rather than a filled row, which would
          // compete with the status colours.
          className: cx(
            'group relative flex min-h-11 w-full items-center gap-3 rounded-[11px] px-3 py-2.5 text-sm font-medium',
            focusRing,
            current
              ? 'bg-[color-mix(in_oklab,var(--color-brand-primary)_16%,transparent)] text-text-primary'
              : 'text-text-muted hover:bg-surface-hover hover:text-text-primary',
          ),
          children: (
            <>
              {current ? <CurrentBar key={`${currentPath} ${collapsed}`} /> : null}
              <Icon
                aria-hidden="true"
                className={cx(
                  'h-5 w-5 shrink-0',
                  current
                    ? 'text-brand-primary'
                    : 'text-text-muted group-hover:text-text-secondary',
                )}
              />
              {collapsed ? null : <span className="min-w-0 break-words">{item.label}</span>}
            </>
          ),
        })
      }
    </Tooltip>
  );
}

/**
 * The icon-only rail shows every page, since it has no headings to open. While
 * one of its pages is current a folding group stays open, so its heading is
 * plain text rather than a toggle that does nothing.
 */
function NavGroup({ group, ...list }: ListProps & { group: AppNavGroup }) {
  const headingId = useId();
  const [opened, setOpened] = useState(false);
  const { collapsed, currentPath } = list;
  const heading = group.items.length > 1 ? group.label : '';
  const folds =
    Boolean(group.collapsible && heading) &&
    !collapsed &&
    !group.items.some((item) => isCurrent(item.path, currentPath));
  const headingClass = 'mb-2 px-3 text-xs font-semibold uppercase tracking-wider text-text-muted';
  return (
    <div
      data-testid={`nav-group-${group.id}`}
      // The heading sets a group off; without one, a line does.
      className={cx(
        (collapsed || !heading) && 'border-t border-hairline first:border-t-0 first:pt-0',
        collapsed ? 'pt-2' : !heading && 'pt-4',
      )}
    >
      {heading && !collapsed && !folds ? (
        <p id={headingId} data-testid="nav-group-heading" className={headingClass}>
          {heading}
        </p>
      ) : null}
      {heading && folds ? (
        <button
          type="button"
          id={headingId}
          aria-expanded={opened}
          onClick={() => setOpened(!opened)}
          data-testid={`nav-group-toggle-${group.id}`}
          className={cx(
            headingClass,
            'flex min-h-6 w-full items-center justify-between rounded text-left',
            focusRing,
          )}
        >
          {heading}
          <ChevronDown
            aria-hidden="true"
            className={cx('h-3.5 w-3.5 shrink-0', !opened && '-rotate-90')}
          />
        </button>
      ) : null}
      {!folds || opened ? (
        <ul
          {...(heading
            ? collapsed
              ? { 'aria-label': heading }
              : { 'aria-labelledby': headingId }
            : {})}
        >
          {group.items.map((item) => (
            <li key={item.path}>
              <NavLink item={item} {...list} />
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

export function AppNavList({
  groups,
  className,
  ...list
}: ListProps & Pick<AppNavProps, 'groups'> & { className: string }) {
  return (
    <nav className={cx('flex flex-col px-3 py-4', list.collapsed ? 'gap-2' : 'gap-6', className)}>
      {groups.map((group) => (
        <NavGroup key={group.id} group={group} {...list} />
      ))}
    </nav>
  );
}
