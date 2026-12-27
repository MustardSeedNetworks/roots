import { Button } from '../../src/Button.js';
import { DataTable } from '../../src/DataTable.js';
import type { DataTableProps } from '../../src/DataTableTypes.js';
import { EmptyState } from '../../src/EmptyState.js';
import { TrustCertificate } from '../../src/TrustCertificate.js';
import { UndoneUpdateNotice } from '../../src/UndoneUpdateNotice.js';
import { LONG, LONG_TEXT, LONG_WORD, nothing, type Scenes, Stack } from '../scene.js';

interface Device {
  id: string;
  name: string;
  ports: number;
}
const devices: readonly Device[] = [
  { id: 'a', name: 'core-1', ports: 48 },
  { id: 'b', name: LONG, ports: 24 },
  { id: 'c', name: LONG_WORD, ports: 8 },
  { id: 'd', name: 'edge-1', ports: 4 },
  { id: 'e', name: 'edge-2', ports: 4 },
];
const table = {
  rows: devices,
  columns: [
    { key: 'name', header: 'Nombre', cell: (d) => d.name, sortValue: (d) => d.name },
    {
      key: 'ports',
      header: 'Puertos',
      cell: (d) => d.ports,
      sortValue: (d) => d.ports,
      align: 'right',
    },
  ],
  getRowKey: (d) => d.id,
  caption: 'Dispositivos',
  empty: <EmptyState title="No hay dispositivos" />,
  labels: {
    selectAll: 'Seleccionar todo',
    selectRow: (d) => `Seleccionar ${d.name}`,
    actions: 'Acciones',
    pagination: 'Páginas',
    previousPage: 'Anterior',
    nextPage: 'Siguiente',
    loading: 'Cargando',
    pageStatus: (page, pages, total) => `Página ${page} de ${pages}, ${total} en total`,
  },
} satisfies DataTableProps<Device>;
const search = {
  label: 'Buscar',
  clearLabel: 'Borrar',
  text: (d: Device) => d.name,
  noResults: 'Nada coincide',
};
const undone = {
  title: 'La versión 1.2.0 se deshizo el 7 de septiembre',
  causes: {
    start_limit: 'No arrancó a tiempo.',
    start_silent: 'Arrancó, pero no contestó.',
    cut_short: 'Se interrumpió.',
    no_room: 'No había sitio en el disco.',
    no_data_room: 'No había sitio en el disco de los datos.',
    failed: LONG_TEXT,
  },
  waitsForNewer: 'Espera una versión más nueva.',
  waitsForRoom: 'Espera a que haya sitio.',
  waitsUntil: 'Espera hasta el 8 de septiembre.',
  triedAgain: 'Se intentará de nuevo.',
  onRequestOnly: 'Solo se instala a petición.',
  log: 'Últimas líneas del registro',
};
const update = { version: '1.2.0', at: '2026-09-07T09:00:00Z', cause: 'failed', held: true };

export const scenes: Scenes = {
  table: {
    view: (
      <DataTable
        {...table}
        defaultSort={{ key: 'ports', direction: 'desc' }}
        pageSize={3}
        search={search}
        toolbar={<Button size="sm">Exportar</Button>}
        selection={{ selectedKeys: new Set(['b']), onChange: nothing }}
        onRowClick={nothing}
        selectedRowKey="c"
        rowActions={() => <Button size="xs">Editar</Button>}
      />
    ),
  },
  'table-rows': {
    view: (
      <Stack>
        <DataTable
          {...table}
          getRowProps={(d) =>
            d.id === 'a' ? { tone: 'error' } : d.id === 'd' ? { tone: 'warning' } : {}
          }
          expandable={{
            render: () => LONG_TEXT,
            columnLabel: 'Detalle',
            toggleLabel: (d) => `Detalle de ${d.name}`,
            defaultExpandedKeys: new Set(['a']),
          }}
        />
        <DataTable {...table} caption="Larga" maxHeight={160} />
      </Stack>
    ),
  },
  'table-none': {
    view: (
      <Stack>
        <DataTable {...table} rows={[]} />
        <DataTable {...table} caption="Cargando" loading />
      </Stack>
    ),
  },
  certificate: {
    view: (
      <TrustCertificate
        labels={{
          what: LONG_TEXT,
          downloadMacos: 'Descargar para macOS',
          downloadCrt: 'Descargar el certificado',
          stepsMacos: LONG,
          stepsWindows: LONG_TEXT,
          stepsLinux: LONG,
        }}
        fetchCertificate={() => Promise.reject(new Error('refused'))}
        renderError={() => <p>No se pudo descargar</p>}
      />
    ),
    press: ['main button'],
  },
  'undone-update': {
    view: (
      <Stack>
        <UndoneUpdateNotice
          undone={update}
          mode="automatic"
          labels={undone}
          loadLog={() => Promise.resolve([LONG_WORD, LONG_TEXT])}
          action={<Button>Instalar</Button>}
        />
        <UndoneUpdateNotice undone={{ ...update, cause: 'no_room' }} mode="off" labels={undone} />
      </Stack>
    ),
  },
};
