import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { HostCommand } from '../src/HostCommand.js';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const labels = { copy: 'Copy', copied: 'Copied', failed: 'Copy failed' };
const command = 'sudo systemctl enable --now widget-update.path';

it('says where to run the command, and copies exactly that', async () => {
  const writeText = vi.fn(() => Promise.resolve());
  vi.stubGlobal('navigator', { clipboard: { writeText } });
  render(<HostCommand command={command} where="In a terminal" labels={labels} data-testid="fix" />);
  expect(screen.getByTestId('fix-where').textContent).toBe('In a terminal');
  expect(screen.getByTestId('fix').textContent).toBe(command);

  fireEvent.click(screen.getByTestId('fix-copy'));
  await act(async () => {});
  expect(writeText).toHaveBeenCalledExactlyOnceWith(command);
  expect(screen.getByTestId('fix-copy').textContent).toBe('Copied');
});

it('says and reports that the clipboard refused', async () => {
  vi.stubGlobal('navigator', {});
  const onError = vi.fn();
  render(<HostCommand command={command} where="In a terminal" labels={labels} onError={onError} />);
  fireEvent.click(screen.getByTestId('host-command-copy'));
  await act(async () => {});
  expect(screen.getByTestId('host-command-copy').textContent).toBe('Copy failed');
  expect(onError).toHaveBeenCalledOnce();
});
