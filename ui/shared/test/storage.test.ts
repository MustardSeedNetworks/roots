import { afterEach, describe, expect, it, vi } from 'vitest';
import { createSafeStorage } from '../src/storage.js';

afterEach(() => {
  vi.restoreAllMocks();
  window.localStorage.clear();
});

describe('createSafeStorage', () => {
  it('reads and writes through to localStorage', () => {
    const onRefused = vi.fn();
    const storage = createSafeStorage(onRefused);
    expect(storage.getItem('k')).toBeNull();
    expect(storage.setItem('k', 'v')).toBe(true);
    expect(storage.getItem('k')).toBe('v');
    expect(onRefused).not.toHaveBeenCalled();
  });

  it('answers null and reports a refused read', () => {
    const refusal = new DOMException('blocked', 'SecurityError');
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw refusal;
    });
    const onRefused = vi.fn();
    expect(createSafeStorage(onRefused).getItem('k')).toBeNull();
    expect(onRefused).toHaveBeenCalledWith('read', 'k', refusal);
  });

  it('answers false and reports a refused write', () => {
    const quota = new DOMException('full', 'QuotaExceededError');
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw quota;
    });
    const onRefused = vi.fn();
    expect(createSafeStorage(onRefused).setItem('k', 'v')).toBe(false);
    expect(onRefused).toHaveBeenCalledWith('write', 'k', quota);
  });
});
