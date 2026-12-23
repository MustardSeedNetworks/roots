// The auth gate: probes setup and session state, then shows first-run setup,
// the signed-out screens (sign-in, file recovery, passkey recovery) or the
// app. The product renders each screen; the gate owns which one is showing
// and the transitions between them.
import { Alert } from '@mustardseednetworks/ui-shared/Alert';
import { Button } from '@mustardseednetworks/ui-shared/Button';
import { PageLoader } from '@mustardseednetworks/ui-shared/PageLoader';
import {
  createContext,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
} from 'react';
import { type ApiError, toApiError } from '../errors.js';
import type { AuthGateAdapter, AuthGateCopy, GateState } from './adapter.js';

/** Which signed-out screen is showing. */
export type SignedOutView = 'sign-in' | 'file-recovery' | 'passkey-recovery';

export interface SignedOutNavigation {
  /** Re-probe: the session was established, or setup finished. */
  recheck(): void;
  show(view: SignedOutView): void;
}

export interface AuthGateProps {
  adapter: AuthGateAdapter;
  /** First-run setup; call `recheck` once it ends. */
  renderSetup(recheck: () => void): ReactNode;
  /** One signed-out screen; `view` starts at `sign-in` after each probe. */
  renderSignedOut(view: SignedOutView, navigation: SignedOutNavigation): ReactNode;
  /** The signed-in app. It reaches the gate through `useAuthGate`. */
  children: ReactNode;
}

export interface AuthGateContextValue {
  /** Re-probe, after a sign-out or a request refused for want of a session. */
  recheck(): void;
}

const AuthGateContext = createContext<AuthGateContextValue | null>(null);

/** The enclosing gate. Throws outside one: a signed-in screen always has a gate. */
export function useAuthGate(): AuthGateContextValue {
  const gate = useContext(AuthGateContext);
  if (gate === null) throw new Error('useAuthGate must be used inside an AuthGate');
  return gate;
}

type Probe =
  | { kind: 'checking' }
  | { kind: 'failed'; error: ApiError }
  | { kind: 'ready'; state: GateState };

/** Why the probe failed: a server that answered is not one that is out of reach. */
function ProbeFailure({ error, copy }: { error: ApiError; copy: AuthGateCopy }) {
  if (error.code === 'network' || error.code === 'unreachable') return copy.unreachable;
  if (error.code === 'rate_limited') return copy.rateLimited(error.retryAfter);
  return (
    <>
      <p>{error.message}</p>
      {error.hint ? <p>{error.hint}</p> : null}
    </>
  );
}

export function AuthGate(props: AuthGateProps) {
  // Each recheck remounts the gate, so a fresh probe runs and the signed-out
  // view starts again at sign-in.
  const [generation, setGeneration] = useState(0);
  const recheck = useCallback(() => setGeneration((n) => n + 1), []);
  return <Gate key={generation} {...props} recheck={recheck} />;
}

function Gate({
  adapter,
  renderSetup,
  renderSignedOut,
  children,
  recheck,
}: AuthGateProps & { recheck(): void }) {
  const { copy, testIds: ids } = adapter;
  const [probe, setProbe] = useState<Probe>({ kind: 'checking' });
  const [view, setView] = useState<SignedOutView>('sign-in');

  useEffect(() => {
    const controller = new AbortController();
    adapter.probe(controller.signal).then(
      (state) => setProbe({ kind: 'ready', state }),
      (err: unknown) => {
        const error = toApiError(err);
        if (error.code !== 'aborted') setProbe({ kind: 'failed', error });
      },
    );
    return () => controller.abort();
  }, [adapter]);

  const context = useMemo<AuthGateContextValue>(() => ({ recheck }), [recheck]);
  const navigation = useMemo<SignedOutNavigation>(() => ({ recheck, show: setView }), [recheck]);

  if (probe.kind === 'checking') {
    return (
      <div data-testid={ids.checking} className="flex min-h-screen items-center justify-center">
        <PageLoader label={copy.checking} />
      </div>
    );
  }
  if (probe.kind === 'failed') {
    return (
      <main className="mx-auto flex min-h-screen w-full max-w-md flex-col justify-center gap-3 p-4">
        <Alert tone="error" data-testid={ids.unreachable}>
          <ProbeFailure error={probe.error} copy={copy} />
        </Alert>
        <div>
          <Button variant="primary" onClick={recheck} data-testid={ids.retry}>
            {copy.retry}
          </Button>
        </div>
      </main>
    );
  }
  if (probe.state === 'setup') return <>{renderSetup(recheck)}</>;
  if (probe.state === 'signed-out') return <>{renderSignedOut(view, navigation)}</>;
  return <AuthGateContext.Provider value={context}>{children}</AuthGateContext.Provider>;
}
