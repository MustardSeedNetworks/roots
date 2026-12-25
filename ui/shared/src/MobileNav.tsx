/**
 * MobileNav: the navigation below the `lg` breakpoint, where `AppRail` is not
 * drawn: a top bar, and the rail's contents in a menu that is always expanded.
 *
 * The menu is a dialog (`useDialog`): focus stays in it, Escape or a click on
 * the scrim closes it. It also closes on every navigation, browser back and
 * forward included, on Help, Settings, sign-out and the product control, whose
 * result would open behind it, and when the window grows to the rail's width.
 * The theme switch leaves it open, since its result is in plain view.
 *
 * The footer stays in view under the pages. In a low window (200 % zoom), where
 * it would leave them no room, the pages keep 256px and the whole menu scrolls.
 * The menu is in the page only while open.
 */
import { Menu, X } from 'lucide-react';
import { useEffect, useState } from 'react';
import { AppBrand, AppNavList, type AppNavProps } from './AppNav.js';
import { Button } from './Button.js';
import { RailFooter } from './RailFooter.js';
import type { RailProductSlotProps } from './RailProductSlot.js';
import { useDialog } from './useDialog.js';

function closingSlot(slot: RailProductSlotProps, close: () => void): RailProductSlotProps {
  if (slot.onClick) {
    const { onClick } = slot;
    return {
      ...slot,
      onClick: () => {
        close();
        onClick();
      },
    };
  }
  return {
    ...slot,
    onSelect: (value) => {
      close();
      slot.onSelect(value);
    },
  };
}

export function MobileNav({ groups, currentPath, renderLink, brand, footer, labels }: AppNavProps) {
  const [open, setOpen] = useState(false);
  const [openedOn, setOpenedOn] = useState(currentPath);
  if (openedOn !== currentPath) {
    setOpenedOn(currentPath);
    setOpen(false);
  }
  const close = () => setOpen(false);
  const { panelRef, onKeyDown } = useDialog(open, close);

  useEffect(() => {
    if (!open) {
      return;
    }
    const wide = window.matchMedia('(min-width: 64rem)');
    const onChange = () => {
      if (wide.matches) {
        setOpen(false);
      }
    };
    wide.addEventListener('change', onChange);
    return () => wide.removeEventListener('change', onChange);
  }, [open]);

  const closing = <Action extends { onClick: () => void }>(action: Action): Action => ({
    ...action,
    onClick: () => {
      close();
      action.onClick();
    },
  });

  return (
    <>
      <header
        data-testid="mobile-top-bar"
        className="sticky top-0 z-40 flex items-center justify-between gap-2 border-b border-hairline bg-surface-raised px-4 py-2 lg:hidden"
      >
        <AppBrand brand={brand} collapsed={false} place="topbar" />
        <Button
          variant="ghost"
          iconOnly
          icon={<Menu className="h-5 w-5" />}
          onClick={() => setOpen(true)}
          aria-label={labels.openMenu}
          aria-haspopup="dialog"
          aria-expanded={open}
          data-testid="mobile-menu-toggle"
          className="shrink-0"
        />
      </header>
      {open ? (
        <div className="fixed inset-0 z-50 lg:hidden">
          <div
            className="absolute inset-0 bg-scrim/60"
            onClick={close}
            aria-hidden="true"
            data-testid="sidebar-mobile-scrim"
          />
          <div
            ref={panelRef}
            role="dialog"
            aria-modal="true"
            aria-label={labels.menu}
            tabIndex={-1}
            onKeyDown={onKeyDown}
            data-testid="sidebar-mobile"
            className="relative flex h-full w-72 max-w-full flex-col overflow-y-auto border-r border-hairline bg-gradient-to-b from-rail-from to-rail-to"
          >
            <div className="flex shrink-0 items-center justify-between gap-2 border-b border-hairline px-3 py-4">
              <AppBrand brand={brand} collapsed={false} place="rail" />
              <Button
                variant="ghost"
                iconOnly
                icon={<X className="h-5 w-5" />}
                onClick={close}
                aria-label={labels.closeMenu}
                data-testid="mobile-menu-close"
                className="shrink-0"
              />
            </div>
            <AppNavList
              groups={groups}
              currentPath={currentPath}
              renderLink={renderLink}
              collapsed={false}
              onNavigate={close}
              className="min-h-64 flex-1 overflow-y-auto"
            />
            <RailFooter
              {...footer}
              variant="drawer"
              collapsed={false}
              help={closing(footer.help)}
              settings={closing(footer.settings)}
              {...(footer.signOut ? { signOut: closing(footer.signOut) } : {})}
              {...(footer.productSlot
                ? { productSlot: closingSlot(footer.productSlot, close) }
                : {})}
              collapse={{
                collapseLabel: labels.collapse,
                expandLabel: labels.expand,
                onToggle: close,
              }}
            />
          </div>
        </div>
      ) : null}
    </>
  );
}
