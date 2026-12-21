// @vitest-environment jsdom
// The readiness step's visual fixtures: one rendered report per state (roots
// has no Storybook; see README "Setup wizard"), each checked by axe.
import { expectNoAxeViolations } from '@mustardseednetworks/ui-shared/test/a11y';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { ReadinessReport } from '../../src/readiness.js';
import type { ReadinessCapability } from '../../src/setup/adapter.js';
import { ReadinessStep } from '../../src/setup/ReadinessStep.js';
import { apiError, copy, ids, readinessFixtures } from './fixtures.js';

afterEach(cleanup);

function capability(
  reports: ReadinessReport[],
  approve: ReadinessCapability['approve'] = vi.fn(() => Promise.resolve()),
): ReadinessCapability {
  const queue = [...reports];
  return {
    load: vi.fn(() => {
      const next = queue.length > 1 ? queue.shift() : queue[0];
      return next ? Promise.resolve(next) : Promise.reject(new Error('no report'));
    }),
    approve,
  };
}

function renderStep(readiness: ReadinessCapability) {
  const onNext = vi.fn();
  const view = render(
    <ReadinessStep readiness={readiness} onNext={onNext} copy={copy} ids={ids} />,
  );
  return { ...view, onNext };
}

async function row() {
  return screen.findByTestId(ids.readinessItem);
}

describe('ReadinessStep fixtures', () => {
  test.each(Object.entries(readinessFixtures))('%s renders accessibly', async (_name, report) => {
    const { container } = renderStep(capability([report]));
    const item = await row();
    const [first] = report.items;
    expect(item.dataset.itemId).toBe(first?.id);
    expect(item.dataset.state).toBe(first?.state);
    expect(
      within(item).getAllByText(copy.readiness.state[first?.state ?? 'ready']),
    ).not.toHaveLength(0);
    await expectNoAxeViolations(container);
  });

  test('ready: says the host is ready and continues', async () => {
    const { onNext } = renderStep(capability([readinessFixtures.ready]));
    expect(await screen.findByText(copy.readiness.allReady)).toBeTruthy();
    fireEvent.click(screen.getByTestId(ids.readinessContinue));
    expect(onNext).toHaveBeenCalledOnce();
  });

  test('missing: names the installer remedy and lets the operator continue', async () => {
    const { onNext } = renderStep(capability([readinessFixtures.missing]));
    const item = await row();
    expect(item.textContent).toContain('Capture needs the Npcap driver.');
    expect(item.textContent).toContain(
      'Installer: The installer offers Npcap; run it again and accept.',
    );
    expect(screen.getByText(copy.readiness.pending)).toBeTruthy();
    fireEvent.click(screen.getByTestId(ids.readinessContinue));
    expect(onNext).toHaveBeenCalledOnce();
  });

  test('consent: per-OS steps and a re-check, no settings link off the host', async () => {
    const readiness = capability([readinessFixtures.consent, readinessFixtures.ready]);
    renderStep(readiness);
    const item = await row();
    expect(within(item).getByText('On darwin:')).toBeTruthy();
    expect(
      within(item)
        .getAllByRole('listitem')
        .map((li) => li.textContent),
    ).toEqual(['Open Privacy & Security.', 'Turn on Location Services for the helper.']);
    expect(within(item).queryByRole('link')).toBeNull();
    fireEvent.click(screen.getByTestId(ids.readinessRecheck));
    expect(await screen.findByText(copy.readiness.allReady)).toBeTruthy();
    expect(readiness.load).toHaveBeenCalledTimes(2);
  });

  test('consent: the deep link opens the OS settings when the browser is on the host', async () => {
    renderStep(capability([readinessFixtures.consentWithDeepLink]));
    const link = within(await row()).getByRole('link', { name: copy.readiness.openSettings });
    expect(link.getAttribute('href')).toBe(
      'x-apple.systempreferences:com.apple.preference.security?Privacy_LocationServices',
    );
  });
});

describe('ReadinessStep approve', () => {
  test('approves through the step-up route, then reloads the report', async () => {
    const approve = vi.fn(() => Promise.resolve());
    const readiness = capability([readinessFixtures.approve, readinessFixtures.ready], approve);
    renderStep(readiness);
    fireEvent.click(await screen.findByRole('button', { name: 'Approve: Interface eth1' }));
    const password = screen.getByTestId(ids.readinessPassword) as HTMLInputElement;
    expect(document.activeElement).toBe(password);
    expect(password.autocomplete).toBe('current-password');
    expect((screen.getByTestId(ids.readinessApproveSubmit) as HTMLButtonElement).disabled).toBe(
      true,
    );
    fireEvent.change(password, { target: { value: 'pw' } });
    fireEvent.submit(password);
    expect(await screen.findByText(copy.readiness.allReady)).toBeTruthy();
    expect(approve).toHaveBeenCalledOnce();
    expect(approve).toHaveBeenCalledWith(
      { route: '/api/v1/interfaces/eth1/approve' },
      'pw',
      expect.any(AbortSignal),
    );
  });

  test('passes a Connect procedure through to the product adapter', async () => {
    const approve = vi.fn(() => Promise.resolve());
    const procedure = '/trellis.daemon.v1.DaemonService/ApproveCaptureAdapter';
    const viaProcedure: ReadinessReport = {
      ready: false,
      items: [{ id: 'adapter', state: 'approve', title: 'Adapter', action: { procedure } }],
    };
    renderStep(capability([viaProcedure, readinessFixtures.ready], approve));
    fireEvent.click(await screen.findByRole('button', { name: 'Approve: Adapter' }));
    const password = screen.getByTestId(ids.readinessPassword);
    fireEvent.change(password, { target: { value: 'pw' } });
    fireEvent.submit(password);
    expect(await screen.findByText(copy.readiness.allReady)).toBeTruthy();
    expect(approve).toHaveBeenCalledWith({ procedure }, 'pw', expect.any(AbortSignal));
  });

  test('a wrong password stays on the field and is never retried', async () => {
    const approve = vi.fn(() =>
      Promise.reject(
        apiError({ code: 'permission_denied', field: 'password', message: 'Wrong password.' }),
      ),
    );
    renderStep(capability([readinessFixtures.approve], approve));
    fireEvent.click(await screen.findByTestId(ids.readinessApprove));
    fireEvent.change(screen.getByTestId(ids.readinessPassword), { target: { value: 'bad' } });
    fireEvent.click(screen.getByTestId(ids.readinessApproveSubmit));
    expect((await screen.findByRole('alert')).textContent).toBe('Wrong password.');
    const password = screen.getByTestId(ids.readinessPassword) as HTMLInputElement;
    expect(password.getAttribute('aria-invalid')).toBe('true');
    expect(password.value).toBe('');
    expect(approve).toHaveBeenCalledOnce();
  });

  test('any other failure shows its message and hint', async () => {
    const approve = vi.fn(() =>
      Promise.reject(
        apiError({ code: 'internal', message: 'Approval failed.', hint: 'See the log.' }),
      ),
    );
    renderStep(capability([readinessFixtures.approve], approve));
    fireEvent.click(await screen.findByTestId(ids.readinessApprove));
    fireEvent.change(screen.getByTestId(ids.readinessPassword), { target: { value: 'pw' } });
    fireEvent.click(screen.getByTestId(ids.readinessApproveSubmit));
    expect((await screen.findByTestId(ids.stepError)).textContent).toBe(
      'Approval failed.See the log.',
    );
  });
});

describe('ReadinessStep focus', () => {
  const two: ReadinessReport = {
    ready: false,
    items: [
      readinessFixtures.approve.items[0] as ReadinessReport['items'][number],
      readinessFixtures.consent.items[0] as ReadinessReport['items'][number],
    ],
  };
  const approved: ReadinessReport = {
    ready: false,
    items: [
      { id: 'interface', state: 'ready', title: 'Interface eth1' },
      readinessFixtures.consent.items[0] as ReadinessReport['items'][number],
    ],
  };

  function rowOf(id: string) {
    const found = screen.getAllByTestId(ids.readinessItem).find((r) => r.dataset.itemId === id);
    if (!found) throw new Error(`no row ${id}`);
    return found;
  }

  test('an approved row keeps focus while the rest of the report stays', async () => {
    renderStep(capability([two, approved]));
    fireEvent.click(await screen.findByTestId(ids.readinessApprove));
    fireEvent.change(screen.getByTestId(ids.readinessPassword), { target: { value: 'pw' } });
    fireEvent.click(screen.getByTestId(ids.readinessApproveSubmit));
    await vi.waitFor(() => expect(rowOf('interface').dataset.state).toBe('ready'));
    expect(document.activeElement).toBe(rowOf('interface'));
    expect(rowOf('location').dataset.state).toBe('consent');
  });

  test('Check again keeps the report on screen while it reloads', async () => {
    let finish: (r: ReadinessReport) => void = () => {};
    const readiness: ReadinessCapability = {
      load: vi
        .fn<ReadinessCapability['load']>()
        .mockResolvedValueOnce(two)
        .mockImplementationOnce(
          () =>
            new Promise((r) => {
              finish = r;
            }),
        ),
      approve: vi.fn(),
    };
    renderStep(readiness);
    await screen.findAllByTestId(ids.readinessItem);
    fireEvent.click(screen.getByTestId(ids.readinessRecheck));
    expect(document.activeElement).toBe(rowOf('location'));
    expect(screen.getAllByTestId(ids.readinessItem)).toHaveLength(2);
    expect(screen.getByRole('list', { busy: true })).toBeTruthy();
    finish(approved);
    await vi.waitFor(() => expect(screen.queryByRole('list', { busy: true })).toBeNull());
  });

  test('a failed reload keeps the last report and offers Retry', async () => {
    const readiness: ReadinessCapability = {
      load: vi
        .fn<ReadinessCapability['load']>()
        .mockResolvedValueOnce(two)
        .mockRejectedValueOnce(apiError({ code: 'internal', message: 'Down.' })),
      approve: vi.fn(),
    };
    renderStep(readiness);
    await screen.findAllByTestId(ids.readinessItem);
    fireEvent.click(screen.getByTestId(ids.readinessRecheck));
    expect((await screen.findByTestId(ids.stepError)).textContent).toContain('Down.');
    expect(screen.getAllByTestId(ids.readinessItem)).toHaveLength(2);
  });
});

describe('ReadinessStep load', () => {
  test('shows a failed report with Retry, then the report', async () => {
    const readiness: ReadinessCapability = {
      load: vi
        .fn<ReadinessCapability['load']>()
        .mockRejectedValueOnce(
          apiError({ code: 'unavailable', message: 'Down.', hint: 'Try later.' }),
        )
        .mockResolvedValueOnce(readinessFixtures.ready),
      approve: vi.fn(),
    };
    renderStep(readiness);
    expect(screen.getByText(copy.loading)).toBeTruthy();
    expect((await screen.findByTestId(ids.stepError)).textContent).toContain('Down.Try later.');
    fireEvent.click(screen.getByTestId(ids.retry));
    expect(await screen.findByText(copy.readiness.allReady)).toBeTruthy();
  });

  test('ignores a report that arrives after the step is gone', async () => {
    let resolve: (r: ReadinessReport) => void = () => {};
    const readiness: ReadinessCapability = {
      load: vi.fn(
        () =>
          new Promise<ReadinessReport>((r) => {
            resolve = r;
          }),
      ),
      approve: vi.fn(),
    };
    const { unmount } = renderStep(readiness);
    unmount();
    resolve(readinessFixtures.ready);
    await Promise.resolve();
    expect(vi.mocked(readiness.load).mock.calls[0]?.[0].aborted).toBe(true);
  });

  test('ignores a failure that arrives after the step is gone', async () => {
    let reject: (e: unknown) => void = () => {};
    const readiness: ReadinessCapability = {
      load: vi.fn(
        () =>
          new Promise<ReadinessReport>((_r, j) => {
            reject = j;
          }),
      ),
      approve: vi.fn(),
    };
    const { unmount } = renderStep(readiness);
    unmount();
    reject(new DOMException('aborted', 'AbortError'));
    await Promise.resolve();
    expect(vi.mocked(readiness.load).mock.calls[0]?.[0].aborted).toBe(true);
  });
});
