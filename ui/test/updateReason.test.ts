// @vitest-environment jsdom
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { afterEach, describe, expect, test } from 'vitest';
import { updateReason, updateTextCodes } from '../src/updateReason.js';

const product = { name: 'Widget', command: 'widget' };
const original = document.documentElement.lang;
afterEach(() => {
  document.documentElement.lang = original;
});

/** The codes in roots' update package, each with the names its values can have. */
function codesInGo(): Map<string, string[]> {
  const source = readFileSync(resolve(import.meta.dirname, '../../pkg/update/texts.go'), 'utf8');
  return new Map(
    Array.from(source.matchAll(/^\ttext\w+\s+= "(\w+)"\s*\/\/(.*)$/gm), ([, code, names]) => [
      code ?? '',
      Array.from((names ?? '').matchAll(/\b[a-zA-Z]+\b/g), ([name]) => name),
    ]),
  );
}

const codes = codesInGo();

describe('the reason of a failed update', () => {
  test('has a sentence for every code of the update package, and for no other', () => {
    expect(codes.size).toBeGreaterThan(20);
    expect([...updateTextCodes].sort()).toEqual([...codes.keys()].sort());
  });

  test.each(['en', 'es'])('names in %s only what the code comes with', (language) => {
    document.documentElement.lang = language;
    for (const [code, names] of codes) {
      const values = Object.fromEntries(names.map((name) => [name, `<${name}>`]));
      const sentence = updateReason({ texts: [{ code, values }] }, product)?.sentences[0];
      expect(sentence, code).toBeTruthy();
      expect(sentence, code).not.toMatch(/[{}]/);
    }
  });

  test('names the same in both languages', () => {
    for (const [code, names] of codes) {
      const values = Object.fromEntries(names.map((name) => [name, `<${name}>`]));
      const named = ['en', 'es'].map((language) => {
        document.documentElement.lang = language;
        const reason = updateReason({ texts: [{ code, values }] }, product);
        return Array.from(new Set(reason?.sentences[0]?.match(/<\w+>|Widget|widget/g))).sort();
      });
      expect(named[1], code).toEqual(named[0]);
    }
  });

  test('puts the sentences in the order they come in, and the figures in the language', () => {
    document.documentElement.lang = 'es';
    const reason = updateReason(
      {
        texts: [
          { code: 'no_room', values: { place: '/var/lib', need: 12300, free: 100, more: 12200 } },
          { code: 'tried_again' },
        ],
      },
      product,
    );
    expect(reason?.sentences).toEqual([
      'Falta espacio libre en /var/lib: se necesitan 12.300 MB y hay 100 MB libres. Libere al menos 12.200 MB más.',
      'La próxima actualización lo intentará de nuevo.',
    ]);
    expect(reason).not.toHaveProperty('detail');
  });

  test('leaves out what is not known, and never groups a process number', () => {
    document.documentElement.lang = 'en';
    const say = (values?: Record<string, number>) =>
      updateReason({ texts: [{ code: 'in_use', ...(values && { values }) }] }, product)?.sentences;
    expect(say({ process: 14711 })?.[0]).toContain('(process 14711)');
    expect(say()?.[0]).toBe(
      'Another copy of Widget is running on this computer. Stop that copy, then try again.',
    );
  });

  test('names how to switch the service on, or neither it nor the service', () => {
    document.documentElement.lang = 'en';
    const values = { service: 'widget.service', enable: 'systemctl enable widget.service' };
    const without = { texts: [{ code: 'disabled', values: { service: 'widget.service' } }] };
    expect(updateReason(without, product)?.sentences[0]).toContain('Switch it on, then try');
    expect(
      updateReason({ texts: [{ code: 'disabled', values }] }, product)?.sentences[0],
    ).toContain('"systemctl enable widget.service"');
  });

  test('names only a later version to install where the one from before would not do', () => {
    document.documentElement.lang = 'en';
    const say = (values: Record<string, string>) =>
      updateReason({ texts: [{ code: 'install_by_hand', values }] }, product)?.sentences[0];
    expect(say({ version: '1.2.0', later: '1.3.0' })).toContain('Widget 1.2.0, or a version later');
    expect(say({ later: '1.3.0' })).toContain('Install a version of Widget later than 1.3.0');
  });

  test('says that packages are being changed where no lock is known, as on Windows', () => {
    document.documentElement.lang = 'en';
    expect(updateReason({ texts: [{ code: 'packages_busy' }] }, product)?.sentences).toEqual([
      'Another program is installing or removing packages on this computer.',
    ]);
  });

  test('passes on what no sentence covers, with a label', () => {
    document.documentElement.lang = 'es';
    const failure = { texts: [{ code: 'package' }], detail: 'exit status 1' };
    expect(updateReason(failure, product)).toEqual({
      sentences: [expect.any(String)],
      detail: 'exit status 1',
      detailLabel: 'Detalles:',
    });
  });

  test.each([
    ['nothing', {}],
    ['a failure without a code', { detail: 'exit status 1' }],
    ['a code of a later version', { texts: [{ code: 'tried_again' }, { code: 'later' }] }],
    ['a name every object has', { texts: [{ code: 'constructor' }] }],
    ['a value that is missing', { texts: [{ code: 'data_kept' }], detail: 'x' }],
  ])('is not given for %s, so that the page shows the message', (_, failure) => {
    expect(updateReason(failure, product)).toBeUndefined();
  });
});
