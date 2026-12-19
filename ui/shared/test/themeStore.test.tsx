import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createThemeStore, type ThemeStore, useTheme } from '../src/themeStore.js';

type ChangeListener = () => void;

/** A controllable prefers-color-scheme answer. */
function stubSystem(dark: boolean) {
  const listeners = new Set<ChangeListener>();
  const query = {
    matches: dark,
    addEventListener: (_: string, listener: ChangeListener) => listeners.add(listener),
    removeEventListener: (_: string, listener: ChangeListener) => listeners.delete(listener),
  };
  vi.stubGlobal(
    'matchMedia',
    vi.fn(() => query),
  );
  return {
    set(next: boolean) {
      query.matches = next;
      for (const listener of listeners) listener();
    },
    listeners,
  };
}

function Probe({ store }: { store: ThemeStore }) {
  const { theme, effectiveTheme, isDark, setTheme, toggleTheme } = useTheme(store);
  return (
    <>
      <output data-testid="state">{`${theme}/${effectiveTheme}/${isDark}`}</output>
      <button type="button" onClick={toggleTheme}>
        toggle
      </button>
      <button type="button" onClick={() => setTheme('system')}>
        system
      </button>
    </>
  );
}

beforeEach(() => {
  window.localStorage.clear();
  document.documentElement.classList.remove('dark');
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('createThemeStore', () => {
  it('follows the OS with nothing stored, live', () => {
    const system = stubSystem(true);
    const store = createThemeStore({ storageKey: 't' });
    render(<Probe store={store} />);
    expect(screen.getByTestId('state').textContent).toBe('system/dark/true');
    expect(document.documentElement.classList.contains('dark')).toBe(true);
    act(() => system.set(false));
    expect(screen.getByTestId('state').textContent).toBe('system/light/false');
    expect(document.documentElement.classList.contains('dark')).toBe(false);
  });

  it('toggles to the colour not on screen, persists it and shares it', () => {
    stubSystem(false);
    const store = createThemeStore({ storageKey: 't' });
    render(
      <>
        <Probe store={store} />
        <Probe store={store} />
      </>,
    );
    act(() => screen.getAllByText('toggle')[0]?.click());
    expect(window.localStorage.getItem('t')).toBe('dark');
    for (const state of screen.getAllByTestId('state')) {
      expect(state.textContent).toBe('dark/dark/true');
    }
    act(() => screen.getAllByText('system')[1]?.click());
    expect(screen.getAllByTestId('state')[0]?.textContent).toBe('system/light/false');
  });

  it('picks up another tab through the storage event', () => {
    stubSystem(false);
    const store = createThemeStore({ storageKey: 't' });
    render(<Probe store={store} />);
    act(() => {
      window.localStorage.setItem('t', 'dark');
      window.dispatchEvent(new StorageEvent('storage', { key: 't' }));
    });
    expect(screen.getByTestId('state').textContent).toBe('dark/dark/true');
  });

  it('ignores a stored value that is not a theme', () => {
    stubSystem(false);
    window.localStorage.setItem('t', 'sepia');
    const store = createThemeStore({ storageKey: 't' });
    render(<Probe store={store} />);
    expect(screen.getByTestId('state').textContent).toBe('system/light/false');
  });

  it('keeps the choice for the page when storage refuses, and reports it', () => {
    stubSystem(false);
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    const onStorageRefused = vi.fn();
    const store = createThemeStore({ storageKey: 't', onStorageRefused });
    render(<Probe store={store} />);
    act(() => screen.getByText('toggle').click());
    expect(screen.getByTestId('state').textContent).toBe('dark/dark/true');
    expect(onStorageRefused).toHaveBeenCalledWith('write', 't', expect.any(Error));
  });

  it('applies the stored theme before React mounts', () => {
    stubSystem(false);
    const { applyStoredTheme } = createThemeStore({ storageKey: 't' });
    window.localStorage.setItem('t', 'dark');
    applyStoredTheme();
    expect(document.documentElement.classList.contains('dark')).toBe(true);
    window.localStorage.setItem('t', 'system');
    applyStoredTheme();
    expect(document.documentElement.classList.contains('dark')).toBe(false);
  });

  it('reads light when the OS cannot be asked', () => {
    vi.stubGlobal('matchMedia', undefined);
    const store = createThemeStore({ storageKey: 't' });
    store.applyStoredTheme();
    expect(document.documentElement.classList.contains('dark')).toBe(false);
    render(<Probe store={store} />);
    expect(screen.getByTestId('state').textContent).toBe('system/light/false');
  });

  it('stays quiet about refused storage when the product does not ask', () => {
    stubSystem(false);
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    const store = createThemeStore({ storageKey: 't' });
    store.write('dark');
    expect(store.read()).toBe('dark');
  });
});
