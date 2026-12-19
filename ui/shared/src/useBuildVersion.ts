/**
 * The running daemon's build metadata, from the unauthenticated /__version
 * endpoint every product serves (the Universal Build Contract's lowercase
 * keys), so the rail shows the version actually serving the page rather than
 * the one the bundle was built beside.
 *
 * It starts from a "dev" descriptor, which is what the Vite dev server leaves
 * in place (its SPA fallback answers /__version with a page), so callers render
 * without a loading state. A request that gets no answer or a refusal reads
 * "unknown": a daemon that cannot say what it runs must not pass for a
 * development build.
 */
import { useEffect, useState } from 'react';

export interface BuildVersion {
  version: string;
  commit: string;
  buildTime: string;
  uiBuildHash: string;
}

/** Asks for /__version. A product passes its own fetch wrapper when it has one. */
export type VersionRequest = (signal: AbortSignal) => Promise<Response>;

export const DEV_BUILD: BuildVersion = {
  version: 'dev',
  commit: 'unknown',
  buildTime: 'unknown',
  uiBuildHash: '',
};

export const UNKNOWN_BUILD: BuildVersion = { ...DEV_BUILD, version: 'unknown' };

export const requestVersion: VersionRequest = (signal) =>
  fetch('/__version', { cache: 'no-store', headers: { Accept: 'application/json' }, signal });

function isBuildVersion(value: unknown): value is BuildVersion {
  if (typeof value !== 'object' || value === null) return false;
  const candidate = value as Record<string, unknown>;
  return (
    typeof candidate.version === 'string' &&
    typeof candidate.commit === 'string' &&
    typeof candidate.buildTime === 'string' &&
    typeof candidate.uiBuildHash === 'string'
  );
}

/** Build metadata from a /__version body, or the dev descriptor for anything else. */
export function parseBuildVersion(text: string): BuildVersion {
  let body: unknown;
  try {
    body = JSON.parse(text);
  } catch {
    return DEV_BUILD;
  }
  return isBuildVersion(body) ? body : DEV_BUILD;
}

/** Fetches once on mount. `request` must be stable (a module-level function). */
export function useBuildVersion(request: VersionRequest = requestVersion): BuildVersion {
  const [build, setBuild] = useState<BuildVersion>(DEV_BUILD);

  useEffect(() => {
    const controller = new AbortController();
    request(controller.signal)
      .then(async (response) =>
        response.ok ? parseBuildVersion(await response.text()) : UNKNOWN_BUILD,
      )
      .then(
        (version) => {
          if (!controller.signal.aborted) setBuild(version);
        },
        () => {
          if (!controller.signal.aborted) setBuild(UNKNOWN_BUILD);
        },
      );
    return () => controller.abort();
  }, [request]);

  return build;
}
