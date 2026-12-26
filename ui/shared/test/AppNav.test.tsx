import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Repeat } from 'lucide-react';
import { useState } from 'react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { AppNavProps } from '../src/AppNav.js';
import { AppRail, RAIL_COLLAPSED_KEY } from '../src/AppRail.js';
import { MobileNav } from '../src/MobileNav.js';
import { RightDrawer } from '../src/RightDrawer.js';
import { SkipLink } from '../src/SkipLink.js';
import { createSafeStorage } from '../src/storage.js';
import { installBrowserStubs, setMediaMatches } from '../src/test/browserStubs.js';

beforeEach(installBrowserStubs);

afterEach(() => {
  cleanup();
  localStorage.clear();
  vi.unstubAllGlobals();
});

const storage = createSafeStorage(() => undefined);
const page = (path: string, label: string) => ({ path, label, icon: Repeat });

function nav(overrides: Partial<AppNavProps> = {}): AppNavProps {
  return {
    groups: [
      {
        id: 'run',
        label: 'Run',
        items: [page('/', 'Dashboard'), page('/devices', 'Devices')],
      },
      { id: 'one', label: 'Single', items: [page('/reports', 'Reports')] },
      { id: 'bare', label: '', items: [page('/logs', 'Logs'), page('/history', 'History')] },
      {
        id: 'build',
        label: 'Build',
        collapsible: true,
        items: [page('/walks', 'Walks'), page('/diff', 'Compare')],
      },
    ],
    currentPath: '/',
    // The router's part: it takes the click instead of the browser.
    renderLink: ({ href, onClick, children, ...link }) => (
      <a
        href={href}
        {...link}
        onClick={(event) => {
          event.preventDefault();
          onClick();
        }}
      >
        {children}
      </a>
    ),
    brand: { mark: <img src="mark.svg" alt="" />, name: 'Seed', deviceName: 'lab-3b' },
    footer: {
      help: { label: 'Help', onClick: vi.fn() },
      settings: { label: 'Settings', onClick: vi.fn() },
      theme: { label: 'Dark', isDark: false, onClick: vi.fn() },
      signOut: { label: 'Sign out', onClick: vi.fn() },
      mark: { src: 'msn.svg', name: 'Mustard Seed Networks' },
    },
    labels: {
      navigation: 'Navigation',
      menu: 'Navigation menu',
      openMenu: 'Open menu',
      closeMenu: 'Close menu',
      collapse: 'Collapse sidebar',
      expand: 'Expand sidebar',
    },
    ...overrides,
  };
}

const rail = (overrides?: Partial<AppNavProps>) =>
  render(<AppRail {...nav(overrides)} storage={storage} />);
const menu = () => screen.queryByRole('dialog', { name: 'Navigation menu' });
const openMenu = () => fireEvent.click(screen.getByRole('button', { name: 'Open menu' }));

it('lists every page as a link, under a heading only where it groups several', () => {
  rail();
  expect(screen.getByRole('link', { name: 'Devices' }).getAttribute('href')).toBe('/devices');
  expect(screen.getAllByTestId('nav-group-heading').map((h) => h.textContent)).toEqual(['Run']);
  expect(screen.getByRole('list', { name: 'Run' })).toBeDefined();
  const lined = (id: string) =>
    screen.getByTestId(`nav-group-${id}`).classList.contains('border-t');
  expect(['run', 'one', 'bare', 'build'].map(lined)).toEqual([false, true, true, false]);
  expect(screen.getByRole('complementary', { name: 'Navigation' })).toBeDefined();
});

it.each([
  ['/', ['Dashboard']],
  ['/devices', ['Devices']],
  ['/devices/7', ['Devices']],
  ['/devices-old', []],
])('marks the current page at %s', (currentPath, expected) => {
  rail({ currentPath });
  const current = screen.getAllByRole('link').filter((link) => link.ariaCurrent === 'page');
  expect(current.map((link) => link.textContent)).toEqual(expected);
});

it('folds a group until it is opened, and keeps it open around the current page', () => {
  const { rerender } = rail();
  const toggle = screen.getByRole('button', { name: 'Build' });
  expect(toggle.getAttribute('aria-expanded')).toBe('false');
  expect(screen.queryByRole('link', { name: 'Walks' })).toBeNull();
  fireEvent.click(toggle);
  expect(screen.getByRole('link', { name: 'Walks' })).toBeDefined();
  rerender(<AppRail {...nav({ currentPath: '/diff' })} storage={storage} />);
  expect(screen.queryByRole('button', { name: 'Build' })).toBeNull();
  expect(screen.getByRole('link', { name: 'Walks' })).toBeDefined();
});

it('collapses to named icons with every page in reach, and remembers it', () => {
  const { unmount } = rail();
  fireEvent.click(screen.getByRole('button', { name: 'Collapse sidebar' }));
  expect(localStorage.getItem(RAIL_COLLAPSED_KEY)).toBe('true');
  unmount();
  rail();
  const walks = screen.getByRole('link', { name: 'Walks' });
  expect(walks.textContent).toBe('');
  expect(screen.queryByText('lab-3b')).toBeNull();
  expect(screen.getByRole('list', { name: 'Build' })).toBeDefined();
  act(() => walks.focus());
  const shown = screen.getAllByRole('tooltip').filter((tip) => tip.classList.contains('visible'));
  expect(shown.map((tip) => tip.textContent)).toEqual(['Walks']);
  fireEvent.click(screen.getByRole('button', { name: 'Expand sidebar' }));
  expect(localStorage.getItem(RAIL_COLLAPSED_KEY)).toBe('false');
});

it('shows the menu only while it is open, and with its texts when the rail is collapsed', () => {
  localStorage.setItem(RAIL_COLLAPSED_KEY, 'true');
  render(<MobileNav {...nav()} />);
  expect(menu()).toBeNull();
  openMenu();
  const dialog = within(menu() as HTMLElement);
  expect(dialog.getByRole('link', { name: 'Devices' }).textContent).toBe('Devices');
  expect(dialog.queryByTestId('rail-collapse')).toBeNull();
});

it.each([
  ['Escape', () => fireEvent.keyDown(menu() as HTMLElement, { key: 'Escape' })],
  ['the close button', () => fireEvent.click(screen.getByRole('button', { name: 'Close menu' }))],
  ['the scrim', () => fireEvent.click(screen.getByTestId('sidebar-mobile-scrim'))],
  ['the current page', () => fireEvent.click(screen.getByRole('link', { name: 'Dashboard' }))],
  ['Help', () => fireEvent.click(screen.getByTestId('rail-help'))],
  ['Settings', () => fireEvent.click(screen.getByTestId('rail-settings'))],
  ['sign-out', () => fireEvent.click(screen.getByTestId('rail-sign-out'))],
  ['a wide window', () => act(() => setMediaMatches('(min-width: 64rem)', true))],
])('closes the menu on %s and gives the focus back', (_, closeIt) => {
  render(<MobileNav {...nav()} />);
  screen.getByRole('button', { name: 'Open menu' }).focus();
  openMenu();
  expect(menu()?.contains(document.activeElement)).toBe(true);
  closeIt();
  expect(menu()).toBeNull();
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Open menu' }));
});

it('stays open on a theme change and while the window stays narrow', () => {
  render(<MobileNav {...nav()} />);
  openMenu();
  fireEvent.click(screen.getByTestId('rail-theme'));
  act(() => setMediaMatches('(min-width: 64rem)', false));
  expect(menu()).not.toBeNull();
});

it('closes on browser back, and stays closed when that page returns', () => {
  const { rerender } = render(<MobileNav {...nav({ currentPath: '/devices' })} />);
  openMenu();
  rerender(<MobileNav {...nav({ currentPath: '/logs' })} />);
  expect(menu()).toBeNull();
  rerender(<MobileNav {...nav({ currentPath: '/devices' })} />);
  expect(menu()).toBeNull();
});

it('keeps Tab inside the menu', () => {
  render(<MobileNav {...nav()} />);
  openMenu();
  const last = screen.getByTestId('rail-sign-out');
  last.focus();
  fireEvent.keyDown(last, { key: 'Tab' });
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Close menu' }));
});

const slot = { label: 'Role', value: 'Reflector', icon: <svg /> };

it('closes before the product control acts, as a button or as a menu', () => {
  const onClick = vi.fn();
  const onSelect = vi.fn();
  const { footer } = nav();
  const { rerender } = render(
    <MobileNav {...nav({ footer: { ...footer, productSlot: { ...slot, onClick } } })} />,
  );
  openMenu();
  fireEvent.click(screen.getByTestId('rail-product-slot'));
  expect(onClick).toHaveBeenCalledOnce();
  expect(menu()).toBeNull();
  const options = [
    { value: 'a', label: 'Reflector' },
    { value: 'b', label: 'Test Master' },
  ];
  const choice = { ...slot, options, selected: 'a', onSelect };
  rerender(<MobileNav {...nav({ footer: { ...footer, productSlot: choice } })} />);
  openMenu();
  fireEvent.click(screen.getByTestId('rail-product-slot'));
  fireEvent.click(screen.getByRole('menuitemradio', { name: 'Test Master' }));
  expect(onSelect).toHaveBeenCalledExactlyOnceWith('b');
  expect(menu()).toBeNull();
});

function Shell({ footer, ...rest }: AppNavProps) {
  const [help, setHelp] = useState(false);
  return (
    <>
      <MobileNav
        {...rest}
        footer={{ ...footer, help: { label: 'Help', onClick: () => setHelp(true) } }}
      />
      <RightDrawer open={help} onClose={() => setHelp(false)} title="Help" closeLabel="Close">
        Text
      </RightDrawer>
    </>
  );
}

it('hands over to the Help drawer, which gives the focus back to the menu button', () => {
  render(<Shell {...nav()} />);
  screen.getByRole('button', { name: 'Open menu' }).focus();
  openMenu();
  fireEvent.click(screen.getByTestId('rail-help'));
  expect(menu()).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Close' }));
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Open menu' }));
  expect(document.body.style.overflow).toBe('');
});

it('offers a way past the navigation', () => {
  render(<SkipLink label="Skip to main content" />);
  const link = screen.getByRole('link', { name: 'Skip to main content' });
  expect(link.getAttribute('href')).toBe('#main-content');
});

it('scrolls the list just far enough to show the current page', () => {
  // A list 100px high; each page is 40px, in the order of the list.
  // The observer reports nothing by itself, so the first place is measured before it.
  let resized: () => void = () => undefined;
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(callback: () => void) {
        resized = callback;
      }
      observe() {}
      disconnect() {}
    },
  );
  let height = 100;
  const rects = vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (
    this: Element,
  ) {
    const list = this.closest('nav');
    if (!list || this === list) {
      return new DOMRect(0, 0, 200, height);
    }
    const links = [...list.querySelectorAll('a')];
    return new DOMRect(0, links.indexOf(this as HTMLAnchorElement) * 40 - list.scrollTop, 200, 40);
  });
  const view = rail();
  const on = (currentPath: string) =>
    view.rerender(<AppRail {...nav({ currentPath })} storage={storage} />);
  const list = screen.getByRole('navigation');
  const scrolledTo = () => list.scrollTop;

  expect(scrolledTo()).toBe(0);
  on('/logs'); // the fourth, 120 to 160
  expect(scrolledTo()).toBe(60);
  on('/reports'); // the third is in view already
  expect(scrolledTo()).toBe(60);
  on('/');
  expect(scrolledTo()).toBe(0);

  on('/logs');
  list.scrollTop = 0;
  on('/logs'); // the reader scrolled away; drawing again must not pull them back
  expect(scrolledTo()).toBe(0);
  fireEvent.click(screen.getByRole('button', { name: 'Collapse sidebar' }));
  expect(scrolledTo()).toBe(60);
  height = 50;
  resized();
  expect(scrolledTo()).toBe(110);

  view.unmount();
  render(<MobileNav {...nav({ currentPath: '/logs' })} />);
  openMenu();
  expect(within(menu() as HTMLElement).getByRole('navigation').scrollTop).toBe(110);
  rects.mockRestore();
});
