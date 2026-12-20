import { expect, test } from 'vitest';
import {
  isPasskeyRecoveryGrant,
  isRecoveryStatus,
  isSetupStatus,
  isUpdatesChoice,
  takeSetupCode,
} from '../src/firstrun.js';

const step = {
  file: '/var/lib/seed/setup/setup-code',
  command: 'sudo -u seed cat /x',
  shell: 'posix',
};

test.each([
  { needsSetup: false },
  {
    needsSetup: true,
    defaultUsername: 'admin',
    setupCodeStep: step,
    expiresAt: '2026-12-17T10:15:00Z',
    defaultUpdates: 'on',
  },
])('accepts setup status %j', (status) => {
  expect(isSetupStatus(status)).toBe(true);
});

test.each([
  null,
  {},
  { needsSetup: 'yes' },
  { needsSetup: true, defaultUsername: 1 },
  { needsSetup: true, setupCodeStep: { file: '/x' } },
  { needsSetup: true, expiresAt: 'soon' },
  { needsSetup: true, defaultUpdates: 'automatic' },
])('rejects setup status %j', (status) => {
  expect(isSetupStatus(status)).toBe(false);
});

test.each([
  ['on', true],
  ['off', true],
  ['', false],
  ['On', false],
  [true, false],
  [undefined, false],
])('isUpdatesChoice(%j) is %s', (value, want) => {
  expect(isUpdatesChoice(value)).toBe(want);
});

test.each([
  { active: false, triggerStep: step },
  { active: true, triggerStep: step, tokenStep: step, expiresAt: '2026-12-17T10:15:00Z' },
])('accepts recovery status %j', (status) => {
  expect(isRecoveryStatus(status)).toBe(true);
});

test.each([
  null,
  { active: 'no' },
  { active: true, tokenStep: 'sudo cat /x' },
  { active: true, expiresAt: 42 },
])('rejects recovery status %j', (status) => {
  expect(isRecoveryStatus(status)).toBe(false);
});

function page(hash: string) {
  const calls: Array<{ state: unknown; url: string | URL | null | undefined }> = [];
  const state = { from: 'router' };
  const history = {
    state,
    replaceState(s: unknown, _unused: string, url?: string | URL | null) {
      calls.push({ state: s, url });
    },
  };
  return { location: { hash, pathname: '/setup', search: '?lang=en' }, history, calls, state };
}

test('takeSetupCode reads the code and clears it from the URL', () => {
  const p = page('#code=ABCDEFGHJKLMNPQRSTUV');
  expect(takeSetupCode(p.location, p.history)).toBe('ABCDEFGHJKLMNPQRSTUV');
  expect(p.calls).toEqual([{ state: p.state, url: '/setup?lang=en' }]);
});

test('takeSetupCode clears an empty code but returns none', () => {
  const p = page('#code=');
  expect(takeSetupCode(p.location, p.history)).toBeUndefined();
  expect(p.calls).toHaveLength(1);
});

test.each(['', '#', '#other=1'])('takeSetupCode leaves a URL without a code alone (%j)', (hash) => {
  const p = page(hash);
  expect(takeSetupCode(p.location, p.history)).toBeUndefined();
  expect(p.calls).toHaveLength(0);
});

test.each([
  [{ grant: 'g', expiresAt: '2026-12-19T12:00:00Z' }, true],
  [{ grant: '', expiresAt: '2026-12-19T12:00:00Z' }, false],
  [{ grant: 'g' }, false],
  [{ grant: 'g', expiresAt: 'soon' }, false],
  [null, false],
])('isPasskeyRecoveryGrant(%j) is %s', (value, want) => {
  expect(isPasskeyRecoveryGrant(value)).toBe(want);
});
