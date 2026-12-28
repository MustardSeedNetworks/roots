/**
 * Long labels keep everything on screen. Products run in Spanish, about 30%
 * longer than English, and show host names with no spaces to break at. jsdom
 * has no layout, so these pin the structure each rule rests on; every product's
 * browser specs measure the result.
 */
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Alert } from '../src/Alert.js';
import { Card, CardRow } from '../src/Card.js';
import { CollapsibleSection } from '../src/CollapsibleSection.js';
import { ConfirmDialog } from '../src/ConfirmDialog.js';
import { RadioGroup } from '../src/RadioGroup.js';
import { RailFooter } from '../src/RailFooter.js';
import { RightDrawer } from '../src/RightDrawer.js';
import { StatusRollup } from '../src/StatusRollup.js';
import { table } from '../src/test/DataTableTestUtils.js';

afterEach(cleanup);

const LONG = 'Autenticación de múltiples factores para administradores remotos';
const HOST = 'TenGigabitEthernet1/0/48.conmutador-distribucion-norte.example.net';
const noop = () => {};

describe('long text', () => {
  it('Card keeps the status outside the row that wraps, so it stays at the top right', () => {
    render(
      <Card
        title={LONG}
        status="error"
        statusLabel="Error"
        headerAction={<button type="button">Actualizar</button>}
      >
        x
      </Card>,
    );
    const wrapping = screen.getByRole('heading').closest('.flex-wrap');
    expect(wrapping?.contains(screen.getByRole('button'))).toBe(true);
    const status = screen.getByRole('img', { name: 'Error' });
    expect(wrapping?.contains(status)).toBe(false);
    expect(wrapping?.parentElement?.lastElementChild?.contains(status)).toBe(true);
  });

  it('CardRow shares its width when both sides are long, so the value never disappears', () => {
    render(<CardRow label={LONG} value="Desactivada" />);
    const label = screen.getByText(LONG);
    expect(label.className).not.toContain('shrink-0');
    expect(label.parentElement?.className).toContain('minmax(min-content,auto)_minmax(0,auto)');
  });

  it('Alert lets its action wrap under the message', () => {
    render(
      <Alert tone="warning" action={<button type="button">Volver a introducir</button>}>
        {LONG}
      </Alert>,
    );
    const row = screen.getByRole('button').closest('.flex-wrap');
    expect(row?.contains(screen.getByText(LONG))).toBe(true);
    expect(row?.firstElementChild?.className).toContain('basis-64');
  });

  it('StatusRollup breaks a long figure instead of clipping it', () => {
    const states = { ok: 'o', warn: 'w', crit: 'c', unknown: 'u', idle: 'i' };
    render(
      <StatusRollup
        state="crit"
        stateLabels={states}
        headline={LONG}
        figures={[{ label: 'DNS', value: '2001:db8:85a3:8d3:1319:8a2e:370:7348' }]}
      />,
    );
    const value = screen.getByText('2001:db8:85a3:8d3:1319:8a2e:370:7348');
    expect(value.className).toContain('break-words');
    expect(value.closest('dl')?.className).not.toContain('shrink-0');
  });

  it('StatusRollup breaks a long name in its headline and body beside the figures', () => {
    const states = { ok: 'o', warn: 'w', crit: 'c', unknown: 'u', idle: 'i' };
    render(
      <StatusRollup
        state="ok"
        stateLabels={states}
        headline={HOST}
        body={`${HOST}.`}
        figures={[{ label: 'DNS', value: '1' }]}
      />,
    );
    const headline = screen.getByRole('heading', { name: HOST });
    expect(headline.className).toContain('break-words');
    expect(headline.parentElement?.className).toContain('min-w-0');
    expect(screen.getByText(`${HOST}.`).className).toContain('break-words');
  });

  it('a dialog and a drawer show the whole title: it can name what is about to be deleted', () => {
    render(
      <ConfirmDialog
        open
        title={`¿Eliminar ${HOST}?`}
        message="x"
        confirmLabel="Eliminar"
        cancelLabel="Cancelar"
        closeLabel="Cerrar"
        onConfirm={noop}
        onCancel={noop}
      />,
    );
    expect(screen.getByRole('heading').className).not.toContain('truncate');
    cleanup();
    render(
      <RightDrawer open onClose={noop} title={LONG} closeLabel="Cerrar">
        x
      </RightDrawer>,
    );
    expect(screen.getByRole('heading').className).not.toContain('truncate');
  });

  it('a radio group sets no margin of its own, so the form it is in can space it', () => {
    render(
      <RadioGroup
        label="Modo"
        name="mode"
        value="a"
        onValueChange={noop}
        options={[{ value: 'a', label: 'Automático' }]}
      />,
    );
    expect(screen.getByRole('group').className).not.toMatch(/(^| )-?m[trblxy]?-/);
  });

  it('CollapsibleSection pads its header, so a title of several lines clears the border', () => {
    render(<CollapsibleSection title={LONG}>x</CollapsibleSection>);
    expect(screen.getByRole('button').className).toContain('py-2');
  });

  it('CollapsibleSection lets a long read-only note drop under the title', () => {
    render(
      <CollapsibleSection title="Umbrales" readOnlyReason={LONG}>
        x
      </CollapsibleSection>,
    );
    const note = screen.getByText(LONG);
    expect(note.className).not.toContain('shrink-0');
    expect(note.parentElement?.className).toContain('flex-wrap');
  });

  it('RailFooter wraps a long status rather than cutting it off', () => {
    const action = { label: 'x', onClick: noop };
    render(
      <RailFooter
        collapsed={false}
        status={{ state: 'degraded', label: LONG, detail: 'd' }}
        help={action}
        settings={action}
        theme={{ ...action, isDark: false }}
        mark={{ src: 'm.svg', name: 'Mustard Seed Networks' }}
        collapse={{ collapseLabel: 'c', expandLabel: 'e', onToggle: noop }}
      />,
    );
    expect(screen.getByText(LONG).className).not.toContain('truncate');
  });

  it('DataTable gives its search a usable width, so the toolbar wraps under it on a phone', () => {
    render(
      table({
        search: { label: 'Filtrar', clearLabel: 'x', text: (row) => row.name, noResults: 'x' },
      }),
    );
    expect(screen.getByRole('searchbox').closest('.basis-64')).toBeTruthy();
  });
});
