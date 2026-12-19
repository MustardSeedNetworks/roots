import { mkdirSync, mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import type { BrowserContext } from '@playwright/test';
import { describe, expect, it, vi } from 'vitest';
import { runPhoneWidthSetup } from '../src/e2e/phoneWidth.js';

interface Calls {
  launched: number;
  contextOptions: unknown;
  storageState: unknown;
  closed: number;
}

/** A gate install whose `playwright` records what the setup did with it. */
function gateModules(): { NODE_PATH: string; calls: Calls } {
  const root = mkdtempSync(join(tmpdir(), 'phone-width-gate-'));
  const pkg = join(root, 'node_modules', 'playwright');
  mkdirSync(pkg, { recursive: true });
  writeFileSync(
    join(pkg, 'index.js'),
    `const calls = (globalThis.__phoneWidthCalls = { launched: 0, closed: 0 });
module.exports.chromium = {
  launch: async () => {
    calls.launched++;
    return {
      newContext: async (options) => {
        calls.contextOptions = options;
        return { storageState: async (o) => { calls.storageState = o; } };
      },
      close: async () => { calls.closed++; },
    };
  },
};`,
  );
  writeFileSync(join(pkg, 'package.json'), '{"name":"playwright","main":"index.js"}');
  return {
    NODE_PATH: join(root, 'node_modules'),
    get calls() {
      return (globalThis as unknown as { __phoneWidthCalls: Calls }).__phoneWidthCalls;
    },
  };
}

describe('runPhoneWidthSetup', () => {
  it('signs in with the gate playwright, persists the session and closes', async () => {
    const gate = gateModules();
    const signIn = vi.fn((_context: BrowserContext) => Promise.resolve());
    await runPhoneWidthSetup(signIn, {
      BASE_URL: 'https://127.0.0.1:8446',
      STORAGE_STATE: '/tmp/state.json',
      NODE_PATH: gate.NODE_PATH,
    });
    expect(signIn).toHaveBeenCalledTimes(1);
    expect(gate.calls).toEqual({
      launched: 1,
      closed: 1,
      contextOptions: { baseURL: 'https://127.0.0.1:8446', ignoreHTTPSErrors: true },
      storageState: { path: '/tmp/state.json' },
    });
  });

  it('closes the browser when sign-in fails, without persisting', async () => {
    const gate = gateModules();
    await expect(
      runPhoneWidthSetup(() => Promise.reject(new Error('refused')), {
        BASE_URL: 'https://127.0.0.1:8446',
        STORAGE_STATE: '/tmp/state.json',
        NODE_PATH: gate.NODE_PATH,
      }),
    ).rejects.toThrow('refused');
    expect(gate.calls.closed).toBe(1);
    expect(gate.calls.storageState).toBeUndefined();
  });

  it('refuses to start without its environment', async () => {
    await expect(runPhoneWidthSetup(vi.fn(), {})).rejects.toThrow(
      'BASE_URL, STORAGE_STATE and NODE_PATH are required',
    );
    await expect(runPhoneWidthSetup(vi.fn())).rejects.toThrow(/required/);
  });
});
