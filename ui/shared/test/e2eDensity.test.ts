import { afterEach, describe, expect, it } from 'vitest';
import { findHorizontalOverflow, measureHeaderFootprint } from '../src/e2e/density.js';
import { fakePage, layout } from './e2eFakes.js';

afterEach(() => {
  document.body.innerHTML = '';
});

function add(html: string): Element {
  const holder = document.createElement('div');
  holder.innerHTML = html;
  const el = holder.firstElementChild as Element;
  document.body.append(el);
  return el;
}

describe('findHorizontalOverflow', () => {
  it('reports content wider than its box, by testid or classes', async () => {
    layout(add('<div data-testid="wide"></div>'), { width: 100, height: 20, scrollWidth: 140 });
    layout(add('<div class="a  b c d"></div>'), { width: 100, height: 20, scrollWidth: 103 });
    layout(add('<span></span>'), { width: 50, height: 20, scrollWidth: 60 });
    layout(add('<p data-testid="fits"></p>'), { width: 100, height: 20, scrollWidth: 102 });
    const { page } = fakePage();
    expect(await findHorizontalOverflow(page)).toEqual([
      { selector: '[data-testid="wide"]', scrollWidth: 140, clientWidth: 100 },
      { selector: 'div.a.b.c', scrollWidth: 103, clientWidth: 100 },
      { selector: 'span', scrollWidth: 60, clientWidth: 50 },
    ]);
    expect(await findHorizontalOverflow(page, { tolerancePx: 5 })).toHaveLength(2);
  });

  it('skips what overflows by design', async () => {
    const exempt = add('<div data-phone-width-exempt><i></i></div>');
    layout(exempt.firstElementChild as Element, { width: 10, height: 10, scrollWidth: 90 });
    const select = add('<select><option>long</option></select>');
    layout(select.firstElementChild as Element, { width: 10, height: 10, scrollWidth: 90 });
    layout(add('<b data-touch-target-overflow></b>'), { width: 10, height: 10, scrollWidth: 90 });
    layout(add('<em></em>'), { width: 1, height: 1, scrollWidth: 90 });
    layout(add('<u style="text-overflow: ellipsis"></u>'), {
      width: 10,
      height: 10,
      scrollWidth: 90,
    });
    expect(await findHorizontalOverflow(fakePage().page)).toEqual([]);
  });
});

describe('measureHeaderFootprint', () => {
  it('measures the page header, less its trail when asked', async () => {
    const header = add('<header data-testid="page-header"><nav></nav><h1></h1></header>');
    layout(header, { width: 800, height: 104.4 });
    layout(header.querySelector('nav') as Element, { width: 800, height: 20 });
    const { page } = fakePage();
    expect(await measureHeaderFootprint(page)).toBe(104);
    expect(await measureHeaderFootprint(page, { trailSelector: 'nav' })).toBe(84);
    expect(await measureHeaderFootprint(page, { trailSelector: 'nav', trailGapPx: 4 })).toBe(80);
    expect(await measureHeaderFootprint(page, { trailSelector: '.missing' })).toBe(104);
  });

  it('answers -1 when the page has no header', async () => {
    expect(await measureHeaderFootprint(fakePage().page)).toBe(-1);
  });
});
