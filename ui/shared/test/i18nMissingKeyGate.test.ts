import i18next from 'i18next';
import { describe, expect, it } from 'vitest';
import { createMissingKeyGate, installMissingKeyGate } from '../src/test/i18nMissingKeyGate.js';

function instance() {
  const i18n = i18next.createInstance();
  void i18n.init({
    initAsync: false,
    lng: 'en',
    ns: ['common'],
    defaultNS: 'common',
    resources: { en: { common: { present: 'Here' } } },
  });
  return i18n;
}

describe('createMissingKeyGate', () => {
  it('fails on a miss, sorted, and then clears', () => {
    const i18n = instance();
    const gate = createMissingKeyGate(i18n);
    expect(i18n.options.saveMissing).toBe(true);
    i18n.t('present');
    gate.assert();
    i18n.t('zeta');
    i18n.t('alpha');
    expect(() => gate.assert()).toThrow(/common:alpha\n {2}common:zeta/);
    gate.assert();
  });

  it('lets a lookup with a defaultValue or an ignored key miss', () => {
    const i18n = instance();
    const gate = createMissingKeyGate(i18n, { ignore: ['common:known.gap'] });
    i18n.t('optional', { defaultValue: '' });
    i18n.t('known.gap');
    gate.assert();
  });

  it('clear forgets earlier misses', () => {
    const i18n = instance();
    const gate = createMissingKeyGate(i18n);
    i18n.t('gone');
    gate.clear();
    gate.assert();
  });
});

describe('installMissingKeyGate', () => {
  const i18n = instance();
  const gate = installMissingKeyGate(i18n);

  it('clears before each test', () => {
    i18n.t('present');
    expect(gate).toHaveProperty('assert');
  });

  it('asserts after each test', () => {
    i18n.t('present');
  });
});
