import { describe, expect, it } from 'vitest';
import {
  describeI18nParity,
  keyDifferences,
  untranslatedTermViolations,
} from '../src/test/i18nParity.js';

describe('keyDifferences', () => {
  it.each([
    {
      name: 'identical',
      en: { a: 'x', b: { c: 'y' } },
      es: { a: 'x', b: { c: 'z' } },
      missing: [],
      extra: [],
    },
    {
      name: 'missing nested key',
      en: { b: { c: 'y', d: 'w' } },
      es: { b: { c: 'z' } },
      missing: ['b.d'],
      extra: [],
    },
    { name: 'extra key', en: { a: 'x' }, es: { a: 'x', z: 'q' }, missing: [], extra: ['z'] },
    { name: 'array length', en: { l: ['a', 'b'] }, es: { l: ['a'] }, missing: ['l[1]'], extra: [] },
    {
      name: 'leaf vs object',
      en: { a: 'x' },
      es: { a: { b: 'x' } },
      missing: ['a'],
      extra: ['a.b'],
    },
  ])('$name', ({ en, es, missing, extra }) => {
    expect(keyDifferences(en, es)).toEqual({ missing, extra });
  });
});

describe('untranslatedTermViolations', () => {
  const terms = ['EIR', 'Y.1564', 'latency'];

  it.each([
    { name: 'kept verbatim', en: 'Y.1564 test', es: 'Prueba Y.1564', want: [] },
    { name: 'case-insensitive', en: 'Latency is high', es: 'La latency es alta', want: [] },
    { name: 'whole word only', en: 'their value', es: 'su valor', want: [] },
    {
      name: 'translated away',
      en: 'High latency',
      es: 'Latencia alta',
      want: ['k: reference has "latency" but the translation does not'],
    },
    {
      name: 'dot is literal',
      en: 'Y.1564',
      es: 'Y11564',
      want: ['k: reference has "Y.1564" but the translation does not'],
    },
    { name: 'empty translation is skipped', en: 'EIR', es: '', want: [] },
  ])('$name', ({ en, es, want }) => {
    expect(untranslatedTermViolations({ k: en }, { k: es }, terms)).toEqual(want);
  });

  it('walks nested objects and arrays, skipping non-string leaves', () => {
    expect(
      untranslatedTermViolations({ a: { b: ['EIR'] }, n: 3 }, { a: { b: ['tasa'] }, n: 3 }, terms),
    ).toEqual(['a.b[0]: reference has "EIR" but the translation does not']);
  });
});

describeI18nParity({
  reference: {
    '../locales/en/common.json': { save: 'Save', rate: 'EIR limit' },
    '../locales/en/pages.json': { home: { title: 'Home' } },
  },
  translations: {
    es: {
      '../locales/es/common.json': { save: 'Guardar', rate: 'Límite EIR' },
      '../locales/es/pages.json': { home: { title: 'Inicio' } },
    },
  },
  namespaces: ['common', 'pages'],
  doNotTranslate: ['EIR'],
});
