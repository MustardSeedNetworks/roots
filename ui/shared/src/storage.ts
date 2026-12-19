/**
 * localStorage that never throws. A browser with site data blocked throws on
 * every read and write rather than returning null, and a full quota throws on
 * write; either would take a whole page down from a remembered preference.
 *
 * How a refusal is reported is the product's call (its own logger), so the
 * product builds its pair once and every caller imports that.
 */

export type StorageAccess = 'read' | 'write';

/** Told about each refused read or write. The value is still answered for. */
export type StorageRefused = (access: StorageAccess, key: string, error: unknown) => void;

export interface SafeStorage {
  /** The stored value, or null when nothing is stored or storage refused. */
  getItem: (key: string) => string | null;
  /** Whether the value was stored; false means it lasts this visit only. */
  setItem: (key: string, value: string) => boolean;
}

export function createSafeStorage(onRefused: StorageRefused): SafeStorage {
  return {
    getItem(key) {
      try {
        return window.localStorage.getItem(key);
      } catch (error) {
        onRefused('read', key, error);
        return null;
      }
    },
    setItem(key, value) {
      try {
        window.localStorage.setItem(key, value);
        return true;
      } catch (error) {
        onRefused('write', key, error);
        return false;
      }
    },
  };
}
