import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AppSwitcher, type FleetSibling, parseSiblings, siblingURL } from '../src/AppSwitcher.js';
import { RailFooter } from '../src/RailFooter.js';
import { expectNoAxeViolations } from '../src/test/a11y.js';

afterEach(() => {
  cleanup();
  localStorage.clear();
});

const stem: FleetSibling = { product: 'stem', displayName: 'Stem', port: 8444, version: 'v1.0.0' };
const niac: FleetSibling = { product: 'niac', displayName: 'NIAC', port: 8447, version: 'v2.0.0' };
const trellis: FleetSibling = {
  product: 'trellis',
  displayName: 'Trellis',
  port: 8446,
  version: 'v0.9.0',
};

async function mount(load: () => Promise<unknown>, collapsed = false) {
  const first = render(<AppSwitcher collapsed={collapsed} label="Mustard Seed apps" load={load} />);
  await act(async () => {});
  // The next page load, which starts with what this one heard.
  first.unmount();
  render(<AppSwitcher collapsed={collapsed} label="Mustard Seed apps" load={load} />);
  await act(async () => {});
}

describe('AppSwitcher', () => {
  it('draws nothing when no sibling is running', async () => {
    await mount(() => Promise.resolve({ siblings: [] }));
    expect(screen.queryByTestId('app-switcher')).toBeNull();
  });

  it('draws nothing when the lookup fails', async () => {
    await mount(() => Promise.reject(new Error('401')));
    expect(screen.queryByTestId('app-switcher')).toBeNull();
  });

  it('links one sibling on this host and its port, in a new tab', async () => {
    await mount(() => Promise.resolve({ siblings: [stem] }));
    fireEvent.click(screen.getByRole('button', { name: 'Mustard Seed apps' }));

    const link = screen.getByRole('menuitem', { name: 'Stem' });
    expect(link.getAttribute('href')).toBe(`https://${window.location.hostname}:8444/`);
    expect(link.getAttribute('target')).toBe('_blank');
    expect(link.getAttribute('rel')).toBe('noopener noreferrer');
    expect(document.activeElement).toBe(link);
  });

  it('opens upward in the expanded rail and beside the collapsed one', async () => {
    await mount(() => Promise.resolve({ siblings: [stem] }));
    fireEvent.click(screen.getByTestId('app-switcher'));
    expect(screen.getByRole('menu').className).toContain('bottom-full');
    cleanup();

    await mount(() => Promise.resolve({ siblings: [stem] }), true);
    fireEvent.click(screen.getByTestId('app-switcher'));
    expect(screen.getByRole('menu').className).toContain('left-full');
  });

  it('has no accessibility violations with the menu open', async () => {
    await mount(() => Promise.resolve({ siblings: [stem, niac] }));
    fireEvent.click(screen.getByTestId('app-switcher'));
    await expectNoAxeViolations(document.body);
  });

  it('lists three siblings in the order served', async () => {
    await mount(() => Promise.resolve({ siblings: [stem, niac, trellis] }));
    fireEvent.click(screen.getByTestId('app-switcher'));

    const names = screen.getAllByRole('menuitem').map((item) => item.textContent);
    expect(names).toEqual(['Stem', 'NIAC', 'Trellis']);
    expect(screen.getByTestId('app-switcher-niac').getAttribute('href')).toContain(':8447/');
  });

  it('moves with the arrow keys, Home and End, and closes on Escape', async () => {
    await mount(() => Promise.resolve({ siblings: [stem, niac, trellis] }));
    const trigger = screen.getByTestId('app-switcher');
    fireEvent.keyDown(trigger, { key: 'ArrowDown' });
    const menu = screen.getByRole('menu', { name: 'Mustard Seed apps' });
    const [first, second, third] = screen.getAllByRole('menuitem');

    fireEvent.keyDown(menu, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(second);
    fireEvent.keyDown(menu, { key: 'End' });
    expect(document.activeElement).toBe(third);
    fireEvent.keyDown(menu, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(first);
    fireEvent.keyDown(menu, { key: 'ArrowUp' });
    expect(document.activeElement).toBe(third);
    fireEvent.keyDown(menu, { key: 'Home' });
    expect(document.activeElement).toBe(first);
    fireEvent.keyDown(menu, { key: 'x' });
    expect(screen.getByRole('menu')).toBeTruthy();

    fireEvent.keyDown(menu, { key: 'Escape' });
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it('closes on Tab, on a click elsewhere, and after a link is followed', async () => {
    await mount(() => Promise.resolve({ siblings: [stem] }));
    const trigger = screen.getByTestId('app-switcher');

    fireEvent.click(trigger);
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Tab' });
    expect(screen.queryByRole('menu')).toBeNull();

    fireEvent.click(trigger);
    fireEvent.mouseDown(screen.getByRole('menuitem'));
    expect(screen.getByRole('menu')).toBeTruthy();
    fireEvent.mouseDown(document.body);
    expect(screen.queryByRole('menu')).toBeNull();

    fireEvent.click(trigger);
    fireEvent.click(screen.getByRole('menuitem'));
    expect(screen.queryByRole('menu')).toBeNull();

    fireEvent.keyDown(trigger, { key: 'Enter' });
    expect(screen.queryByRole('menu')).toBeNull();
  });

  describe('a late answer', () => {
    const page = (load: () => Promise<unknown>) =>
      render(
        <>
          <aside data-testid="rail">
            <button type="button">Help</button>
            <button type="button">Sign out</button>
            <AppSwitcher collapsed={false} label="apps" load={load} />
          </aside>
          <button type="button">Elsewhere</button>
        </>,
      );
    const button = () => screen.queryByTestId('app-switcher');
    const named = (name: string) => screen.getByRole('button', { name });

    it('shows on the same page load with the pointer outside the rail', async () => {
      page(() => Promise.resolve({ siblings: [stem] }));
      expect(button()).toBeNull();
      await act(async () => {});
      expect(button()).toBeTruthy();
    });

    it('moves nothing while the pointer or a touch is in the rail', async () => {
      page(() => Promise.resolve({ siblings: [stem] }));
      fireEvent.pointerEnter(screen.getByTestId('rail'));
      await act(async () => {});
      expect(button()).toBeNull();
      fireEvent.pointerLeave(screen.getByTestId('rail'));
      expect(button()).toBeTruthy();
    });

    describe('in the rail footer', () => {
      const rail = ({ collapsed = false, drawer = false }) => {
        const action = { label: 'x', onClick: () => {} };
        const content = (
          <>
            <button type="button">Brand</button>
            <nav>
              <button type="button">Devices</button>
            </nav>
            <RailFooter
              collapsed={collapsed}
              variant={drawer ? 'drawer' : 'rail'}
              apps={{ label: 'apps', load: () => Promise.resolve({ siblings: [stem] }) }}
              help={{ ...action, label: 'Help' }}
              settings={{ ...action, label: 'Settings' }}
              theme={{ ...action, isDark: false }}
              mark={{ src: 'mark.svg', name: 'x' }}
              collapse={{ collapseLabel: 'Collapse', expandLabel: 'Expand', onToggle: () => {} }}
            />
          </>
        );
        return drawer ? (
          <div role="dialog" aria-label="Menu">
            {content}
          </div>
        ) : (
          <aside>{content}</aside>
        );
      };
      const shown = () => screen.queryByTestId('rail-apps');
      /** What a browser reports for a pointer that has not moved since the page loaded. */
      const restOn = (name: string) => {
        for (let at: Element | null = named(name); at; at = at.parentElement) {
          vi.spyOn(at, 'matches').mockImplementation((query) => query === ':hover');
        }
      };

      it.each([
        ['open rail', {}, 'Brand'],
        ['open rail', {}, 'Devices'],
        ['phone drawer', { drawer: true }, 'Brand'],
        ['phone drawer', { drawer: true }, 'Devices'],
        ['collapsed rail', { collapsed: true }, 'Brand'],
      ])('%s: shows with the pointer resting on what stays (%o, %s)', async (_, shape, name) => {
        render(rail(shape));
        restOn(name);
        await act(async () => {});
        expect(shown()).toBeTruthy();
      });

      it.each([
        ['open rail', {}, 'Help', 'Devices'],
        ['phone drawer', { drawer: true }, 'Help', 'Devices'],
        ['collapsed rail', { collapsed: true }, 'Devices', 'Brand'],
        ['collapsed rail', { collapsed: true }, 'Expand', 'Brand'],
      ])('%s: waits until the pointer leaves what moves (%o, %s)', async (_, shape, name, next) => {
        render(rail(shape));
        restOn(name);
        await act(async () => {});
        expect(shown()).toBeNull();
        fireEvent.pointerOver(named('Settings'));
        expect(shown()).toBeNull();
        fireEvent.pointerOver(named(next));
        expect(shown()).toBeTruthy();
      });

      it.each([
        ['open rail', {}, 'Devices'],
        ['phone drawer', { drawer: true }, 'Devices'],
        ['collapsed rail', { collapsed: true }, 'Brand'],
      ])('%s: waits until the focus leaves what moves (%o)', async (_, shape, next) => {
        render(rail(shape));
        act(() => named('Help').focus());
        await act(async () => {});
        act(() => named('Settings').focus());
        expect(shown()).toBeNull();
        act(() => named(next).focus());
        expect(shown()).toBeTruthy();
      });

      it('shows a held answer when the rail opens and the pointer is on a page link', async () => {
        const { rerender } = render(rail({ collapsed: true }));
        fireEvent.pointerOver(named('Devices'));
        await act(async () => {});
        expect(shown()).toBeNull();
        rerender(rail({}));
        expect(shown()).toBeTruthy();
      });
    });

    it('moves nothing while the focus is in the rail', async () => {
      page(() => Promise.resolve({ siblings: [stem] }));
      act(() => named('Help').focus());
      await act(async () => {});
      expect(button()).toBeNull();
      act(() => named('Sign out').focus());
      expect(button()).toBeNull();
      act(() => named('Elsewhere').focus());
      expect(button()).toBeTruthy();
    });

    it('moves nothing under a pointer that rested in the rail as the page loaded', async () => {
      page(() => Promise.resolve({ siblings: [stem] }));
      const rail = screen.getByTestId('rail');
      const hover = vi.spyOn(rail, 'matches').mockImplementation((query) => query === ':hover');
      await act(async () => {});
      expect(button()).toBeNull();
      // Its first movement ends outside the rail, which it never entered.
      fireEvent.pointerOver(named('Elsewhere'));
      expect(button()).toBeTruthy();
      hover.mockRestore();
    });

    it.each([
      ['is gone', []],
      ['is another', [niac]],
    ])('keeps an open menu as it is when a product %s, until it closes', async (_, siblings) => {
      localStorage.setItem('msn-fleet-siblings', JSON.stringify({ siblings: [stem] }));
      let answer = (_body: unknown) => {};
      page(
        () =>
          new Promise((resolve) => {
            answer = resolve;
          }),
      );
      fireEvent.click(named('apps'));
      // Safari leaves the focus where it was, and the pointer has moved away.
      act(() => named('Elsewhere').focus());
      await act(async () => answer({ siblings }));
      expect(screen.getByRole('menuitem', { name: 'Stem' })).toBeTruthy();

      fireEvent.mouseDown(named('Elsewhere'));
      expect(screen.queryByRole('menu')).toBeNull();
      expect(button() === null).toBe(siblings.length === 0);
      expect(localStorage.getItem('msn-fleet-siblings')).toBe(JSON.stringify({ siblings }));
    });

    it('takes the button away by the same rule', async () => {
      localStorage.setItem('msn-fleet-siblings', JSON.stringify({ siblings: [stem] }));
      page(() => Promise.resolve({ siblings: [] }));
      fireEvent.pointerEnter(screen.getByTestId('rail'));
      await act(async () => {});
      expect(button()).toBeTruthy();
      fireEvent.pointerLeave(screen.getByTestId('rail'));
      expect(button()).toBeNull();
    });

    it('finds a product started later when the person comes back to the page', async () => {
      const load = vi.fn(() => Promise.resolve({ siblings: [] as FleetSibling[] }));
      page(load);
      await act(async () => {});
      expect(button()).toBeNull();
      load.mockResolvedValue({ siblings: [stem] });
      const state = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
      fireEvent(document, new Event('visibilitychange'));
      expect(load).toHaveBeenCalledTimes(1);
      state.mockRestore();
      fireEvent(document, new Event('visibilitychange'));
      await act(async () => {});
      expect(button()).toBeTruthy();
    });
  });

  it('keeps the last answer when a lookup fails', async () => {
    await mount(() => Promise.resolve({ siblings: [stem] }));
    cleanup();
    await mount(() => Promise.reject(new Error('unreachable')));
    expect(screen.getByTestId('app-switcher')).toBeTruthy();
  });

  it('draws nothing from a stored answer it cannot read', async () => {
    localStorage.setItem('msn-fleet-siblings', '{');
    render(<AppSwitcher collapsed={false} label="apps" load={() => new Promise(() => {})} />);
    expect(screen.queryByTestId('app-switcher')).toBeNull();
  });

  it('looks the siblings up once, however often the header re-renders', async () => {
    const load = vi.fn(() => Promise.resolve({ siblings: [stem] }));
    const { rerender } = render(<AppSwitcher collapsed={false} label="apps" load={() => load()} />);
    await act(async () => {});
    rerender(<AppSwitcher collapsed={false} label="apps" load={() => load()} />);
    rerender(<AppSwitcher collapsed={false} label="apps" load={() => load()} />);
    await act(async () => {});
    expect(load).toHaveBeenCalledTimes(1);
  });

  it('shows a generic icon for a product it does not know', async () => {
    await mount(() =>
      Promise.resolve({
        siblings: [{ product: 'future', displayName: 'Future', port: 8450, version: 'v1' }],
      }),
    );
    fireEvent.click(screen.getByTestId('app-switcher'));
    expect(screen.getByRole('menuitem', { name: 'Future' }).querySelector('svg')).not.toBeNull();
  });
});

describe('parseSiblings', () => {
  it('keeps well-formed entries and drops the rest', () => {
    expect(
      parseSiblings({
        siblings: [
          stem,
          null,
          'stem',
          { ...stem, port: '8444' },
          { ...stem, port: 0 },
          { ...stem, port: 65536 },
          { ...stem, port: 8444.5 },
          { ...stem, displayName: 1 },
          { product: 'niac', port: 8445 },
        ],
      }),
    ).toEqual([stem]);
  });

  it('reads nothing from a body that is not the siblings document', () => {
    expect(parseSiblings(null)).toEqual([]);
    expect(parseSiblings('x')).toEqual([]);
    expect(parseSiblings({ siblings: 'x' })).toEqual([]);
    expect(parseSiblings({})).toEqual([]);
  });
});

describe('siblingURL', () => {
  it('keeps the page host, IPv6 brackets included', () => {
    expect(siblingURL(stem, '192.0.2.10')).toBe('https://192.0.2.10:8444/');
    expect(siblingURL(stem, '[fe80::1]')).toBe('https://[fe80::1]:8444/');
  });
});
