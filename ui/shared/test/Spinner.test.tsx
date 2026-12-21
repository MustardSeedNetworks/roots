import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Button } from '../src/Button.js';
import { PageLoader } from '../src/PageLoader.js';
import { Spinner } from '../src/Spinner.js';

afterEach(cleanup);

describe('Spinner', () => {
  it('is decoration without a label', () => {
    render(<Spinner />);
    expect(screen.queryByRole('status')).toBeNull();
    expect(screen.getByTestId('spinner').getAttribute('aria-hidden')).toBe('true');
  });

  it('announces its label as a status, visually hidden', () => {
    render(<Spinner label="Loading devices" />);
    const status = screen.getByRole('status');
    expect(status.textContent).toBe('Loading devices');
    expect(screen.getByText('Loading devices').className).toContain('sr-only');
  });

  it.each([
    ['sm', 'h-4'],
    ['md', 'h-6'],
    ['lg', 'h-8'],
  ] as const)('is %s at %s, spinning only when motion is allowed', (size, height) => {
    render(<Spinner size={size} />);
    const { classList } = screen.getByTestId('spinner');
    expect(classList.contains(height)).toBe(true);
    expect(classList.contains('motion-safe:animate-spin')).toBe(true);
  });

  it('takes the text colour, so it reads inside a primary button', () => {
    render(<Spinner />);
    expect(screen.getByTestId('spinner').getAttribute('class')).not.toMatch(/\btext-/);
  });

  it('is the one indicator Button loading and PageLoader render', () => {
    render(
      <>
        <Button loading>Save</Button>
        <PageLoader label="Loading" />
      </>,
    );
    expect(screen.getAllByTestId('spinner')).toHaveLength(2);
  });
});
