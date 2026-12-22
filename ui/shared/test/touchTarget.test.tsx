/**
 * Touch targets: 44px high on a coarse pointer, unchanged on a fine one. jsdom
 * has no layout, so this pins which of the two ways each control uses; the
 * products' browser specs measure them.
 */
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Button, ButtonLink } from '../src/Button.js';
import { CollapsibleSection } from '../src/CollapsibleSection.js';
import { HelpIcon } from '../src/HelpIcon.js';
import { Input } from '../src/Input.js';
import { SearchInput } from '../src/SearchInput.js';
import { SegmentedControl } from '../src/SegmentedControl.js';
import { Select } from '../src/Select.js';
import { Toggle } from '../src/Toggle.js';

afterEach(cleanup);

const TALLER = 'pointer-coarse:min-h-11';
const HIT_AREA = 'pointer-coarse:after:h-11';
const noop = () => {};

describe('touch targets', () => {
  it.each(['sm', 'md'] as const)('a labelled %s control and the fields beside it grow', (size) => {
    render(
      <>
        <Button size={size}>Run</Button>
        <ButtonLink size={size} href="/x">
          Open
        </ButtonLink>
        <Input size={size} aria-label="Name" />
        <Select size={size} aria-label="Kind" options={[]} />
      </>,
    );
    for (const control of [
      screen.getByRole('button'),
      screen.getByRole('link'),
      screen.getByRole('textbox'),
      screen.getByRole('combobox'),
    ]) {
      expect([...control.classList]).toContain(TALLER);
    }
  });

  it('section headers and segmented options grow', () => {
    render(
      <>
        <CollapsibleSection title="Advanced">x</CollapsibleSection>
        <SegmentedControl
          label="View"
          value="a"
          onChange={noop}
          options={[{ value: 'a', label: 'Graph', 'data-testid': 'graph' }]}
        />
      </>,
    );
    expect([...screen.getByRole('button').classList]).toContain(TALLER);
    expect([...screen.getByTestId('graph').classList]).toContain(TALLER);
  });

  it('icon buttons, xs buttons and switches keep their size and take a larger hit area', () => {
    render(
      <>
        <Button size="xs">Copy</Button>
        <Button iconOnly icon={<svg />} aria-label="Close" />
        <HelpIcon label="Help" text="x" />
        <Toggle checked onChange={noop} label="Alerts" />
      </>,
    );
    for (const button of [...screen.getAllByRole('button'), screen.getByRole('switch')]) {
      expect([...button.classList]).toEqual(expect.arrayContaining(['relative', HIT_AREA]));
      expect([...button.classList]).not.toContain(TALLER);
    }
  });

  it('a search field positions a wrapper, not the button: the hit area makes it relative', () => {
    render(<SearchInput value="x" onValueChange={noop} label="Search" clearLabel="Clear" />);
    const clear = screen.getByRole('button', { name: 'Clear' });
    expect([...clear.classList]).not.toContain('absolute');
    expect([...(clear.parentElement?.classList ?? [])]).toContain('absolute');
  });
});
