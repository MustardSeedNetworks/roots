import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { House } from 'lucide-react';
import { useState } from 'react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import {
  CommandPalette,
  type CommandPaletteLabels,
  type CommandPaletteProps,
} from '../src/CommandPalette.js';

beforeAll(() => {
  // cmdk measures and scrolls its list.
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  Element.prototype.scrollIntoView = () => undefined;
});

afterEach(cleanup);

const LABELS: CommandPaletteLabels = {
  dialog: 'Command palette',
  close: 'Close palette',
  placeholder: 'Type a command',
  escape: 'Esc',
  empty: 'No matches',
  actions: 'Actions',
  openSettings: 'Open settings',
  openHelp: 'Open help',
  switchToLight: 'Switch to light mode',
  switchToDark: 'Switch to dark mode',
};

const GROUPS = [
  { id: 'pages', label: 'Pages', items: [{ label: 'Home', path: '/', icon: House }] },
];

type Overrides = Partial<Omit<CommandPaletteProps, 'open' | 'onOpenChange'>> & {
  startOpen?: boolean;
};

function Host({ startOpen = true, ...props }: Overrides) {
  const [open, setOpen] = useState(startOpen);
  return (
    <>
      <output data-testid="open">{String(open)}</output>
      <CommandPalette
        groups={GROUPS}
        labels={LABELS}
        navigate={() => undefined}
        {...props}
        open={open}
        onOpenChange={setOpen}
      />
    </>
  );
}

const isOpen = () => screen.getByTestId('open').textContent;

describe('CommandPalette', () => {
  it('finds its own actions by the words on screen, in any language', () => {
    render(
      <Host
        labels={{
          ...LABELS,
          openSettings: 'Abrir ajustes',
          openHelp: 'Abrir ayuda',
          switchToLight: 'Cambiar a modo claro',
          switchToDark: 'Cambiar a modo oscuro',
        }}
        onOpenSettings={() => undefined}
        onOpenHelp={() => undefined}
        onToggleTheme={() => undefined}
      />,
    );
    const shown = (query: string) => {
      fireEvent.change(screen.getByRole('combobox'), { target: { value: query } });
      return screen.queryAllByRole('option').map((option) => option.textContent);
    };
    expect(shown('ajustes')).toEqual(['Abrir ajustes']);
    expect(shown('ayuda')).toEqual(['Abrir ayuda']);
    // Either mode's name finds the one switch.
    expect(shown('oscuro')).toEqual(['Cambiar a modo oscuro']);
    expect(shown('claro')).toEqual(['Cambiar a modo oscuro']);
  });

  it('navigates to a page and closes', async () => {
    const navigate = vi.fn();
    render(<Host navigate={navigate} />);
    expect(screen.getByRole('dialog', { name: 'Command palette' })).toBeDefined();
    fireEvent.click(screen.getByText('Home'));
    await waitFor(() => expect(navigate).toHaveBeenCalledWith('/'));
    expect(isOpen()).toBe('false');
  });

  it('takes groups with the same or no label, told apart by id', () => {
    const errors = vi.spyOn(console, 'error').mockImplementation(() => {});
    render(
      <Host
        groups={[
          {
            id: 'main',
            label: '',
            items: [{ label: 'Reflector', path: '/reflector', icon: House }],
          },
          { id: 'system', label: '', items: [{ label: 'Logs', path: '/logs', icon: House }] },
        ]}
      />,
    );
    expect(screen.getByText('Reflector')).toBeDefined();
    expect(screen.getByText('Logs')).toBeDefined();
    // React reports a repeated key through console.error.
    expect(errors).not.toHaveBeenCalled();
    errors.mockRestore();
  });

  it('exempts its backdrop and borderless input from the control scale', () => {
    render(<Host />);
    for (const control of [screen.getByRole('button'), screen.getByRole('combobox')]) {
      expect(control.hasAttribute('data-control-scale-exempt')).toBe(true);
    }
  });

  it('reports a navigation that fails', async () => {
    const failure = new Error('chunk');
    const onNavigateError = vi.fn();
    render(<Host navigate={() => Promise.reject(failure)} onNavigateError={onNavigateError} />);
    fireEvent.click(screen.getByText('Home'));
    await waitFor(() => expect(onNavigateError).toHaveBeenCalledWith(failure, '/'));
  });

  it('runs the shell and product actions it is given', () => {
    const onOpenSettings = vi.fn();
    const onOpenHelp = vi.fn();
    const onToggleTheme = vi.fn();
    const perform = vi.fn();
    render(
      <Host
        onOpenSettings={onOpenSettings}
        onOpenHelp={onOpenHelp}
        onToggleTheme={onToggleTheme}
        isDark={true}
        extraActions={[
          { id: 'lang', label: 'Español', hint: 'es', icon: House, perform },
          { id: 'plain', label: 'Plain', perform },
        ]}
      />,
    );
    expect(screen.queryByText('Switch to dark mode')).toBeNull();
    fireEvent.click(screen.getByText('Switch to light mode'));
    expect(onToggleTheme).toHaveBeenCalledOnce();
    act(() => {
      fireEvent.keyDown(document, { key: 'k', metaKey: true });
    });
    fireEvent.click(screen.getByText('Open settings'));
    act(() => {
      fireEvent.keyDown(document, { key: 'K', ctrlKey: true });
    });
    fireEvent.click(screen.getByText('Open help'));
    act(() => {
      fireEvent.keyDown(document, { key: 'k', ctrlKey: true });
    });
    fireEvent.click(screen.getByText('Español'));
    expect([onOpenSettings, onOpenHelp, perform].map((fn) => fn.mock.calls.length)).toEqual([
      1, 1, 1,
    ]);
  });

  it('offers dark mode in light and hides actions it was not given', () => {
    render(<Host onToggleTheme={() => undefined} />);
    expect(screen.getByText('Switch to dark mode')).toBeDefined();
    expect(screen.queryByText('Open settings')).toBeNull();
    expect(screen.queryByText('Open help')).toBeNull();
  });

  it('toggles on Cmd+K and clears the query on close', () => {
    render(<Host startOpen={false} />);
    act(() => {
      fireEvent.keyDown(document, { key: 'k', metaKey: true });
    });
    expect(isOpen()).toBe('true');
    fireEvent.change(screen.getByPlaceholderText('Type a command'), { target: { value: 'zzz' } });
    expect(screen.getByText('No matches')).toBeDefined();
    act(() => {
      fireEvent.keyDown(document, { key: 'k', metaKey: true });
    });
    expect(isOpen()).toBe('false');
    act(() => {
      fireEvent.keyDown(document, { key: 'k', metaKey: true });
    });
    expect((screen.getByPlaceholderText('Type a command') as HTMLInputElement).value).toBe('');
    fireEvent.click(screen.getByRole('button', { name: 'Close palette' }));
    expect(isOpen()).toBe('false');
  });

  it('leaves the shortcut to the shell when asked', () => {
    render(<Host startOpen={false} bindShortcut={false} />);
    act(() => {
      fireEvent.keyDown(document, { key: 'k', metaKey: true });
      fireEvent.keyDown(document, { key: 'j', metaKey: true });
    });
    expect(isOpen()).toBe('false');
  });

  it('ignores K without a modifier', () => {
    render(<Host startOpen={false} />);
    act(() => {
      fireEvent.keyDown(document, { key: 'k' });
    });
    expect(isOpen()).toBe('false');
  });
});

it('prints the headings in capitals and leaves the entries as they are written', () => {
  render(<Host onOpenHelp={() => undefined} />);
  expect(screen.getByText('Pages').className).toContain('uppercase');
  for (const entry of ['Home', 'Open help']) {
    expect(screen.getByText(entry).closest('.uppercase')).toBeNull();
  }
});

it('has no actions heading without an action', () => {
  render(<Host />);
  expect(screen.queryByText('Actions')).toBeNull();
});
