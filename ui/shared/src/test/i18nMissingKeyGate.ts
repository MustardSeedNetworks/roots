/**
 * Turns every test into a missing-key detector. i18next renders the key itself
 * when a lookup misses, so `settings.mode.reflector` would ship as visible UI
 * text; the gate records each miss and fails the test that provoked it.
 *
 * It uses missingKeyHandler rather than the `missingKey` event because only the
 * handler is told whether a defaultValue was supplied. A lookup with an
 * explicit default is a deliberate optional read, not a defect, and a gate that
 * reports those on its first run is one people learn to ignore.
 */
import { afterEach, beforeEach } from 'vitest';

type MissingKeyHandler = (
  lngs: readonly string[],
  ns: string,
  key: string,
  fallbackValue: string,
  updateMissing: boolean,
  options?: { defaultValue?: unknown },
) => void;

/** The slice of an i18next instance the gate configures. */
export interface MissingKeySource {
  options: { saveMissing?: boolean; missingKeyHandler?: false | MissingKeyHandler };
}

export interface MissingKeyGateOptions {
  /** `namespace:key` entries that may miss, each with a reason beside the call. */
  ignore?: readonly string[];
}

export interface MissingKeyGate {
  /** Forgets earlier misses, so one test is never blamed for another's. */
  clear: () => void;
  /** Throws listing every miss since the last clear, then clears. */
  assert: () => void;
}

export function createMissingKeyGate(
  i18n: MissingKeySource,
  { ignore = [] }: MissingKeyGateOptions = {},
): MissingKeyGate {
  const ignored = new Set(ignore);
  const missed = new Set<string>();
  i18n.options.saveMissing = true;
  i18n.options.missingKeyHandler = (_lngs, ns, key, _fallback, _update, options) => {
    const id = `${ns}:${key}`;
    if (options?.defaultValue === undefined && !ignored.has(id)) missed.add(id);
  };
  const clear = () => missed.clear();
  return {
    clear,
    assert: () => {
      if (missed.size === 0) return;
      const keys = [...missed].sort((a, b) => a.localeCompare(b));
      clear();
      throw new Error(
        `i18n key(s) did not resolve and would render raw in the UI:\n  ${keys.join('\n  ')}\n` +
          'Add the key to the locale files, or pass a defaultValue if the lookup is optional.',
      );
    },
  };
}

/** Installs the gate for every test in the calling scope. */
export function installMissingKeyGate(
  i18n: MissingKeySource,
  options?: MissingKeyGateOptions,
): MissingKeyGate {
  const gate = createMissingKeyGate(i18n, options);
  beforeEach(gate.clear);
  afterEach(gate.assert);
  return gate;
}
