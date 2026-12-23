import { screen } from '@testing-library/react';
import { lazy, Suspense, useEffect, useState } from 'react';
import { expect, it } from 'vitest';
import { renderSettled } from '../src/test/renderSettled.js';

/** Reads twice, the second read starting from the first one's answer. */
function Chained() {
  const [first, setFirst] = useState('');
  const [second, setSecond] = useState('');
  useEffect(() => {
    void Promise.resolve('one').then(setFirst);
  }, []);
  useEffect(() => {
    if (first) void Promise.resolve(`${first} two`).then(setSecond);
  }, [first]);
  return <p>{second || 'Loading'}</p>;
}

it('returns after chained reads and an on-demand screen are drawn', async () => {
  const Lazy = lazy(async () => {
    const { StatusPill } = await import('../src/StatusPill.js');
    return { default: () => <StatusPill tone="success" label="Ready" /> };
  });
  await renderSettled(
    <Suspense fallback="Fetching">
      <Chained />
      <Lazy />
    </Suspense>,
  );

  expect(screen.getByText('one two')).toBeTruthy();
  expect(screen.getByText('Ready')).toBeTruthy();
});
