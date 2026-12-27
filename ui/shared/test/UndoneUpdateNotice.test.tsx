import { cleanup, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { type UndoneUpdate, UndoneUpdateNotice } from '../src/UndoneUpdateNotice.js';

const labels = {
  title: '1.2.0 was undone on 24 December',
  causes: {
    start_limit: 'still starting after 30 minutes',
    start_silent: 'stopped getting on',
    cut_short: 'cut off twice in a row',
    no_room: 'could not have been undone',
    no_data_room: 'the disk of the data is short',
    failed: 'did not work',
  },
  waitsForNewer: 'waits for a newer release',
  waitsForRoom: 'waits until 900 MB are free',
  waitsUntil: 'tried again after 31 December',
  triedAgain: 'the next automatic update tries it',
  onRequestOnly: 'press Install to try it again',
  log: 'The last lines of its log',
};

const undone: UndoneUpdate = {
  version: '1.2.0',
  at: '2026-12-24T03:00:00Z',
  cause: 'failed',
  held: true,
};

const text = (id: string) => screen.getByTestId(id).textContent;

afterEach(cleanup);

describe('UndoneUpdateNotice', () => {
  it('names the release without interrupting a screen reader', () => {
    render(<UndoneUpdateNotice undone={undone} mode="automatic" labels={labels} />);
    expect(screen.getByRole('status').textContent).toContain(labels.title);
  });

  it.each([
    ['start_limit', labels.causes.start_limit],
    ['start_silent', labels.causes.start_silent],
    ['cut_short', labels.causes.cut_short],
    ['no_room', labels.causes.no_room],
    ['no_data_room', labels.causes.no_data_room],
    ['failed', labels.causes.failed],
    ['a cause of a later release', labels.causes.failed],
    ['toString', labels.causes.failed],
  ])('says why for %s', (cause, why) => {
    render(<UndoneUpdateNotice undone={{ ...undone, cause }} mode="automatic" labels={labels} />);
    expect(text('undone-update-cause')).toBe(why);
  });

  const until = '2026-12-31T03:00:00Z';
  it.each([
    ['held without a date', { held: true }, 'automatic', labels.waitsForNewer],
    ['held until a date', { held: true, until }, 'automatic', labels.waitsUntil],
    ['past its date', { held: false, until }, 'automatic', labels.triedAgain],
    ['held in Check mode', { held: true, until }, 'check', labels.onRequestOnly],
    ['past its date in Check mode', { held: false, until }, 'check', labels.onRequestOnly],
  ] as const)('says what happens next to one %s', (_, state, mode, next) => {
    render(
      <UndoneUpdateNotice
        undone={{ ...undone, cause: 'start_limit', ...state }}
        mode={mode}
        labels={labels}
      />,
    );
    expect(text('undone-update-next')).toBe(next);
  });

  it.each([
    ['no_room', 'no date', undefined, labels.waitsForRoom],
    ['no_data_room', 'no date', undefined, labels.waitsForRoom],
    ['no_room', 'a date, after another try', until, labels.waitsUntil],
  ])('says what a release without room waits for: %s with %s', (cause, _, date, next) => {
    render(
      <UndoneUpdateNotice
        undone={{ ...undone, cause, until: date }}
        mode="automatic"
        labels={labels}
      />,
    );
    expect(text('undone-update-next')).toBe(next);
  });

  it('shows the log lines as text, never as HTML', async () => {
    const lines = ['<img src=x onerror=alert(1)>', '<b>bold</b> &amp; [link](javascript:alert(1))'];
    const { container } = render(
      <UndoneUpdateNotice
        undone={undone}
        mode="automatic"
        labels={labels}
        loadLog={() => Promise.resolve(lines)}
      />,
    );
    const log = await screen.findByTestId('undone-update-log');
    expect(log.querySelector('pre')?.textContent).toBe(lines.join('\n'));
    expect(container.querySelector('img, b, a')).toBeNull();
  });

  it('has no heading for a log without lines, as on Windows', async () => {
    const loadLog = vi.fn(() => Promise.resolve([]));
    render(
      <UndoneUpdateNotice undone={undone} mode="automatic" labels={labels} loadLog={loadLog} />,
    );
    await waitFor(() => expect(loadLog).toHaveBeenCalledOnce());
    await loadLog.mock.results[0]?.value;
    expect(screen.queryByText(labels.log)).toBeNull();
  });

  it('asks once per update, whatever function it is given', async () => {
    const loadLog = vi.fn((version: string) => Promise.resolve([`log of ${version}`]));
    const notice = (version: string) => (
      <UndoneUpdateNotice
        undone={{ ...undone, version }}
        mode="automatic"
        labels={labels}
        loadLog={() => loadLog(version)}
      />
    );
    const { rerender } = render(notice('1.2.0'));
    await screen.findByText('log of 1.2.0');
    rerender(notice('1.2.0'));
    expect(loadLog).toHaveBeenCalledTimes(1);
    rerender(notice('1.3.0'));
    expect(screen.queryByText('log of 1.2.0')).toBeNull();
    await screen.findByText('log of 1.3.0');
  });

  it('hands a failure to the product, which can leave it out', async () => {
    const loadLog = () => Promise.reject(new Error('no permission'));
    const notice = (renderLogError?: (error: unknown) => string) => (
      <UndoneUpdateNotice
        undone={undone}
        mode="automatic"
        labels={labels}
        loadLog={loadLog}
        renderLogError={renderLogError}
      />
    );
    render(notice((error) => String(error)));
    await screen.findByText('Error: no permission');
    cleanup();
    render(notice());
    await Promise.resolve();
    expect(screen.queryByTestId('undone-update-log')).toBeNull();
    expect(text('undone-update-cause')).toBe(labels.causes.failed);
  });

  it('ignores an answer that comes after it is gone', async () => {
    let answer: (lines: string[]) => void = () => {};
    let refuse: (error: unknown) => void = () => {};
    const late = [
      new Promise<string[]>((resolve) => {
        answer = resolve;
      }),
      new Promise<string[]>((_, reject) => {
        refuse = reject;
      }),
    ];
    const renderLogError = vi.fn();
    for (const promise of late) {
      const { unmount } = render(
        <UndoneUpdateNotice
          undone={undone}
          mode="automatic"
          labels={labels}
          loadLog={() => promise}
          renderLogError={renderLogError}
        />,
      );
      unmount();
    }
    answer(['late']);
    refuse(new Error('late'));
    await Promise.allSettled(late);
    expect(screen.queryByTestId('undone-update')).toBeNull();
    expect(renderLogError).not.toHaveBeenCalled();
  });

  it("shows the product's Install button", () => {
    render(
      <UndoneUpdateNotice
        undone={undone}
        mode="automatic"
        labels={labels}
        action={<button type="button">Install 1.2.0</button>}
      />,
    );
    expect(screen.getByRole('button', { name: 'Install 1.2.0' })).toBeTruthy();
  });

  it('says only what happened while updates are off', () => {
    render(<UndoneUpdateNotice undone={undone} mode="off" labels={labels} />);
    expect(text('undone-update-cause')).toBe(labels.causes.failed);
    expect(screen.queryByTestId('undone-update-next')).toBeNull();
  });
});
