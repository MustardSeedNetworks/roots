import { afterEach, describe, expect, it } from 'vitest';
import {
  expectNoClippedText,
  expectNoHorizontalScroll,
  setLanguage,
} from '../src/e2e/languageLayout.js';
import { fakePage, layout } from './e2eFakes.js';

afterEach(() => {
  document.body.innerHTML = '';
  localStorage.clear();
});

describe('languageLayout', () => {
  it('stores the language before the page loads', async () => {
    await setLanguage(fakePage().page, 'seed.language', 'es');
    expect(localStorage.getItem('seed.language')).toBe('es');
  });

  it('allows a pixel of rounding and fails on a sideways scroll', async () => {
    const root = document.documentElement;
    Object.defineProperty(root, 'clientWidth', { configurable: true, value: 1280 });
    Object.defineProperty(root, 'scrollWidth', { configurable: true, value: 1281 });
    await expectNoHorizontalScroll(fakePage().page);
    Object.defineProperty(root, 'scrollWidth', { configurable: true, value: 1300 });
    await expect(expectNoHorizontalScroll(fakePage().page)).rejects.toThrow(/scrolls sideways/);
  });

  it('names headings whose text is clipped', async () => {
    document.body.innerHTML = '<h1>Panel de control</h1><h2>Fits</h2><h3> </h3>';
    const [h1, h2, h3] = Array.from(document.querySelectorAll('h1, h2, h3'));
    layout(h2 as Element, { width: 100, height: 20 });
    layout(h3 as Element, { width: 10, height: 20, scrollWidth: 50 });
    await expectNoClippedText(fakePage().page, 'h1, h2, h3');
    layout(h1 as Element, { width: 100, height: 20, scrollWidth: 180 });
    await expect(expectNoClippedText(fakePage().page, 'h1, h2, h3')).rejects.toThrow(
      /Panel de control/,
    );
  });
});
