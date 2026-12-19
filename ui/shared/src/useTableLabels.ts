/**
 * The DataTable's fixed strings in the operator's language, so a page names
 * only its own rows. The keys live in each product's `common` namespace:
 * `table.selectAll`, `table.selectRow`, `table.actions`, `table.pagination`,
 * `table.previousPage`, `table.nextPage`, `table.loading` and
 * `table.pageStatus` (`{{page}}`, `{{pageCount}}`, `{{total}}`).
 */
import { useTranslation } from 'react-i18next';
import type { DataTableLabels } from './DataTableTypes.js';

export interface TableLabelOptions<T> {
  /** The loading status line, when it names what is loading. */
  loading?: string;
  /** Names one row's select checkbox. Read only when the table has `selection`. */
  selectRow?: (row: T) => string;
}

export function useTableLabels<T>({
  loading,
  selectRow,
}: TableLabelOptions<T> = {}): DataTableLabels<T> {
  const { t } = useTranslation('common');
  return {
    selectAll: t('table.selectAll'),
    selectRow: selectRow ?? (() => t('table.selectRow')),
    actions: t('table.actions'),
    pagination: t('table.pagination'),
    previousPage: t('table.previousPage'),
    nextPage: t('table.nextPage'),
    loading: loading ?? t('table.loading'),
    pageStatus: (page, pageCount, total) => t('table.pageStatus', { page, pageCount, total }),
  };
}
