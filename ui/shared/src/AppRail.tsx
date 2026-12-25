/**
 * AppRail: the left navigation of all four products, from the `lg` breakpoint
 * up; below it `MobileNav` takes over. 224px, or 64px collapsed to icons, which
 * the browser remembers through the product's own `storage`.
 *
 * It sits beside the page and sticks to the window, so a product lays the two
 * out in a flex row and keeps no matching margin:
 *
 *   <div className="min-h-screen lg:flex">
 *     <SkipLink label=… />
 *     <MobileNav {...nav} />
 *     <AppRail {...nav} storage={…} />
 *     <main id="main-content" tabIndex={-1} className="min-w-0 flex-1">…</main>
 *   </div>
 */
import { useState } from 'react';
import { AppBrand, AppNavList, type AppNavProps } from './AppNav.js';
import { cx } from './cx.js';
import { RailFooter } from './RailFooter.js';
import type { SafeStorage } from './storage.js';

export const RAIL_COLLAPSED_KEY = 'msn-rail-collapsed';

export interface AppRailProps extends AppNavProps {
  storage: SafeStorage;
}

export function AppRail({
  groups,
  currentPath,
  renderLink,
  brand,
  footer,
  labels,
  storage,
}: AppRailProps) {
  const [collapsed, setCollapsed] = useState(() => storage.getItem(RAIL_COLLAPSED_KEY) === 'true');
  return (
    <aside
      aria-label={labels.navigation}
      data-testid="sidebar-desktop"
      className={cx(
        'sticky top-0 z-40 hidden h-screen shrink-0 flex-col border-r border-hairline bg-gradient-to-b from-rail-from to-rail-to transition-[width] duration-300 motion-reduce:transition-none lg:flex',
        collapsed ? 'w-16' : 'w-56',
      )}
    >
      <div
        className={cx(
          'flex shrink-0 border-b border-hairline px-3 py-4',
          collapsed && 'justify-center',
        )}
      >
        <AppBrand brand={brand} collapsed={collapsed} place="rail" />
      </div>
      {/* The open list has its full width from the start, or its names would wrap
          and the list would scroll while the rail widens. */}
      <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
        <AppNavList
          groups={groups}
          currentPath={currentPath}
          renderLink={renderLink}
          collapsed={collapsed}
          className={cx('min-h-0 flex-1 overflow-y-auto', !collapsed && 'w-[calc(14rem-1px)]')}
        />
      </div>
      <RailFooter
        {...footer}
        collapsed={collapsed}
        collapse={{
          collapseLabel: labels.collapse,
          expandLabel: labels.expand,
          onToggle: () => {
            storage.setItem(RAIL_COLLAPSED_KEY, String(!collapsed));
            setCollapsed(!collapsed);
          },
        }}
      />
    </aside>
  );
}
