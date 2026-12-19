import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { NotFound } from '../src/NotFound.js';

afterEach(cleanup);

describe('NotFound', () => {
  it('names the region and offers the way out under the product header', () => {
    render(
      <NotFound
        title="Page not found"
        hint="Check the address."
        action={<a href="/">Home</a>}
        header={<h1>Seed</h1>}
      />,
    );
    const region = screen.getByRole('region', { name: 'Page not found' });
    expect(region.dataset.testid).toBe('not-found');
    expect(screen.getByRole('heading', { name: 'Seed' })).toBeDefined();
    expect(screen.getByText('Check the address.')).toBeDefined();
    expect(screen.getByRole('link', { name: 'Home' }).getAttribute('href')).toBe('/');
  });
});
