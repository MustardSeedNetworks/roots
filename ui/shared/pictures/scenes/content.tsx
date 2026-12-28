import { Wifi } from 'lucide-react';
import { ActionError } from '../../src/ActionError.js';
import { Alert, type AlertTone } from '../../src/Alert.js';
import { Button } from '../../src/Button.js';
import { Card, CardDivider, CardRow, CardValue } from '../../src/Card.js';
import { CategoryChip } from '../../src/CategoryChip.js';
import { CollapsibleSection } from '../../src/CollapsibleSection.js';
import { EmptyState } from '../../src/EmptyState.js';
import { Skeleton } from '../../src/Skeleton.js';
import { Spinner } from '../../src/Spinner.js';
import {
  type IndicatorTone,
  StatusIcon,
  StatusIndicator,
  StatusPill,
  type StatusTone,
} from '../../src/StatusPill.js';
import { type RollupState, StatusRollup } from '../../src/StatusRollup.js';
import { LONG, LONG_TEXT, LONG_WORD, nothing, Row, type Scenes, Stack } from '../scene.js';

const alerts: readonly AlertTone[] = ['success', 'warning', 'error', 'info'];
const tones: readonly StatusTone[] = ['success', 'warning', 'error', 'info', 'unknown'];
const indicators: readonly IndicatorTone[] = [...tones, 'loading'];
const rollups = {
  ok: 'Correcto',
  warn: 'Aviso',
  crit: 'Crítico',
  unknown: 'Desconocido',
  idle: 'Sin datos',
} satisfies Record<RollupState, string>;
/** A name with nowhere to break the line, wider than the column at every size. */
const UNBROKEN = 'conmutador'.repeat(12);
const errorLabels = {
  hintLabel: 'Qué hacer',
  requestIdLabel: 'Solicitud',
  copyLabel: 'Copiar',
  copiedLabel: 'Copiado',
  copyFailedLabel: 'No se pudo copiar',
};

export const scenes: Scenes = {
  alert: {
    view: (
      <Stack>
        {alerts.map((tone) => (
          <Alert key={tone} tone={tone} title="Aviso" onDismiss={nothing} dismissLabel="Cerrar">
            {LONG_TEXT}
          </Alert>
        ))}
        {alerts.map((tone) => (
          <Alert key={tone} tone={tone} size="sm" action={<Button size="xs">Reintentar</Button>}>
            {LONG}
          </Alert>
        ))}
      </Stack>
    ),
  },
  'action-error': {
    view: (
      <Stack>
        <ActionError {...errorLabels} error={{ message: 'No se pudo guardar.' }} />
        <ActionError
          {...errorLabels}
          error={{
            message: LONG_TEXT,
            details: [{ field: 'address', reason: LONG_WORD }, { reason: LONG }],
            hint: 'Ejecute `systemctl status seed` y vuelva a intentarlo.',
            requestId: '01JC7Q2ZK8V5M3N4P6R9S0T1WX',
          }}
          onRetry={nothing}
          retryLabel="Reintentar"
        />
      </Stack>
    ),
  },
  card: {
    view: (
      <Stack>
        <Card
          title={LONG}
          subtitle={LONG_TEXT}
          icon={<Wifi />}
          headerAction={<Button size="sm">Editar</Button>}
          status="success"
          statusLabel="Correcto"
          tone="success"
        >
          <CardRow label="Dirección" value="10.0.0.1" mono />
          <CardRow label={LONG} value={LONG_WORD} status="error" wrap />
          <CardRow label="Canal" value="36" status="warning" align="left" />
          <CardDivider />
          <CardValue label="Pérdida" value="12.5" unit="%" status="error" size="lg" />
          <CardValue value={LONG} size="sm" allowWrap />
        </Card>
        {tones.map((tone) => (
          <Card key={tone} tone={tone} padding="sm" title="Tono" onClick={nothing} />
        ))}
        <Card title="Cargando" loading />
        <Card title="Error" error={LONG_TEXT} />
        <Card title="Vacía" empty="No hay nada todavía" />
        <Card padding="none">Sin margen</Card>
      </Stack>
    ),
  },
  chips: {
    view: (
      <Stack>
        <Row>
          <CategoryChip label="Router" />
          <CategoryChip label="Punto de acceso" icon={<Wifi />} />
          <CategoryChip label={LONG} />
        </Row>
        <Row>
          {tones.map((tone) => (
            <StatusPill key={tone} tone={tone} label="Estado" />
          ))}
          {tones.map((tone) => (
            <StatusPill key={tone} tone={tone} label="Estado" icon />
          ))}
          <StatusPill tone="warning" label={LONG} icon />
        </Row>
        <Row>
          {indicators.map((tone) => (
            <StatusIndicator key={tone} tone={tone} label="Estado" />
          ))}
          {indicators.map((tone) => (
            <StatusIndicator key={tone} tone={tone} label="Estado" variant="dot" size="sm" />
          ))}
          {indicators.map((tone) => (
            <StatusIcon key={tone} tone={tone} />
          ))}
        </Row>
      </Stack>
    ),
  },
  collapsible: {
    view: (
      <Stack>
        <CollapsibleSection title="Cerrada" count={3}>
          {LONG}
        </CollapsibleSection>
        <CollapsibleSection title={LONG} defaultOpen status="warning" statusLabel="Aviso">
          {LONG_TEXT}
        </CollapsibleSection>
        <CollapsibleSection title="Compacta" variant="compact" defaultOpen readOnlyReason={LONG}>
          {LONG_TEXT}
        </CollapsibleSection>
      </Stack>
    ),
  },
  empty: {
    view: (
      <Stack>
        <EmptyState title="No hay dispositivos" />
        <EmptyState
          icon={<Wifi />}
          title={LONG}
          hint={LONG_TEXT}
          action={<Button>Buscar</Button>}
        />
      </Stack>
    ),
  },
  loading: {
    view: (
      <Stack>
        <Row>
          <Spinner size="sm" />
          <Spinner size="md" />
          <Spinner size="lg" label="Cargando" />
        </Row>
        <Skeleton />
        <Skeleton lines={3} />
        <Skeleton variant="circular" width={40} height={40} />
        <Skeleton variant="rectangular" height={80} />
      </Stack>
    ),
  },
  rollup: {
    view: (
      <Stack>
        {(Object.keys(rollups) as RollupState[]).map((state) => (
          <StatusRollup key={state} state={state} stateLabels={rollups} headline="Red principal" />
        ))}
        <StatusRollup
          state="crit"
          stateLabels={rollups}
          headline={LONG}
          body={LONG_TEXT}
          figures={[
            { label: 'Equipos', value: '1204' },
            { label: LONG, value: LONG_WORD },
          ]}
          actions={<Button size="sm">Ver</Button>}
        />
        <StatusRollup
          state="ok"
          stateLabels={rollups}
          headline={UNBROKEN}
          body={UNBROKEN}
          figures={[
            { label: 'Interfaz', value: 'enx00e04c680001' },
            { label: 'Equipos', value: '1204' },
          ]}
        />
      </Stack>
    ),
  },
};
