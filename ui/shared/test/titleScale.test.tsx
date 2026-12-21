/**
 * Shared components cannot use the scale classes yet (vocabulary.test: a
 * product that has not imported scale.css would render them as nothing), so
 * they spell out the same utilities. This pins each title to the scale step it
 * stands for, so a component cannot drift from the products' headings.
 */
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ErrorBoundary } from '../src/ErrorBoundary.js';
import { FormSection } from '../src/FormSection.js';
import { PageHeader } from '../src/PageHeader.js';

afterEach(cleanup);

const scale = readFileSync(join(import.meta.dirname, '..', 'theme', 'msn-scale.css'), 'utf8');

/** The utilities a scale class applies, without the colour. */
function step(name: string): string[] {
  const body = new RegExp(`\\.${name} \\{\\s*@apply ([^;]+);`).exec(scale)?.[1] ?? '';
  return body.split(/\s+/).filter((utility) => utility !== '' && !utility.startsWith('text-text-'));
}

function classes(element: Element): string[] {
  return (element.getAttribute('class') ?? '').split(/\s+/);
}

function Boom(): never {
  throw new Error('boom');
}

describe('shared titles follow the type scale', () => {
  it('the page title is .heading-1, in PageHeader and in the app error fallback', () => {
    render(
      <PageHeader
        kicker="Module"
        title="Devices"
        breadcrumbs={[{ label: 'Devices' }]}
        breadcrumbsLabel="Breadcrumb"
      />,
    );
    expect(classes(screen.getByRole('heading', { level: 1 }))).toEqual(
      expect.arrayContaining(step('heading-1')),
    );
    cleanup();
    // React reports the caught render error on console.error; the boundary is the subject here.
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    render(
      <ErrorBoundary
        labels={{ title: 'Something went wrong', description: 'Reload.', reload: 'Reload' }}
      >
        <Boom />
      </ErrorBoundary>,
    );
    expect(classes(screen.getByRole('heading', { level: 1 }))).toEqual(
      expect.arrayContaining(step('heading-1')),
    );
  });

  it('a form section legend is .section-title', () => {
    render(
      <FormSection title="Network">
        <input aria-label="Address" />
      </FormSection>,
    );
    expect(classes(screen.getByText('Network'))).toEqual(
      expect.arrayContaining(step('section-title')),
    );
  });
});
