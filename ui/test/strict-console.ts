/**
 * Fails any test that writes to console.error or console.warn. A product whose
 * Vitest config turns stderr into an error (stem's `onConsoleLog`) fails its
 * whole unit job on a green suite when a test logs an act() warning
 * (.github#288), so the package suite must be silent. Not shipped.
 */
import { afterEach, beforeEach, expect } from 'vitest';

const original = { error: console.error, warn: console.warn };
let written: string[] = [];

beforeEach(() => {
  written = [];
  console.error = (...args: unknown[]) => {
    written.push(`console.error: ${args.map(String).join(' ')}`);
  };
  console.warn = (...args: unknown[]) => {
    written.push(`console.warn: ${args.map(String).join(' ')}`);
  };
});

afterEach(() => {
  console.error = original.error;
  console.warn = original.warn;
  expect(written).toEqual([]);
});
