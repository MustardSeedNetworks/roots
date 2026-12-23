import type { Locator, Page } from '@playwright/test';
import axe from 'axe-core';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { axeViolations, keyboardReport, tabTo } from '../src/e2e/a11y.js';
import { fakePage } from './e2eFakes.js';

/** A page whose Tab key moves focus along `order`, then back to the browser. */
function keyboardPage(order: string[]): Page {
  let next = 0;
  const press = vi.fn(() => {
    const id = order[next++];
    if (id) document.getElementById(id)?.focus();
    else (document.activeElement as HTMLElement).blur();
    return Promise.resolve();
  });
  return Object.assign(fakePage().page, { keyboard: { press } });
}

const locator = (id: string): Locator =>
  ({
    evaluate: (fn: (element: Element | null) => boolean) =>
      Promise.resolve(fn(document.getElementById(id))),
    toString: () => `#${id}`,
  }) as unknown as Locator;

beforeEach(() => {
  // jsdom has no layout, so it does not implement this.
  HTMLElement.prototype.checkVisibility = function visible(this: HTMLElement) {
    return !this.hidden;
  };
  HTMLElement.prototype.getBoundingClientRect = function box(this: HTMLElement) {
    const size = this.matches('.skip:not(:focus)') ? 1 : 24;
    return new DOMRect(0, 0, size, size);
  };
  vi.stubGlobal('axe', axe);
});

afterEach(() => {
  document.body.replaceChildren();
  vi.unstubAllGlobals();
});

describe('axeViolations', () => {
  it('names each violation and the element to fix', async () => {
    document.body.innerHTML = '<button id="nameless"></button><p id="fine">Text</p>';
    const { page } = fakePage();
    const violations = await axeViolations(page);
    const nameless = violations.find(({ id }) => id === 'button-name');
    expect(nameless?.nodes[0]).toContain('<button id="nameless">');
    expect(await axeViolations(page, { within: '#fine' })).toEqual([]);
  });
});

describe('keyboardReport', () => {
  const style = `<style>.ring:focus { outline: 2px solid red } .shadow:focus { box-shadow: 0 0 0 2px red }
    .reset:focus { outline: none; outline-color: red } .lost { box-shadow: 0 0 0 1px red } .lost:focus { box-shadow: none; outline: none }</style>`;

  it('passes a page whose every control is reached with a ring', async () => {
    document.body.innerHTML = `${style}
      <button id="one" class="ring">One</button>
      <a id="two" class="ring" href="/two">Two</a>
      <div role="tablist"><button id="tab" class="ring">A</button><button tabindex="-1">B</button></div>
      <input type="radio" name="mode" id="on" class="ring"><input type="radio" name="mode">
      <button disabled>Off</button><button hidden>Hidden</button>
      <div aria-hidden="true"><button>Decorative</button></div>`;
    expect(await keyboardReport(keyboardPage(['one', 'two', 'tab', 'on']))).toEqual({
      reached: 4,
      withoutRing: [],
      unreached: [],
    });
  });

  it('takes a shadow, or a skip link appearing, as the ring', async () => {
    document.body.innerHTML = `${style}
      <a id="skip" class="skip reset" href="#main">Skip</a>
      <button id="shadow" class="shadow" style="outline: none">Shadow</button>`;
    expect((await keyboardReport(keyboardPage(['skip', 'shadow']))).withoutRing).toEqual([]);
  });

  it('is not satisfied by a colour nothing draws, or a shadow taken away', async () => {
    document.body.innerHTML = `${style}
      <button id="reset" class="reset">Reset</button><i></i><button id="lost" class="lost">Lost</button>`;
    expect((await keyboardReport(keyboardPage(['reset', 'lost']))).withoutRing).toEqual([
      expect.stringContaining('id="reset"'),
      expect.stringContaining('id="lost"'),
    ]);
  });

  it('names a control with no ring and one Tab never reaches', async () => {
    document.body.innerHTML = `${style}
      <button id="plain" style="outline: none">Plain</button>
      <button id="skipped" tabindex="-1">Skipped</button>`;
    document.getElementById('skipped')?.focus();
    const report = await keyboardReport(keyboardPage(['plain']));
    expect(report.withoutRing).toEqual([expect.stringContaining('id="plain"')]);
    expect(report.unreached).toEqual([expect.stringContaining('id="skipped"')]);
  });

  it('judges a control that arrives during the walk by its own ring', async () => {
    document.body.innerHTML = `${style}<button id="first" class="ring">First</button>`;
    const page = keyboardPage(['first', 'late', 'bare']);
    const { press } = page.keyboard;
    page.keyboard.press = async (key) => {
      await press(key);
      if (document.activeElement?.id !== 'first') return;
      const loaded = document.createElement('section');
      loaded.innerHTML = `<button id="late" class="ring">Late</button><i></i>
        <button id="bare" style="outline: none">Bare</button>`;
      document.body.append(loaded);
    };
    const report = await keyboardReport(page);
    expect(report.reached).toBe(3);
    expect(report.withoutRing).toEqual([expect.stringContaining('id="bare"')]);
  });

  it('does not take a tooltip that focus adds for a ring', async () => {
    document.body.innerHTML = `${style}<button id="tip" style="outline: none">Tip</button>`;
    document.getElementById('tip')?.addEventListener('focus', ({ target }) => {
      const tooltip = document.createElement('div');
      tooltip.style.boxShadow = '0 0 0 2px red';
      (target as HTMLElement).after(tooltip);
    });
    expect((await keyboardReport(keyboardPage(['tip']))).withoutRing).toHaveLength(1);
  });

  it('stops when focus comes round again, or at the limit', async () => {
    document.body.innerHTML = `${style}<button id="a" class="ring">A</button><button id="b" class="ring">B</button>`;
    expect((await keyboardReport(keyboardPage(['a', 'b', 'a', 'b']))).reached).toBe(2);
    expect((await keyboardReport(keyboardPage(['a', 'b']), { limit: 1 })).reached).toBe(1);
  });
});

describe('tabTo', () => {
  it('tabs until the control has focus', async () => {
    document.body.innerHTML = '<button id="a">A</button><button id="b">B</button>';
    await tabTo(keyboardPage(['a', 'b']), locator('b'));
    expect(document.activeElement?.id).toBe('b');
  });

  it('says which control Tab could not reach', async () => {
    document.body.innerHTML = '<button id="a">A</button><button id="b">B</button>';
    await expect(tabTo(keyboardPage(['a']), locator('b'), { limit: 3 })).rejects.toThrow(
      'Tab did not reach #b in 3 presses',
    );
  });
});
