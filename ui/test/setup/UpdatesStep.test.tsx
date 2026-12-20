// @vitest-environment jsdom
import { expectNoAxeViolations } from '@mustardseednetworks/ui-shared/test/a11y';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { UpdatesChoice } from '../../src/firstrun.js';
import { UpdatesStep } from '../../src/setup/UpdatesStep.js';
import { copy, ids } from './fixtures.js';

afterEach(cleanup);

function renderStep(
  props: Partial<{
    value: UpdatesChoice;
    busy: boolean;
    error: string;
    hint: string;
  }> = {},
) {
  const handlers = { onChange: vi.fn(), onBack: vi.fn(), onSubmit: vi.fn() };
  const view = render(
    <UpdatesStep
      value={props.value ?? 'on'}
      busy={props.busy ?? false}
      error={props.error}
      hint={props.hint}
      copy={copy}
      ids={ids}
      {...handlers}
    />,
  );
  return { ...view, ...handlers };
}

describe('UpdatesStep', () => {
  test('asks On (recommended) or Off (air-gapped), On preselected', async () => {
    const { container } = renderStep();
    const on = screen.getByTestId(ids.updatesOn) as HTMLInputElement;
    const off = screen.getByTestId(ids.updatesOff) as HTMLInputElement;
    expect(screen.getByRole('group', { name: 'Automatic updates' })).toBeTruthy();
    expect(on.checked).toBe(true);
    expect(off.checked).toBe(false);
    expect(screen.getByLabelText('On (recommended)')).toBe(on);
    expect(screen.getByLabelText('Off (air-gapped)')).toBe(off);
    await expectNoAxeViolations(container);
  });

  test('reports the air-gapped choice', () => {
    const { onChange } = renderStep();
    fireEvent.click(screen.getByTestId(ids.updatesOff));
    expect(onChange).toHaveBeenCalledWith('off');
  });

  test('submits on Enter and goes back on Back', () => {
    const { onSubmit, onBack } = renderStep({ value: 'off' });
    fireEvent.submit(screen.getByTestId(ids.updatesOff));
    expect(onSubmit).toHaveBeenCalledOnce();
    fireEvent.click(screen.getByTestId(ids.updatesBack));
    expect(onBack).toHaveBeenCalledOnce();
  });

  test('locks the choice while the claim is in flight', () => {
    renderStep({ busy: true });
    expect((screen.getByTestId(ids.updatesOn) as HTMLInputElement).disabled).toBe(true);
    expect(screen.getByTestId(ids.updatesSubmit).getAttribute('aria-busy')).toBe('true');
    expect((screen.getByTestId(ids.updatesBack) as HTMLButtonElement).disabled).toBe(true);
  });

  test('shows a claim failure with its hint', () => {
    renderStep({ error: 'Setup failed.', hint: 'Check the server log.' });
    expect(screen.getByTestId(ids.stepError).textContent).toBe(
      'Setup failed.Check the server log.',
    );
  });
});
