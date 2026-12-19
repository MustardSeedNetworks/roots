import { cleanup, renderHook } from '@testing-library/react';
import i18next from 'i18next';
import type { ReactNode } from 'react';
import { I18nextProvider, initReactI18next } from 'react-i18next';
import { afterEach, beforeAll, describe, expect, it } from 'vitest';
import { localeFor, useLocale } from '../src/useLocale.js';
import { useTableLabels } from '../src/useTableLabels.js';

const i18n = i18next.createInstance();

beforeAll(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'en',
    resources: {
      en: {
        common: {
          table: {
            selectAll: 'Select all',
            selectRow: 'Select row',
            actions: 'Actions',
            pagination: 'Pages',
            previousPage: 'Previous',
            nextPage: 'Next',
            loading: 'Loading',
            pageStatus: 'Page {{page}} of {{pageCount}}, {{total}} rows',
          },
        },
      },
    },
  });
});

afterEach(async () => {
  cleanup();
  await i18n.changeLanguage('en');
});

function wrapper({ children }: { children: ReactNode }) {
  return <I18nextProvider i18n={i18n}>{children}</I18nextProvider>;
}

describe('useLocale', () => {
  it('maps short codes to regional tags and passes others through', async () => {
    expect(localeFor('es')).toBe('es-ES');
    expect(localeFor('de-AT')).toBe('de-AT');
    expect(localeFor(undefined)).toBe('en-US');
    const { result, rerender } = renderHook(() => useLocale(), { wrapper });
    expect(result.current).toBe('en-US');
    await i18n.changeLanguage('es');
    rerender();
    expect(result.current).toBe('es-ES');
  });
});

describe('useTableLabels', () => {
  it('translates the fixed strings', () => {
    const { result } = renderHook(() => useTableLabels<{ id: string }>(), { wrapper });
    const labels = result.current;
    expect(labels).toMatchObject({
      selectAll: 'Select all',
      actions: 'Actions',
      pagination: 'Pages',
      previousPage: 'Previous',
      nextPage: 'Next',
      loading: 'Loading',
    });
    expect(labels.selectRow({ id: 'a' })).toBe('Select row');
    expect(labels.pageStatus(2, 5, 90)).toBe('Page 2 of 5, 90 rows');
  });

  it('takes the page own loading line and row name', () => {
    const { result } = renderHook(
      () =>
        useTableLabels<{ id: string }>({
          loading: 'Loading devices',
          selectRow: (row) => `Select ${row.id}`,
        }),
      { wrapper },
    );
    expect(result.current.loading).toBe('Loading devices');
    expect(result.current.selectRow({ id: 'r1' })).toBe('Select r1');
  });
});
