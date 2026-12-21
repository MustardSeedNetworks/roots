import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Button } from '../src/Button.js';
import { Input } from '../src/Input.js';
import { SearchInput } from '../src/SearchInput.js';
import { Select } from '../src/Select.js';

afterEach(cleanup);

const OPTIONS = [{ value: 'a', label: 'A' }];

/** The classes that set a control's height and type size. */
function sizing(element: HTMLElement): string[] {
  return element.className
    .split(/\s+/)
    .filter((name) => /^(min-h-\d+|text-(xs|sm|base))$/.test(name));
}

describe('one control size scale', () => {
  it.each([
    ['sm', ['min-h-8', 'text-sm']],
    ['md', ['min-h-10', 'text-sm']],
  ] as const)(
    'gives Button, Input, Select and SearchInput the same %s height and type',
    (size, expected) => {
      render(
        <>
          <Button size={size}>Go</Button>
          <Input size={size} aria-label="Name" />
          <Select size={size} aria-label="Kind" options={OPTIONS} />
          <SearchInput
            size={size}
            label="Search"
            clearLabel="Clear"
            value=""
            onValueChange={() => undefined}
          />
        </>,
      );
      for (const element of [
        screen.getByRole('button', { name: 'Go' }),
        screen.getByRole('textbox', { name: 'Name' }),
        screen.getByRole('combobox', { name: 'Kind' }),
        screen.getByRole('searchbox', { name: 'Search' }),
      ]) {
        expect(new Set(sizing(element))).toEqual(new Set(expected));
      }
    },
  );

  it('defaults every control to md', () => {
    render(
      <>
        <Input aria-label="Name" />
        <Select aria-label="Kind" options={OPTIONS} />
      </>,
    );
    expect(screen.getByRole('textbox', { name: 'Name' }).className).toContain('min-h-10');
    expect(screen.getByRole('combobox', { name: 'Kind' }).className).toContain('min-h-10');
  });

  it('sizes the search clear button one step under its box, so it fits inside', () => {
    const { rerender } = render(
      <SearchInput label="Search" clearLabel="Clear" value="x" onValueChange={() => undefined} />,
    );
    expect(screen.getByRole('button', { name: 'Clear' }).className).toContain('h-8');
    rerender(
      <SearchInput
        size="sm"
        label="Search"
        clearLabel="Clear"
        value="x"
        onValueChange={() => undefined}
      />,
    );
    expect(screen.getByRole('button', { name: 'Clear' }).className).toContain('h-6');
  });
});
