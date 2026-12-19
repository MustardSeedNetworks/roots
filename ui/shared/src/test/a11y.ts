/**
 * The axe gate for component tests: run axe-core over rendered output and fail
 * on any violation, and on any rule axe could not decide.
 *
 *   const { container } = render(<MyComponent />);
 *   await expectNoAxeViolations(container);
 *
 * An `incomplete` result is a blind spot, not a pass. A rule that silently
 * cannot evaluate is indistinguishable from one that passed, which is how
 * color-contrast went unchecked in seed for months (#2051). A rule that
 * genuinely cannot run here is disabled below, with where it is covered instead.
 */
import axe, { type AxeResults, type Result, type RunOptions } from 'axe-core';

/**
 * Off for every run:
 * - region: an isolated component render has no landmark.
 * - color-contrast: samples rendered pixels through a canvas, which jsdom
 *   lacks. Contrast is covered by the palette tests and Storybook in Chromium.
 * - label-content-name-mismatch: paints text onto a canvas to ignore icon
 *   ligatures, so it errors on every control with visible text. Storybook in
 *   Chromium enforces it. Never turn it back on under jsdom.
 */
export const DISABLED_RULES = ['region', 'color-contrast', 'label-content-name-mismatch'] as const;

export interface AxeGateOptions {
  /** Rules to switch off for this run, on top of DISABLED_RULES. */
  disabledRules?: readonly string[];
  /** Rules that may come back incomplete. Give the reason beside the call. */
  allowedIncomplete?: readonly string[];
}

export function runAxe(
  container: Element,
  { disabledRules = [] }: Pick<AxeGateOptions, 'disabledRules'> = {},
): Promise<AxeResults> {
  const rules: RunOptions['rules'] = {};
  for (const id of [...DISABLED_RULES, ...disabledRules]) rules[id] = { enabled: false };
  return axe.run(container, { rules });
}

export async function expectNoAxeViolations(
  container: Element,
  options: AxeGateOptions = {},
): Promise<void> {
  const results = await runAxe(container, options);
  const allowed = new Set(options.allowedIncomplete);
  const undecided = results.incomplete.map((r) => r.id).filter((id) => !allowed.has(id));
  if (undecided.length > 0) {
    throw new Error(
      `axe could not evaluate ${undecided.length} rule(s): ${undecided.join(', ')}. ` +
        'Disable a rule this environment cannot support, saying where it is covered ' +
        'instead, or allow it as incomplete with a reason.',
    );
  }
  if (results.violations.length > 0) throw new Error(formatViolations(results.violations));
}

function formatViolations(violations: Result[]): string {
  const lines = [`axe found ${violations.length} accessibility violation(s):`];
  for (const v of violations) {
    lines.push(`  [${v.id}] ${v.help}  (${v.nodes.length} node${v.nodes.length === 1 ? '' : 's'})`);
    for (const node of v.nodes.slice(0, 3)) lines.push(`    ${node.html.slice(0, 200)}`);
    lines.push(`    help: ${v.helpUrl}`);
  }
  return lines.join('\n');
}
