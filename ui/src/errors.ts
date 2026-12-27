// Normalises every product's failure shape into one ApiError the interface can show.
import { clientMessages } from './clientMessages.js';

export type ApiErrorCode =
  | 'invalid_input'
  | 'config_invalid'
  | 'unauthenticated'
  | 'permission_denied'
  | 'interface_not_approved'
  | 'not_found'
  | 'interface_not_found'
  | 'conflict'
  | 'session_conflict'
  | 'address_conflict'
  | 'precondition'
  | 'interface_down'
  | 'rate_limited'
  | 'internal'
  | 'unreachable'
  | 'unavailable'
  | 'network'
  | 'aborted';

/** One finding behind a failure: the input at fault, when there is one, and why. */
export interface ApiErrorDetail {
  field?: string;
  reason: string;
  /** What the reason says, for wording it in the reader's language. */
  text?: ApiErrorText;
}

/**
 * Names the message for an interface that words it itself: a code for the cause
 * and the values in the sentence. For a code it does not know it shows
 * `message` and `hint`, which are always there. Values are not escaped.
 */
export interface ApiErrorText {
  code: string;
  values?: Readonly<Record<string, string | number>>;
}

export interface ApiError {
  code: ApiErrorCode;
  message: string;
  hint?: string;
  field?: string;
  /** One entry per offending input, when the server listed them. */
  details?: readonly ApiErrorDetail[];
  /** What the message says, for wording it in the reader's language. */
  text?: ApiErrorText;
  requestId?: string;
  /** Seconds. */
  retryAfter?: number;
  /** HTTP status when there was a response. */
  status?: number;
}

const API_ERROR_CODES: ReadonlySet<string> = new Set<ApiErrorCode>([
  'invalid_input',
  'config_invalid',
  'unauthenticated',
  'permission_denied',
  'interface_not_approved',
  'not_found',
  'interface_not_found',
  'conflict',
  'session_conflict',
  'address_conflict',
  'precondition',
  'interface_down',
  'rate_limited',
  'internal',
  'unreachable',
  'unavailable',
  'network',
  'aborted',
]);

// Codes a server may send; network and aborted exist only client-side.
const SERVER_CODES: ReadonlySet<string> = new Set(
  [...API_ERROR_CODES].filter((code) => code !== 'network' && code !== 'aborted'),
);

const CONNECT_CODES: Readonly<Record<number, ApiErrorCode>> = {
  3: 'invalid_input',
  16: 'unauthenticated',
  7: 'permission_denied',
  5: 'not_found',
  6: 'conflict',
  9: 'precondition',
  8: 'rate_limited',
  13: 'internal',
  14: 'unavailable',
};

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function text(value: unknown): string | undefined {
  return typeof value === 'string' && value !== '' ? value : undefined;
}

function isServerCode(value: unknown): value is ApiErrorCode {
  return typeof value === 'string' && SERVER_CODES.has(value);
}

function make(
  code: ApiErrorCode,
  message: string,
  extra: Omit<ApiError, 'code' | 'message'> = {},
): ApiError {
  const out: ApiError = { code, message };
  if (extra.hint !== undefined) out.hint = extra.hint;
  if (extra.field !== undefined) out.field = extra.field;
  if (extra.details !== undefined) out.details = extra.details;
  if (extra.text !== undefined) out.text = extra.text;
  if (extra.requestId !== undefined) out.requestId = extra.requestId;
  if (extra.retryAfter !== undefined) out.retryAfter = extra.retryAfter;
  if (extra.status !== undefined) out.status = extra.status;
  return out;
}

function codeFromStatus(status: number): ApiErrorCode {
  switch (status) {
    case 400:
      return 'invalid_input';
    case 401:
      return 'unauthenticated';
    case 403:
      return 'permission_denied';
    case 404:
      return 'not_found';
    case 409:
      return 'conflict';
    case 422:
      return 'precondition';
    case 429:
      return 'rate_limited';
    case 502:
    case 504:
      return 'unreachable';
    case 503:
      return 'unavailable';
  }
  return status >= 400 && status < 500 ? 'invalid_input' : 'internal';
}

// The server bounds the list (apierr.MaxDetails); a client keeps the same
// bound so a hostile body cannot flood the interface.
const MAX_DETAILS = 51;

/** Details as the server sent them ({field?, reason, text?}). Anything else is dropped. */
function detailsFrom(value: unknown): ApiErrorDetail[] | undefined {
  if (!Array.isArray(value)) return undefined;
  const out: ApiErrorDetail[] = [];
  for (const entry of value.slice(0, MAX_DETAILS)) {
    if (!isRecord(entry)) continue;
    const reason = text(entry.reason);
    if (reason === undefined) continue;
    const field = text(entry.field);
    const named = namedText(entry.text);
    out.push({
      ...(field === undefined ? {} : { field }),
      reason,
      ...(named === undefined ? {} : { text: named }),
    });
  }
  return out.length > 0 ? out : undefined;
}

/** The text as the server sent it; one with an unusable part is dropped whole. */
function namedText(value: unknown): ApiErrorText | undefined {
  if (!isRecord(value)) return undefined;
  const code = text(value.code);
  if (code === undefined) return undefined;
  if (value.values === undefined) return { code };
  if (!isRecord(value.values)) return undefined;
  const values: Record<string, string | number> = {};
  for (const [name, entry] of Object.entries(value.values)) {
    if (typeof entry !== 'string' && typeof entry !== 'number') return undefined;
    values[name] = entry;
  }
  return { code, values };
}

function retryAfterSeconds(value: unknown): number | undefined {
  if (typeof value === 'number') return Number.isFinite(value) && value >= 0 ? value : undefined;
  return typeof value === 'string' && /^\d+$/.test(value) ? Number(value) : undefined;
}

interface ConnectLike {
  code: number;
  rawMessage: string;
  metadata: Headers | undefined;
}

function asConnect(err: unknown): ConnectLike | undefined {
  if (!(err instanceof Error)) return undefined;
  const { code, rawMessage, metadata } = err as Error & Record<string, unknown>;
  if (typeof code !== 'number' || typeof rawMessage !== 'string') return undefined;
  const hasHeaders = metadata instanceof Headers;
  if (err.name !== 'ConnectError' && !hasHeaders) return undefined;
  return { code, rawMessage, metadata: hasHeaders ? metadata : undefined };
}

function msnErrorHeader(metadata: Headers | undefined): Record<string, unknown> {
  const raw = metadata?.get('Msn-Error');
  if (raw === null || raw === undefined) return {};
  try {
    const parsed: unknown = JSON.parse(decodeURIComponent(raw));
    return isRecord(parsed) ? parsed : {};
  } catch {
    return {};
  }
}

function fromConnect(err: ConnectLike): ApiError {
  const meta = msnErrorHeader(err.metadata);
  const code = isServerCode(meta.code) ? meta.code : (CONNECT_CODES[err.code] ?? 'internal');
  const extra: Omit<ApiError, 'code' | 'message'> = {};
  const hint = text(meta.hint);
  const field = text(meta.field);
  const details = detailsFrom(meta.details);
  if (details !== undefined) extra.details = details;
  const named = namedText(meta.text);
  if (named !== undefined) extra.text = named;
  const requestId = text(meta.requestId);
  const retryAfter = retryAfterSeconds(meta.retryAfter);
  if (hint !== undefined) extra.hint = hint;
  if (field !== undefined) extra.field = field;
  if (requestId !== undefined) extra.requestId = requestId;
  if (retryAfter !== undefined) extra.retryAfter = retryAfter;
  return make(code, err.rawMessage, extra);
}

function isApiError(value: unknown): value is ApiError {
  return (
    isRecord(value) &&
    typeof value.code === 'string' &&
    API_ERROR_CODES.has(value.code) &&
    typeof value.message === 'string'
  );
}

export function toApiError(err: unknown): ApiError {
  const connect = asConnect(err);
  if (connect) return fromConnect(connect);
  if (isApiError(err)) return err;
  const say = clientMessages();
  if (err instanceof Error && err.name === 'AbortError') {
    return make('aborted', say.aborted);
  }
  if (err instanceof TypeError) {
    return make('network', say.network, { hint: say.networkHint });
  }
  return make('internal', say.internal, { hint: say.internalHint });
}

export function apiErrorFromBody(
  status: number,
  body: unknown,
  headers?: Headers,
  statusText?: string,
): ApiError {
  const requestId =
    (isRecord(body) ? text(body.requestId) : undefined) ?? text(headers?.get('X-Request-ID'));
  const message = isRecord(body) ? text(body.message) : undefined;
  if (message === undefined) {
    const say = clientMessages();
    const named = statusText ? `${status} ${statusText}` : `${status}`;
    return make(codeFromStatus(status), say.noDetails(named), {
      hint: requestId ? say.logLineHint(requestId) : say.logHint,
      ...(requestId ? { requestId } : {}),
      status,
    });
  }
  const record = body as Record<string, unknown>;
  const extra: Omit<ApiError, 'code' | 'message'> = { status };
  const hint = text(record.hint);
  const field = text(record.field);
  const details = detailsFrom(record.details);
  if (details !== undefined) extra.details = details;
  const named = namedText(record.text);
  if (named !== undefined) extra.text = named;
  const retryAfter =
    retryAfterSeconds(record.retryAfter) ?? retryAfterSeconds(headers?.get('Retry-After'));
  if (hint !== undefined) extra.hint = hint;
  if (field !== undefined) extra.field = field;
  if (requestId !== undefined) extra.requestId = requestId;
  if (retryAfter !== undefined) extra.retryAfter = retryAfter;
  return make(isServerCode(record.code) ? record.code : codeFromStatus(status), message, extra);
}

export async function responseToApiError(res: Response): Promise<ApiError> {
  let body: unknown;
  try {
    body = JSON.parse(await res.text());
  } catch {
    body = undefined;
  }
  return apiErrorFromBody(res.status, body, res.headers, res.statusText);
}
