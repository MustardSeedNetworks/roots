import { cleanup, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { PageLoader } from '../src/PageLoader.js';
import { type RollupState, StatusRollup } from '../src/StatusRollup.js';

afterEach(cleanup);

const LABELS: Record<RollupState, string> = {
  ok: 'All clear',
  warn: 'Attention',
  crit: 'Failing',
  unknown: 'Unknown',
  idle: 'Idle',
};

const FIGURES = [
  { label: 'Frames', value: '1.2M' },
  { label: 'Loss', value: '2.1%' },
  { label: 'Jitter', value: '3 ms' },
  { label: 'Latency', value: '9 ms' },
  { label: 'Fifth', value: 'hidden' },
];

describe('StatusRollup', () => {
  it('names the state, the problem and at most four figures', () => {
    render(
      <StatusRollup
        state="warn"
        stateLabels={LABELS}
        headline="Reflector dropped frames"
        body="See the run log."
        figures={FIGURES}
        actions={<button type="button">Open log</button>}
      />,
    );
    const band = screen.getByTestId('status-rollup');
    expect(band.dataset.state).toBe('warn');
    expect(within(band).getByText('Attention')).toBeDefined();
    expect(within(band).getByRole('heading', { name: 'Reflector dropped frames' })).toBeDefined();
    expect(within(band).getByText('See the run log.')).toBeDefined();
    expect(within(band).getByRole('button', { name: 'Open log' })).toBeDefined();
    expect(
      within(band)
        .getAllByRole('term')
        .map((term) => term.textContent),
    ).toEqual(['Frames', 'Loss', 'Jitter', 'Latency']);
    expect(within(band).getByText('2.1%')).toBeDefined();
  });

  it('refuses to print figures while the state is unknown', () => {
    render(
      <StatusRollup state="unknown" stateLabels={LABELS} headline="No data" figures={FIGURES} />,
    );
    expect(screen.queryByText('1.2M')).toBeNull();
    expect(screen.getAllByText('—')).toHaveLength(4);
  });

  it('keeps an idle dot still and renders no empty figure list', () => {
    const { container } = render(
      <StatusRollup state="idle" stateLabels={LABELS} headline="Nothing running" />,
    );
    expect(container.querySelector('.motion-safe\\:animate-pulse')).toBeNull();
    expect(container.querySelector('dl')).toBeNull();
    expect(screen.getByText('Idle')).toBeDefined();
  });
});

describe('PageLoader', () => {
  it('announces its label', () => {
    render(<PageLoader label="Loading" className="extra" />);
    const status = screen.getByRole('status');
    expect(status.textContent).toBe('Loading');
    expect(status.className).toContain('extra');
  });
});
