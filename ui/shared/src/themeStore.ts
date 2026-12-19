/**
 * The light/dark/system theme every product shares.
 *
 * One store per product, many readers: the rail's quick toggle and the
 * Settings control read the same state through `useSyncExternalStore`, so a
 * change in one is on screen in the other in the same frame, and another tab's
 * change arrives through the `storage` event. The theme is the `dark` class on
 * the document element, which `theme.css` and each product's stylesheet key
 * off.
 *
 * With nothing stored the theme is `system` (fleet decision 2026-09-15: OS
 * default plus a persisted toggle). The choice is per-browser localStorage on
 * purpose, not the settings API: a choice made on a laptop in a dim IDF should
 * not follow the operator to a bright office monitor. A browser that refuses
 * storage keeps the choice for the page.
 */
import { useCallback, useEffect, useSyncExternalStore } from 'react';
import { createSafeStorage, type StorageRefused } from './storage.js';

/** What the operator chose: an explicit colour, or whatever the OS says. */
export type Theme = 'light' | 'dark' | 'system';

export type EffectiveTheme = 'light' | 'dark';

export interface ThemeState {
  theme: Theme;
  effectiveTheme: EffectiveTheme;
  setTheme: (next: Theme) => void;
  toggleTheme: () => void;
  isDark: boolean;
}

export interface ThemeStoreOptions {
  /** The localStorage key, e.g. `seed-theme`. */
  storageKey: string;
  /** Told when storage refuses a read or write. */
  onStorageRefused?: StorageRefused;
}

export interface ThemeStore {
  /** Calls `listener` on any change, in this tab or another. */
  subscribe: (listener: () => void) => () => void;
  /** The stored choice; `system` when nothing usable is stored. */
  read: () => Theme;
  write: (next: Theme) => void;
  /**
   * Puts the stored (or OS) theme on the document before React mounts, so the
   * sign-in screen above the shell is themed too and no load flashes the wrong
   * palette. Call once in main.tsx before `createRoot`.
   */
  applyStoredTheme: () => void;
}

const DARK_QUERY = '(prefers-color-scheme: dark)';

function isTheme(value: string | null): value is Theme {
  return value === 'light' || value === 'dark' || value === 'system';
}

/** What the OS reports now. Light when it cannot be asked. */
function systemTheme(): EffectiveTheme {
  return window.matchMedia?.(DARK_QUERY).matches ? 'dark' : 'light';
}

function subscribeSystemTheme(listener: () => void): () => void {
  const query = window.matchMedia?.(DARK_QUERY);
  query?.addEventListener('change', listener);
  return () => query?.removeEventListener('change', listener);
}

function applyTheme(effective: EffectiveTheme): void {
  document.documentElement.classList.toggle('dark', effective === 'dark');
}

export function createThemeStore({
  storageKey,
  onStorageRefused = () => undefined,
}: ThemeStoreOptions): ThemeStore {
  const storage = createSafeStorage(onStorageRefused);
  const listeners = new Set<() => void>();
  // Held only when storage refuses a write, so the choice lasts the page.
  let unpersisted: Theme | null = null;

  function readTheme(): Theme {
    const stored = storage.getItem(storageKey);
    if (isTheme(stored)) return stored;
    return unpersisted ?? 'system';
  }

  function writeTheme(next: Theme): void {
    unpersisted = storage.setItem(storageKey, next) ? null : next;
    for (const listener of listeners) listener();
  }

  function subscribe(listener: () => void): () => void {
    listeners.add(listener);
    window.addEventListener('storage', listener);
    return () => {
      listeners.delete(listener);
      window.removeEventListener('storage', listener);
    };
  }

  function applyStoredTheme(): void {
    const stored = readTheme();
    applyTheme(stored === 'system' ? systemTheme() : stored);
  }

  return { subscribe, read: readTheme, write: writeTheme, applyStoredTheme };
}

/** The product's theme; the product exports `() => useTheme(itsStore)`. */
export function useTheme(store: ThemeStore): ThemeState {
  const theme = useSyncExternalStore(store.subscribe, store.read);
  const system = useSyncExternalStore(subscribeSystemTheme, systemTheme);
  const effectiveTheme = theme === 'system' ? system : theme;

  // The quick toggle is always an explicit choice: it resolves `system` to
  // whichever colour is not on screen. Settings is where `system` is chosen.
  const toggleTheme = useCallback(() => {
    store.write(effectiveTheme === 'dark' ? 'light' : 'dark');
  }, [store, effectiveTheme]);

  useEffect(() => {
    applyTheme(effectiveTheme);
  }, [effectiveTheme]);

  return {
    theme,
    effectiveTheme,
    setTheme: store.write,
    toggleTheme,
    isDark: effectiveTheme === 'dark',
  };
}
