import { useEffect, useRef } from 'react';

/**
 * The latest value, read by effects that must run once per mount. The wizard
 * loads setup status once: a product that rebuilds its adapter when the new
 * session appears must not re-request status after the claim, which would
 * answer needsSetup: false and end the wizard early.
 */
export function useLatest<T>(value: T): { readonly current: T } {
  const ref = useRef(value);
  useEffect(() => {
    ref.current = value;
  });
  return ref;
}
