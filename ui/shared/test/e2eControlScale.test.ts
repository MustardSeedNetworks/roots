import { afterEach, describe, expect, it } from 'vitest';
import {
  CONTROL_HEIGHTS,
  findOffScaleControls,
  findOffScaleTitles,
} from '../src/e2e/controlScale.js';
import { fakePage, layout } from './e2eFakes.js';

afterEach(() => {
  document.head.innerHTML = '';
  document.body.innerHTML = '';
});

function add(html: string): Element {
  const holder = document.createElement('div');
  holder.innerHTML = html;
  const el = holder.firstElementChild as Element;
  document.body.append(el);
  return el;
}

describe('findOffScaleControls', () => {
  it('reports controls off the 24/32/40/44 scale', async () => {
    for (const height of CONTROL_HEIGHTS) layout(add('<button>ok</button>'), { width: 80, height });
    layout(add('<button data-testid="save">Save</button>'), { width: 80, height: 36 });
    layout(add('<input aria-label="Name" />'), { width: 80, height: 38.25 });
    layout(add('<select><option>long option text goes past thirty chars</option></select>'), {
      width: 80,
      height: 28,
    });
    layout(add('<button></button>'), { width: 80, height: 40.4 });
    layout(add('<button></button>'), { width: 30, height: 30 });
    const { page } = fakePage();
    expect(await findOffScaleControls(page)).toEqual([
      { selector: '[data-testid="save"]', height: 36 },
      { selector: 'input[aria-label="Name"]', height: 38.3 },
      { selector: 'select "long option text goes past thi"', height: 28 },
      { selector: 'button', height: 30 },
    ]);
    expect(
      await findOffScaleControls(page, { heights: [...CONTROL_HEIGHTS, 36, 38.3, 28, 30] }),
    ).toEqual([]);
  });

  it('skips hidden controls, native inputs and exempt regions', async () => {
    for (const type of ['checkbox', 'radio', 'file', 'hidden', 'range', 'color']) {
      layout(add(`<input type="${type}" />`), { width: 13, height: 13 });
    }
    layout(add('<button></button>'), { width: 0, height: 0 });
    const exempt = add('<div data-control-scale-exempt><button></button></div>');
    layout(exempt.firstElementChild as Element, { width: 10, height: 10 });
    layout(add('<button data-touch-target-overflow></button>'), { width: 28, height: 28 });
    expect(await findOffScaleControls(fakePage().page)).toEqual([]);
  });
});

describe('findOffScaleTitles', () => {
  const scale = (css: string) => {
    const style = document.createElement('style');
    style.textContent = css;
    document.head.append(style);
  };

  it('reports h1s that differ from .heading-1', async () => {
    scale(
      'h1 { font-size: 16px; font-weight: 400 } .heading-1 { font-size: 24px; font-weight: 700 }',
    );
    layout(add('<h1 class="heading-1">Ok</h1>'), { width: 100, height: 30 });
    layout(add('<h1 data-testid="title" style="font-size: 18px; font-weight: 700">T</h1>'), {
      width: 100,
      height: 30,
    });
    layout(add('<h1 style="font-size: 24px; font-weight: 600">  Devices  </h1>'), {
      width: 100,
      height: 30,
    });
    layout(add('<h1 style="font-size: 9px">hidden</h1>'), { width: 0, height: 0 });
    const expected = { fontSize: '24px', fontWeight: '700' };
    expect(await findOffScaleTitles(fakePage().page)).toEqual([
      { selector: '[data-testid="title"]', fontSize: '18px', fontWeight: '700', expected },
      { selector: 'h1 "Devices"', fontSize: '24px', fontWeight: '600', expected },
    ]);
    expect(document.querySelectorAll('h1')).toHaveLength(4);
  });

  it('refuses to pass when scale.css is not loaded', async () => {
    scale('h1 { font-size: 16px; font-weight: 400 }');
    // The fake page runs the browser function synchronously; Playwright rejects.
    await expect((async () => findOffScaleTitles(fakePage().page))()).rejects.toThrow(/scale\.css/);
  });
});
