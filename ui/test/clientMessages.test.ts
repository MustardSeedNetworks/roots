// @vitest-environment jsdom
import { afterEach, describe, expect, test } from 'vitest';
import { apiErrorFromBody, toApiError } from '../src/errors.js';

const original = document.documentElement.lang;
afterEach(() => {
  document.documentElement.lang = original;
});

describe('the messages the interface words itself', () => {
  test.each(['es', 'es-MX', 'ES'])('are Spanish on a page in %s', (language) => {
    document.documentElement.lang = language;
    expect(toApiError(new Error('boom')).message).toBe('Algo falló en la interfaz.');
    expect(toApiError(new TypeError('x')).message).toBe('No se pudo contactar con el servidor.');
    const aborted = Object.assign(new Error('x'), { name: 'AbortError' });
    expect(toApiError(aborted).message).toBe('La acción se canceló.');
    expect(apiErrorFromBody(500, undefined)).toMatchObject({
      message: 'El servidor respondió 500 sin más detalles.',
      hint: 'Busque la causa en el registro del servicio.',
    });
    expect(apiErrorFromBody(500, undefined, new Headers({ 'X-Request-ID': 'R1' })).hint).toContain(
      'request_id=R1',
    );
  });

  test.each(['en', '', 'fr'])('are English on a page in "%s"', (language) => {
    document.documentElement.lang = language;
    expect(toApiError(new Error('boom')).message).toBe('Something went wrong in the interface.');
  });

  test('leave what a server said alone', () => {
    document.documentElement.lang = 'es';
    expect(apiErrorFromBody(429, { message: 'Slow down.' }).message).toBe('Slow down.');
  });
});
