// Host-readiness report (roots readiness.Report): what the daemon's host still
// needs before the product can do its job, one row per item with the one
// action that resolves it. Items and copy are product policy.

/** An item's state. */
export type ReadinessState = 'ready' | 'missing' | 'approve' | 'consent';

/** Resolves an item; only the fields of its item's state are set. */
export interface ReadinessAction {
  /** approve, or procedure: the product's step-up-guarded REST route to post to. */
  route?: string;
  /** approve, or route: the product's step-up-guarded Connect procedure, `/pkg.Service/Method`. */
  procedure?: string;
  /** consent: the daemon host's OS (Go runtime.GOOS). */
  os?: string;
  /** consent: what the host's user does, in order. */
  steps?: string[];
  /** consent: OS settings link, sent only to a browser on the daemon's host. */
  deepLink?: string;
  /** missing: what the installer should have done. */
  installer?: string;
}

export interface ReadinessItem {
  id: string;
  state: ReadinessState;
  title: string;
  detail?: string;
  action?: ReadinessAction;
}

/** GET of a product's readiness route. */
export interface ReadinessReport {
  /** Every item is ready. */
  ready: boolean;
  items: ReadinessItem[];
}

/** What an approve item calls: exactly one of a REST route or a Connect procedure. */
export type ApproveTarget =
  | { route: string; procedure?: never }
  | { procedure: string; route?: never };

// A package-qualified service and a method; the dot keeps a REST route out.
const procedurePath = /^\/[A-Za-z_]\w*(\.[A-Za-z_]\w*)+\/[A-Za-z_]\w*$/;

/** The approve target of a validated approve item's action. */
export function approveTarget(action: ReadinessAction | undefined): ApproveTarget | undefined {
  if (action?.route !== undefined) return { route: action.route };
  if (action?.procedure !== undefined) return { procedure: action.procedure };
  return undefined;
}

const deepLinkSchemes = ['x-apple.systempreferences:', 'ms-settings:'];

function isString(v: unknown): v is string {
  return typeof v === 'string' && v !== '';
}

function isAction(state: unknown, value: unknown): boolean {
  if (state === 'ready') return value === undefined;
  if (typeof value !== 'object' || value === null) return false;
  const { route, procedure, os, steps, deepLink, installer } = value as Record<string, unknown>;
  switch (state) {
    case 'missing':
      return isString(installer);
    case 'approve':
      return route === undefined
        ? isString(procedure) && procedurePath.test(procedure)
        : procedure === undefined && isString(route) && route.startsWith('/api/');
    case 'consent':
      return (
        isString(os) &&
        Array.isArray(steps) &&
        steps.length > 0 &&
        steps.every(isString) &&
        (deepLink === undefined ||
          (isString(deepLink) && deepLinkSchemes.some((s) => deepLink.startsWith(s))))
      );
    default:
      return false;
  }
}

/** Validates one readiness item, its action against its state. */
export function isReadinessItem(value: unknown): value is ReadinessItem {
  if (typeof value !== 'object' || value === null) return false;
  const { id, state, title, detail, action } = value as Record<string, unknown>;
  return (
    isString(id) &&
    isString(title) &&
    (detail === undefined || typeof detail === 'string') &&
    isAction(state, action)
  );
}

/** Validates a readiness report. */
export function isReadinessReport(value: unknown): value is ReadinessReport {
  if (typeof value !== 'object' || value === null) return false;
  const { ready, items } = value as Record<string, unknown>;
  return typeof ready === 'boolean' && Array.isArray(items) && items.every(isReadinessItem);
}
