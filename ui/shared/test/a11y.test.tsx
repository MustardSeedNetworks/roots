import { render } from '@testing-library/react';
import axe from 'axe-core';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { expectNoAxeViolations, runAxe } from '../src/test/a11y.js';
import { installBrowserStubs } from '../src/test/browserStubs.js';

installBrowserStubs();

afterEach(() => {
  vi.restoreAllMocks();
});

describe('expectNoAxeViolations', () => {
  it('passes accessible markup', async () => {
    const { container } = render(<button type="button">Save</button>);
    await expectNoAxeViolations(container);
  });

  it('fails on a violation and names the rule', async () => {
    const { container } = render(
      <div>
        <button type="button" />
        <button type="button" />
      </div>,
    );
    await expect(expectNoAxeViolations(container)).rejects.toThrow(/\[button-name\].*\(2 nodes\)/);
  });

  it('reports one node in the singular', async () => {
    const { container } = render(<input type="text" />);
    await expect(expectNoAxeViolations(container)).rejects.toThrow(/\[label\].*\(1 node\)/);
  });

  it('accepts extra disabled rules', async () => {
    const { container } = render(<input type="text" />);
    await expectNoAxeViolations(container, { disabledRules: ['label'] });
  });

  it('treats an undecided rule as a failure unless allowed', async () => {
    const results = await runAxe(document.body);
    vi.spyOn(axe, 'run').mockResolvedValue({
      ...results,
      violations: [],
      incomplete: [{ ...results.passes[0], id: 'aria-valid-attr-value' } as axe.Result],
    } as never);
    await expect(expectNoAxeViolations(document.body)).rejects.toThrow(
      /could not evaluate 1 rule\(s\): aria-valid-attr-value/,
    );
    await expectNoAxeViolations(document.body, { allowedIncomplete: ['aria-valid-attr-value'] });
  });

  it('switches off the rules jsdom cannot evaluate', async () => {
    const run = vi.spyOn(axe, 'run');
    await runAxe(document.body);
    expect(run.mock.calls[0]?.[1]).toEqual({
      rules: {
        region: { enabled: false },
        'color-contrast': { enabled: false },
        'label-content-name-mismatch': { enabled: false },
      },
    });
  });
});
