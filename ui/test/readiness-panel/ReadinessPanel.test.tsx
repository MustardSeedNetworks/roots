// @vitest-environment jsdom
// The panel on its own, as a product's Settings renders it: its own copy and
// test IDs, no wizard around it.
import { expectNoAxeViolations } from '@mustardseednetworks/ui-shared/test/a11y';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { ReadinessReport } from '../../src/readiness.js';
import {
  type ReadinessCapability,
  ReadinessPanel,
  type ReadinessPanelCopy,
  type ReadinessPanelTestIds,
} from '../../src/readiness-panel/index.js';
import { apiError, readinessFixtures } from '../setup/fixtures.js';

afterEach(cleanup);

const copy: ReadinessPanelCopy = {
  loading: 'Checking the host',
  retry: 'Try again',
  rateLimited: (seconds) =>
    seconds === undefined ? 'Slow down.' : `Slow down for ${String(seconds)}s.`,
  allReady: 'Nothing left to do.',
  pending: 'Some items need you.',
  state: { ready: 'OK', missing: 'Not installed', approve: 'Approve me', consent: 'Allow me' },
  installer: 'Fix:',
  approve: 'Allow',
  approvePassword: 'Password',
  approveSubmit: 'Allow now',
  consentOn: (os) => `${os} steps:`,
  openSettings: 'Open system settings',
  recheck: 'Recheck',
};

const ids: ReadinessPanelTestIds = {
  item: 'settings-readiness-item',
  approve: 'settings-readiness-approve',
  password: 'settings-readiness-password',
  approveSubmit: 'settings-readiness-approve-submit',
  recheck: 'settings-readiness-recheck',
  error: 'settings-readiness-error',
  retry: 'settings-readiness-retry',
};

function capability(
  reports: ReadinessReport[],
  approve: ReadinessCapability['approve'] = vi.fn(() => Promise.resolve()),
): ReadinessCapability {
  const queue = [...reports];
  return {
    load: vi.fn(
      () =>
        Promise.resolve(queue.length > 1 ? queue.shift() : queue[0]) as Promise<ReadinessReport>,
    ),
    approve,
  };
}

function renderPanel(readiness: ReadinessCapability) {
  return render(<ReadinessPanel readiness={readiness} copy={copy} ids={ids} />);
}

async function approveWith(password: string) {
  fireEvent.click(await screen.findByTestId(ids.approve));
  fireEvent.change(screen.getByTestId(ids.password), { target: { value: password } });
  fireEvent.click(screen.getByTestId(ids.approveSubmit));
}

describe('ReadinessPanel rows', () => {
  test.each(Object.entries(readinessFixtures))('%s renders accessibly', async (_name, report) => {
    const { container } = renderPanel(capability([report]));
    const item = await screen.findByTestId(ids.item);
    const [first] = report.items;
    expect(item.dataset.itemId).toBe(first?.id);
    expect(item.dataset.state).toBe(first?.state);
    expect(within(item).getAllByText(copy.state[first?.state ?? 'ready'])).not.toHaveLength(0);
    await expectNoAxeViolations(container);
  });

  test('a ready report says so and offers no wizard controls', async () => {
    renderPanel(capability([readinessFixtures.ready]));
    expect(await screen.findByText(copy.allReady)).toBeTruthy();
    expect(screen.queryByRole('button')).toBeNull();
  });

  test('a missing item names the installer remedy', async () => {
    renderPanel(capability([readinessFixtures.missing]));
    expect((await screen.findByTestId(ids.item)).textContent).toContain(
      'Fix: The installer offers Npcap; run it again and accept.',
    );
    expect(screen.getByText(copy.pending)).toBeTruthy();
  });
});

describe('ReadinessPanel approve', () => {
  test('approves through a REST route, then reloads', async () => {
    const approve = vi.fn(() => Promise.resolve());
    const readiness = capability([readinessFixtures.approve, readinessFixtures.ready], approve);
    renderPanel(readiness);
    await approveWith('pw');
    expect(await screen.findByText(copy.allReady)).toBeTruthy();
    expect(approve).toHaveBeenCalledWith(
      { route: '/api/v1/interfaces/eth1/approve' },
      'pw',
      expect.any(AbortSignal),
    );
    expect(readiness.load).toHaveBeenCalledTimes(2);
  });

  test('approves through a Connect procedure', async () => {
    const approve = vi.fn(() => Promise.resolve());
    const procedure = '/trellis.daemon.v1.DaemonService/ApproveCaptureAdapter';
    const report: ReadinessReport = {
      ready: false,
      items: [{ id: 'adapter', state: 'approve', title: 'Adapter', action: { procedure } }],
    };
    renderPanel(capability([report, readinessFixtures.ready], approve));
    expect(await screen.findByRole('button', { name: 'Allow: Adapter' })).toBeTruthy();
    await approveWith('pw');
    expect(await screen.findByText(copy.allReady)).toBeTruthy();
    expect(approve).toHaveBeenCalledWith({ procedure }, 'pw', expect.any(AbortSignal));
  });

  test('a wrong password marks the field and is not retried', async () => {
    const approve = vi.fn(() =>
      Promise.reject(
        apiError({ code: 'permission_denied', field: 'password', message: 'Wrong password.' }),
      ),
    );
    renderPanel(capability([readinessFixtures.approve], approve));
    await approveWith('bad');
    expect((await screen.findByRole('alert')).textContent).toBe('Wrong password.');
    expect(screen.getByTestId(ids.password).getAttribute('aria-invalid')).toBe('true');
    expect(approve).toHaveBeenCalledOnce();
  });

  test('a rate-limited approval shows the panel copy under the error test ID', async () => {
    const approve = vi.fn(() => Promise.reject(apiError({ code: 'rate_limited', retryAfter: 30 })));
    renderPanel(capability([readinessFixtures.approve], approve));
    await approveWith('pw');
    expect((await screen.findByTestId(ids.error)).textContent).toBe('Slow down for 30s.');
  });
});

describe('ReadinessPanel consent', () => {
  test('lists the OS steps and rechecks on request', async () => {
    const readiness = capability([readinessFixtures.consentWithDeepLink, readinessFixtures.ready]);
    renderPanel(readiness);
    const item = await screen.findByTestId(ids.item);
    expect(within(item).getByText('darwin steps:')).toBeTruthy();
    expect(within(item).getByRole('link', { name: copy.openSettings })).toBeTruthy();
    fireEvent.click(screen.getByTestId(ids.recheck));
    expect(await screen.findByText(copy.allReady)).toBeTruthy();
  });
});

describe('ReadinessPanel load errors', () => {
  test('a failed load shows the error and retries', async () => {
    const readiness: ReadinessCapability = {
      load: vi
        .fn<ReadinessCapability['load']>()
        .mockRejectedValueOnce(apiError({ code: 'unavailable', message: 'Down.', hint: 'Later.' }))
        .mockResolvedValueOnce(readinessFixtures.ready),
      approve: vi.fn(),
    };
    renderPanel(readiness);
    expect(screen.getByText(copy.loading)).toBeTruthy();
    expect((await screen.findByTestId(ids.error)).textContent).toContain('Down.Later.Try again');
    fireEvent.click(screen.getByTestId(ids.retry));
    expect(await screen.findByText(copy.allReady)).toBeTruthy();
  });

  test('a rate-limited load uses the panel copy', async () => {
    const readiness: ReadinessCapability = {
      load: vi.fn(() => Promise.reject(apiError({ code: 'rate_limited' }))),
      approve: vi.fn(),
    };
    renderPanel(readiness);
    expect((await screen.findByTestId(ids.error)).textContent).toContain('Slow down.');
  });
});
