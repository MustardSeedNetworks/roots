// @vitest-environment jsdom
import { expectNoAxeViolations } from '@mustardseednetworks/ui-shared/test/a11y';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { HostStep } from '../../src/hoststep.js';
import {
  type AccountErrors,
  AccountStep,
  type AccountValues,
} from '../../src/setup/AccountStep.js';
import { copy, ids, pending } from './fixtures.js';

afterEach(cleanup);

function Harness({
  initial = { code: '', username: 'admin', password: '' },
  codeFromLink = false,
  codeStep = pending.setupCodeStep,
  noCodeStep = false,
  expiresAt,
  errors = {},
  onContinue = () => {},
}: {
  initial?: AccountValues;
  codeFromLink?: boolean;
  codeStep?: HostStep | undefined;
  noCodeStep?: boolean;
  expiresAt?: string;
  errors?: AccountErrors;
  onContinue?: () => void;
}) {
  const [values, setValues] = useState(initial);
  return (
    <AccountStep
      values={values}
      onChange={setValues}
      codeFromLink={codeFromLink}
      codeStep={noCodeStep ? undefined : codeStep}
      expiresAt={expiresAt}
      errors={errors}
      onContinue={onContinue}
      copy={copy}
      ids={ids}
    />
  );
}

describe('AccountStep', () => {
  test('copies the host command, and the command wraps instead of scrolling', async () => {
    const writeText = vi.fn(() => Promise.resolve());
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    render(<Harness />);
    const command = screen.getByText('sudo cat /var/lib/p/setup/code').closest('pre');
    expect(command?.className).toContain('whitespace-pre-wrap');
    expect(command?.className).toContain('break-all');
    expect(command?.className).not.toContain('overflow-x-auto');
    const button = screen.getByTestId(ids.codeStepCopy);
    expect(button.textContent).toBe('Copy');
    fireEvent.click(button);
    expect(writeText).toHaveBeenCalledWith('sudo cat /var/lib/p/setup/code');
    expect(await screen.findByText('Copied')).toBe(button);
  });

  test('a refused or missing clipboard leaves the button as it was', async () => {
    const writeText = vi.fn(() => Promise.reject(new Error('denied')));
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    render(<Harness />);
    const button = screen.getByTestId(ids.codeStepCopy);
    fireEvent.click(button);
    await Promise.resolve();
    expect(writeText).toHaveBeenCalledOnce();
    expect(button.textContent).toBe('Copy');
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true });
    fireEvent.click(button);
    expect(button.textContent).toBe('Copy');
  });

  test('asks for the code with the host command when the link carried none', async () => {
    const { container } = render(<Harness expiresAt="2026-12-19T12:15:00Z" />);
    expect(screen.getByTestId(ids.codeStep).textContent).toContain(
      'sudo cat /var/lib/p/setup/code',
    );
    expect(screen.getByText('In a terminal on the host:')).toBeTruthy();
    expect(screen.getByLabelText(/Setup code/)).toBe(screen.getByTestId(ids.codeInput));
    expect(screen.getByText('Code expires 2026-12-19T12:15:00.000Z')).toBeTruthy();
    await expectNoAxeViolations(container);
  });

  test('names the PowerShell step on Windows hosts', () => {
    render(
      <Harness
        codeStep={{ file: 'C:\\code', command: 'Get-Content C:\\code', shell: 'powershell-admin' }}
      />,
    );
    expect(screen.getByText('In PowerShell as administrator:')).toBeTruthy();
  });

  test('shows no code field when the link carried the code', () => {
    render(<Harness codeFromLink initial={{ code: 'abc', username: 'admin', password: '' }} />);
    expect(screen.queryByTestId(ids.codeInput)).toBeNull();
    expect(screen.queryByTestId(ids.codeStep)).toBeNull();
    expect(screen.getByText(copy.account.codeFromLink)).toBeTruthy();
  });

  test('asks for the code without a host step when the status sent none', () => {
    render(<Harness noCodeStep />);
    expect(screen.queryByTestId(ids.codeStep)).toBeNull();
    expect(screen.getByTestId(ids.codeInput)).toBeTruthy();
  });

  test('offers the default username and a new password for the password manager', () => {
    render(<Harness />);
    const username = screen.getByTestId(ids.usernameInput) as HTMLInputElement;
    const password = screen.getByTestId(ids.passwordInput) as HTMLInputElement;
    expect(username.value).toBe('admin');
    expect(username.autocomplete).toBe('username');
    expect(password.type).toBe('password');
    expect(password.autocomplete).toBe('new-password');
    expect(screen.getByLabelText(/Password/)).toBe(password);
  });

  test('refuses empty fields without leaving the step, and clears an error on typing', () => {
    const onContinue = vi.fn();
    render(<Harness initial={{ code: '', username: ' ', password: '' }} onContinue={onContinue} />);
    fireEvent.click(screen.getByTestId(ids.accountContinue));
    expect(onContinue).not.toHaveBeenCalled();
    expect(screen.getAllByRole('alert').map((a) => a.textContent)).toEqual([
      'Required',
      'Required',
      'Required',
    ]);
    fireEvent.change(screen.getByTestId(ids.codeInput), { target: { value: 'c0de' } });
    expect(screen.getAllByRole('alert')).toHaveLength(2);
  });

  test('continues on Enter once every field is filled', () => {
    const onContinue = vi.fn();
    render(<Harness onContinue={onContinue} />);
    fireEvent.change(screen.getByTestId(ids.usernameInput), { target: { value: 'ops' } });
    expect((screen.getByTestId(ids.usernameInput) as HTMLInputElement).value).toBe('ops');
    fireEvent.change(screen.getByTestId(ids.codeInput), { target: { value: 'c0de' } });
    fireEvent.change(screen.getByTestId(ids.passwordInput), { target: { value: 'pw' } });
    fireEvent.submit(screen.getByTestId(ids.passwordInput));
    expect(onContinue).toHaveBeenCalledOnce();
  });

  test('shows a field the server refused', () => {
    render(<Harness errors={{ username: 'Names cannot contain spaces.' }} />);
    const username = screen.getByTestId(ids.usernameInput);
    expect(username.getAttribute('aria-invalid')).toBe('true');
    expect(screen.getByRole('alert').textContent).toBe('Names cannot contain spaces.');
  });
});
