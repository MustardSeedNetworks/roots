import { describe, expect, it } from 'vitest';
import { createProcessGuard, installProcessGuard } from '../src/test/processGuard.js';

// This file leaves the real process alone, so the installed guard must stay quiet.
installProcessGuard();

function fakeProcess(): { env: Record<string, string>; hrtime: () => number } {
  return { env: { TZ: 'UTC', HOME: '/h' }, hrtime: () => 0 };
}

describe('process guard', () => {
  it('says nothing when a file put everything back', () => {
    const target = fakeProcess();
    const guard = createProcessGuard(target);
    target.env.TZ = 'Asia/Tokyo';
    target.env.TZ = 'UTC';
    expect(guard.assert).not.toThrow();
  });

  it('names what was changed, added and removed, and undoes all of it', () => {
    const target = fakeProcess();
    const { hrtime } = target;
    const guard = createProcessGuard(target);
    target.env.TZ = 'Asia/Tokyo';
    target.env.ADDED = '1';
    delete target.env.HOME;
    target.hrtime = () => 1;

    expect(guard.assert).toThrow(
      'This file changed process.hrtime, process.env.TZ, process.env.HOME, process.env.ADDED and did not put it back',
    );
    expect(target.env).toEqual({ TZ: 'UTC', HOME: '/h' });
    expect(target.hrtime).toBe(hrtime);
    expect(guard.assert).not.toThrow();
  });
});
