/**
 * Fails a test file that leaves Node's process changed, and undoes the change.
 *
 * With Vitest's `vmThreads` pool, files share a worker. Each has a window,
 * globals and modules of its own, but `process` is the worker's, so an
 * environment variable or time zone one file leaves there reaches the next. A
 * file that ends with fake timers running does it too: they replace
 * `process.hrtime`.
 *
 * Call installProcessGuard() once from the Vitest setup file. A Node module
 * patched by hand, `fs.readFile = ...`, also outlives its file and is not
 * covered; use vi.spyOn and restore it.
 */
import { afterAll } from 'vitest';

export interface ProcessGuard {
  /** Undoes every change since the guard was made, then throws naming them. */
  assert: () => void;
}

/** `target` is Node's process outside this module's own tests. */
export function createProcessGuard(target: { env: object } = process): ProcessGuard {
  const parts = [
    { name: 'process', object: target },
    { name: 'process.env', object: target.env },
  ].map((part) => ({ ...part, before: ownProperties(part.object) }));
  return {
    assert: () => {
      const left: string[] = [];
      for (const { name, object, before } of parts) {
        const now = ownProperties(object);
        for (const key of new Set([...before.keys(), ...now.keys()])) {
          const was = before.get(key);
          if (was && Object.is(was.value, now.get(key)?.value)) continue;
          left.push(`${name}.${key}`);
          if (was) Object.defineProperty(object, key, was);
          else Reflect.deleteProperty(object, key);
        }
      }
      if (left.length > 0) {
        throw new Error(`This file changed ${left.join(', ')} and did not put it back`);
      }
    },
  };
}

export function installProcessGuard(): void {
  const guard = createProcessGuard();
  afterAll(guard.assert);
}

function ownProperties(object: object): Map<string, PropertyDescriptor> {
  return new Map(Object.entries(Object.getOwnPropertyDescriptors(object)));
}
