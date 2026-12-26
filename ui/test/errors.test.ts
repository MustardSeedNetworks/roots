import { describe, expect, test } from 'vitest';
import { type ApiError, apiErrorFromBody, responseToApiError, toApiError } from '../src/errors.js';

interface FakeConnect extends Error {
  code: number;
  rawMessage: string;
  metadata: Headers;
}

function connectError(code: number, rawMessage: string, header?: string): FakeConnect {
  const metadata = new Headers();
  if (header !== undefined) metadata.set('Msn-Error', header);
  const err = new Error(`[some_code] ${rawMessage}`) as FakeConnect;
  err.name = 'ConnectError';
  err.code = code;
  err.rawMessage = rawMessage;
  err.metadata = metadata;
  return err;
}

const enc = (value: unknown): string => encodeURIComponent(JSON.stringify(value));

describe('toApiError: Connect errors', () => {
  test('reads code, hint, field, requestId and retryAfter from Msn-Error', () => {
    const err = connectError(
      8,
      'Too many sign-in attempts.',
      enc({
        code: 'rate_limited',
        hint: 'Wait, then retry.',
        field: 'password',
        requestId: 'R1',
        retryAfter: 30,
      }),
    );
    expect(toApiError(err)).toEqual({
      code: 'rate_limited',
      message: 'Too many sign-in attempts.',
      hint: 'Wait, then retry.',
      field: 'password',
      requestId: 'R1',
      retryAfter: 30,
    });
  });

  test('header code wins over the Connect code (niac-specific codes)', () => {
    const err = connectError(
      5,
      'Interface feth0 does not exist.',
      enc({ code: 'interface_not_found' }),
    );
    expect(toApiError(err).code).toBe('interface_not_found');
  });

  test('header with an unknown code and a bad-typed extras falls back to the Connect code', () => {
    const err = connectError(
      7,
      'No.',
      enc({ code: 'nope', hint: 4, field: 4, requestId: 4, retryAfter: 'x' }),
    );
    expect(toApiError(err)).toEqual({ code: 'permission_denied', message: 'No.' });
  });

  test.each([
    [3, 'invalid_input'],
    [16, 'unauthenticated'],
    [7, 'permission_denied'],
    [5, 'not_found'],
    [6, 'conflict'],
    [9, 'precondition'],
    [8, 'rate_limited'],
    [13, 'internal'],
    [14, 'unavailable'],
    [99, 'internal'],
  ])('without the header, Connect code %i derives %s', (code, expected) => {
    expect(toApiError(connectError(code, 'msg'))).toEqual({ code: expected, message: 'msg' });
  });

  test.each([
    ['not json', encodeURIComponent('{oops')],
    ['bad percent-encoding', '%E0%A4%A'],
    ['json that is not an object', enc('text')],
    ['json null', enc(null)],
  ])(
    'malformed Msn-Error (%s) falls back to the Connect code without throwing',
    (_name, header) => {
      expect(toApiError(connectError(5, 'gone', header))).toEqual({
        code: 'not_found',
        message: 'gone',
      });
    },
  );

  test('uses rawMessage, never the prefixed message', () => {
    expect(toApiError(connectError(5, 'gone')).message).toBe('gone');
  });

  test('duck-types a ConnectError by shape when the name differs', () => {
    const err = new Error('[not_found] gone') as FakeConnect;
    err.code = 5;
    err.rawMessage = 'gone';
    err.metadata = new Headers();
    expect(toApiError(err)).toEqual({ code: 'not_found', message: 'gone' });
  });

  test('a ConnectError-named object without a header bag still normalises', () => {
    const err = Object.assign(new Error('x'), {
      name: 'ConnectError',
      code: 14,
      rawMessage: 'down',
    });
    expect(toApiError(err)).toEqual({ code: 'unavailable', message: 'down' });
  });

  test('an Error with code and rawMessage but no Connect name or header bag is not Connect', () => {
    const err = Object.assign(new Error('x'), { code: 5, rawMessage: 'y' });
    expect(toApiError(err).code).toBe('internal');
  });

  test('a ConnectError-named object with a non-string rawMessage is internal', () => {
    const err = Object.assign(new Error('x'), { name: 'ConnectError', code: 14 });
    expect(toApiError(err).code).toBe('internal');
  });
});

describe('toApiError: other inputs', () => {
  test('fetch network failure is network', () => {
    expect(toApiError(new TypeError('Failed to fetch'))).toEqual({
      code: 'network',
      message: 'Could not reach the server.',
      hint: 'Check that the service is running and reachable, then retry.',
    });
  });

  test.each([
    ['DOMException', new DOMException('The operation was aborted.', 'AbortError')],
    ['Error', Object.assign(new Error('aborted'), { name: 'AbortError' })],
  ])('%s named AbortError is aborted', (_name, err) => {
    expect(toApiError(err).code).toBe('aborted');
  });

  test.each<[string, ApiError]>([
    ['bare', { code: 'not_found', message: 'gone' }],
    [
      'full',
      {
        code: 'rate_limited',
        message: 'slow',
        hint: 'wait',
        requestId: 'R',
        retryAfter: 3,
        status: 429,
      },
    ],
    ['network', { code: 'network', message: 'x' }],
  ])('an already-normalised %s ApiError passes through', (_name, value) => {
    expect(toApiError(value)).toBe(value);
  });

  test.each([
    ['string', 'boom'],
    ['null', null],
    ['undefined', undefined],
    ['number', 42],
    ['plain Error', new Error('secret detail')],
    ['unknown code object', { code: 'weird', message: 'hi' }],
    ['object without message', { code: 'not_found' }],
  ])('%s becomes a generic internal error', (_name, value) => {
    const got = toApiError(value);
    expect(got.code).toBe('internal');
    expect(got.message).toBe('Something went wrong in the interface.');
    expect(got.hint).toBe(
      'Retry the action. If it keeps failing, report it with what you were doing.',
    );
    expect(JSON.stringify(got)).not.toContain('secret detail');
    expect(JSON.stringify(got)).not.toContain('boom');
  });
});

describe('apiErrorFromBody: bodies', () => {
  test('new apierr shape', () => {
    const body = {
      code: 'interface_not_found',
      message: 'Interface feth0 does not exist on this host.',
      hint: 'List interfaces with `ip -br link`.',
      field: 'interface',
      requestId: 'J3QF',
      retryAfter: 5,
    };
    expect(apiErrorFromBody(404, body)).toEqual({ ...body, status: 404 });
  });

  test('seed legacy {error, code, details}: details becomes the hint, unknown code derived', () => {
    expect(
      apiErrorFromBody(403, {
        error: 'Forbidden',
        code: 'ROLE_REQUIRED',
        details: 'Needs operator.',
      }),
    ).toEqual({
      code: 'permission_denied',
      message: 'Forbidden',
      hint: 'Needs operator.',
      status: 403,
    });
  });

  test('seed legacy keeps a code that is in the closed set; hint beats details', () => {
    expect(
      apiErrorFromBody(400, { error: 'Bad', code: 'invalid_input', hint: 'H', details: 'D' }),
    ).toEqual({ code: 'invalid_input', message: 'Bad', hint: 'H', status: 400 });
  });

  test('non-string details is ignored', () => {
    expect(apiErrorFromBody(400, { error: 'Bad', details: { a: 1 } })).toEqual({
      code: 'invalid_input',
      message: 'Bad',
      status: 400,
    });
  });

  test('stem legacy prefers message over error', () => {
    expect(
      apiErrorFromBody(409, { error: 'conflict', code: 'x', message: 'Name already used.' }),
    ).toEqual({
      code: 'conflict',
      message: 'Name already used.',
      status: 409,
    });
  });

  test('empty message falls through to error', () => {
    expect(apiErrorFromBody(400, { message: '', error: 'Bad' }).message).toBe('Bad');
  });

  test('requestId and retryAfter fall back to headers', () => {
    const headers = new Headers({ 'X-Request-ID': 'HDR', 'Retry-After': '30' });
    expect(apiErrorFromBody(429, { message: 'Slow down.' }, headers)).toEqual({
      code: 'rate_limited',
      message: 'Slow down.',
      requestId: 'HDR',
      retryAfter: 30,
      status: 429,
    });
  });

  test('body values beat headers', () => {
    const headers = new Headers({ 'X-Request-ID': 'HDR', 'Retry-After': '30' });
    const got = apiErrorFromBody(503, { message: 'm', requestId: 'BODY', retryAfter: 7 }, headers);
    expect(got.requestId).toBe('BODY');
    expect(got.retryAfter).toBe(7);
  });

  test.each(['soon', '-3', '1.5', 'Wed, 21 Oct 2026 07:28:00 GMT', ''])(
    'unusable Retry-After %j is dropped',
    (value) => {
      const got = apiErrorFromBody(429, { message: 'm' }, new Headers({ 'Retry-After': value }));
      expect(got.retryAfter).toBeUndefined();
    },
  );

  test.each([-1, Number.POSITIVE_INFINITY, Number.NaN])(
    'unusable body retryAfter %s is dropped',
    (value) => {
      expect(apiErrorFromBody(429, { message: 'm', retryAfter: value }).retryAfter).toBeUndefined();
    },
  );

  test.each([
    [400, 'invalid_input'],
    [401, 'unauthenticated'],
    [403, 'permission_denied'],
    [404, 'not_found'],
    [409, 'conflict'],
    [422, 'precondition'],
    [429, 'rate_limited'],
    [502, 'unreachable'],
    [504, 'unreachable'],
    [503, 'unavailable'],
    [500, 'internal'],
    [501, 'internal'],
    [418, 'invalid_input'],
    [200, 'internal'],
  ])('status %i without a code derives %s and is never network', (status, expected) => {
    const got = apiErrorFromBody(status, { message: 'm' });
    expect(got.code).toBe(expected);
    expect(got.code).not.toBe('network');
    expect(got.status).toBe(status);
  });
});

describe('apiErrorFromBody: no usable body', () => {
  test.each([
    ['null', null],
    ['string', 'plain'],
    ['array', []],
    ['empty object', {}],
    ['object with only non-string messages', { message: 5, error: {} }],
  ])('%s gives the without-details message', (_name, body) => {
    expect(apiErrorFromBody(502, body)).toEqual({
      code: 'unreachable',
      message: 'The server answered 502 without details.',
      hint: 'Look in the service log for the cause.',
      status: 502,
    });
  });

  test('includes status text and the request id when present', () => {
    const got = apiErrorFromBody(
      500,
      null,
      new Headers({ 'X-Request-ID': 'R9' }),
      'Internal Server Error',
    );
    expect(got).toEqual({
      code: 'internal',
      message: 'The server answered 500 Internal Server Error without details.',
      hint: 'Look in the service log for the line with request_id=R9.',
      requestId: 'R9',
      status: 500,
    });
  });
});

describe('responseToApiError', () => {
  test('reads a JSON body', async () => {
    const res = new Response(
      JSON.stringify({ code: 'not_found', message: 'gone', requestId: 'Q' }),
      {
        status: 404,
        headers: { 'Content-Type': 'application/json' },
      },
    );
    expect(await responseToApiError(res)).toEqual({
      code: 'not_found',
      message: 'gone',
      requestId: 'Q',
      status: 404,
    });
  });

  test('an HTML error page is the without-details message, with header ids and status text', async () => {
    const res = new Response('<html><body>Bad Gateway</body></html>', {
      status: 502,
      statusText: 'Bad Gateway',
      headers: { 'Content-Type': 'text/html', 'X-Request-ID': 'H1' },
    });
    expect(await responseToApiError(res)).toEqual({
      code: 'unreachable',
      message: 'The server answered 502 Bad Gateway without details.',
      hint: 'Look in the service log for the line with request_id=H1.',
      requestId: 'H1',
      status: 502,
    });
  });

  test('an empty body is the without-details message', async () => {
    const got = await responseToApiError(new Response(null, { status: 500 }));
    expect(got.message).toBe('The server answered 500 without details.');
    expect(got.code).toBe('internal');
  });

  test('429 with a Retry-After header and legacy body', async () => {
    const res = new Response(JSON.stringify({ error: 'Too many requests' }), {
      status: 429,
      headers: { 'Retry-After': '12' },
    });
    expect(await responseToApiError(res)).toEqual({
      code: 'rate_limited',
      message: 'Too many requests',
      retryAfter: 12,
      status: 429,
    });
  });

  test('a body that cannot be read still yields an error, not a throw', async () => {
    const res = new Response('x', { status: 500 });
    await res.text();
    const got = await responseToApiError(res);
    expect(got.code).toBe('internal');
    expect(got.status).toBe(500);
  });
});

describe('details: one entry per offending input', () => {
  test('reads the fleet shape {field?, reason}', () => {
    expect(
      apiErrorFromBody(400, {
        code: 'config_invalid',
        message: 'The configuration is invalid.',
        hint: 'Fix the fields listed.',
        details: [
          { field: 'devices[0].mac', reason: 'duplicate MAC address' },
          { reason: 'no devices' },
        ],
        requestId: 'R1',
      }),
    ).toEqual({
      code: 'config_invalid',
      message: 'The configuration is invalid.',
      hint: 'Fix the fields listed.',
      details: [
        { field: 'devices[0].mac', reason: 'duplicate MAC address' },
        { reason: 'no devices' },
      ],
      requestId: 'R1',
      status: 400,
    });
  });

  test('reads the legacy {field, issue} entries and drops anything unreadable', () => {
    const err = apiErrorFromBody(422, {
      error: 'config_invalid',
      message: 'Invalid.',
      details: [{ field: 'interface', issue: 'does not exist' }, 'junk', { field: 'x' }],
    });
    expect(err.details).toEqual([{ field: 'interface', reason: 'does not exist' }]);
  });

  test('keeps the server bound on a flood', () => {
    const many = Array.from({ length: 500 }, (_, i) => ({ reason: `r${i}` }));
    expect(apiErrorFromBody(400, { message: 'm', details: many }).details).toHaveLength(51);
  });

  test('reads details from Msn-Error on a Connect error', () => {
    const err = connectError(
      3,
      'Invalid.',
      enc({ code: 'config_invalid', details: [{ reason: 'r' }] }),
    );
    expect(toApiError(err).details).toEqual([{ reason: 'r' }]);
  });
});

describe('text: the message by code, for wording it in another language', () => {
  const sent = { code: 'loss_step', values: { size: 0.05, unit: '%' } };

  test('passes it on from a body and from Msn-Error, beside the English message', () => {
    const body = apiErrorFromBody(400, {
      code: 'invalid_input',
      message: 'Too small.',
      text: sent,
    });
    expect(body).toEqual({ code: 'invalid_input', message: 'Too small.', text: sent, status: 400 });
    const connect = toApiError(connectError(3, 'Too small.', enc({ text: sent })));
    expect(connect).toEqual({ code: 'invalid_input', message: 'Too small.', text: sent });
  });

  test('takes a code without values', () => {
    expect(apiErrorFromBody(400, { message: 'm', text: { code: 'c' } }).text).toEqual({
      code: 'c',
    });
  });

  test.each([
    ['a string', 'loss_step'],
    ['no code', { values: {} }],
    ['values that are no record', { code: 'c', values: [1] }],
    ['a value that is no string or number', { code: 'c', values: { a: 1, b: { c: 2 } } }],
  ])('leaves out %s, so the message is shown', (_name, text) => {
    const err = apiErrorFromBody(400, { message: 'm', text });
    expect(err).toEqual({ code: 'invalid_input', message: 'm', status: 400 });
  });
});
