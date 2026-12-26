import { Wifi } from 'lucide-react';
import { useEffect } from 'react';
import { Button } from '../../src/Button.js';
import { CommandPalette } from '../../src/CommandPalette.js';
import { ConfirmDialog } from '../../src/ConfirmDialog.js';
import { InputModal } from '../../src/InputModal.js';
import { Modal } from '../../src/Modal.js';
import { RightDrawer } from '../../src/RightDrawer.js';
import { SettingsTabs } from '../../src/SettingsTabs.js';
import { ToastProvider } from '../../src/Toast.js';
import { Tooltip } from '../../src/Tooltip.js';
import { useToast } from '../../src/toastContext.js';
import { LONG, LONG_TEXT, LONG_WORD, nothing, type Scenes, Stack } from '../scene.js';

const tabs = [
  { id: 'general', label: 'General', icon: <Wifi /> },
  { id: 'long', label: LONG },
  { id: 'about', label: 'Acerca de' },
];
const confirm = {
  open: true,
  confirmLabel: 'Eliminar',
  cancelLabel: 'Cancelar',
  closeLabel: 'Cerrar',
  onConfirm: nothing,
  onCancel: nothing,
};
const input = {
  open: true,
  submitLabel: 'Guardar',
  cancelLabel: 'Cancelar',
  closeLabel: 'Cerrar',
  onSubmit: nothing,
  onCancel: nothing,
};
const palette = {
  dialog: 'Ir a',
  close: 'Cerrar',
  placeholder: 'Buscar una página',
  escape: 'Esc',
  empty: 'Nada coincide',
  actions: 'Acciones',
  openSettings: 'Abrir los ajustes',
  openHelp: 'Abrir la ayuda',
  switchToLight: 'Tema claro',
  switchToDark: 'Tema oscuro',
};

function Toasts() {
  const { addToast } = useToast();
  useEffect(() => {
    addToast({ type: 'success', message: 'Guardado', duration: 0 });
    addToast({ type: 'warning', message: LONG_TEXT, duration: 0 });
    addToast({ type: 'error', title: LONG, message: LONG_WORD, details: [LONG], duration: 0 });
  }, [addToast]);
  return null;
}

export const scenes: Scenes = {
  modal: {
    view: (
      <Modal
        open
        onClose={nothing}
        closeLabel="Cerrar"
        title={LONG}
        footer={<Button>Guardar</Button>}
      >
        {LONG_TEXT}
      </Modal>
    ),
  },
  'modal-busy': {
    view: (
      <Modal open onClose={nothing} closeLabel="Cerrar" title="Guardando" size="sm" busy>
        {LONG_WORD}
      </Modal>
    ),
  },
  confirm: { view: <ConfirmDialog {...confirm} title={LONG} message={LONG_TEXT} /> },
  'confirm-primary': {
    view: (
      <ConfirmDialog {...confirm} title="Reiniciar" message={LONG} variant="primary" confirming />
    ),
  },
  'input-modal': { view: <InputModal {...input} title="Nombre" label={LONG} placeholder={LONG} /> },
  'input-modal-error': {
    view: (
      <InputModal
        {...input}
        title={LONG}
        label="Nombre"
        initialValue={LONG_WORD}
        error={LONG_TEXT}
      />
    ),
  },
  drawer: {
    view: (
      <RightDrawer
        open
        onClose={nothing}
        title={LONG}
        closeLabel="Cerrar"
        footer={<Button>Guardar</Button>}
      >
        <SettingsTabs tabs={tabs} value="long" onChange={nothing} label="Secciones">
          {LONG_TEXT}
        </SettingsTabs>
      </RightDrawer>
    ),
  },
  palette: {
    view: (
      <CommandPalette
        open
        onOpenChange={nothing}
        labels={palette}
        navigate={nothing}
        groups={[
          { id: 'run', label: 'Red', items: [{ label: LONG, path: '/', icon: Wifi }] },
          {
            id: 'more',
            label: 'Más',
            items: [{ label: 'Informes', path: '/reports', icon: Wifi }],
          },
        ]}
        extraActions={[{ id: 'scan', label: 'Buscar ahora', hint: LONG, perform: nothing }]}
        onOpenSettings={nothing}
        onOpenHelp={nothing}
        onToggleTheme={nothing}
      />
    ),
  },
  'palette-empty': {
    view: (
      <CommandPalette open onOpenChange={nothing} labels={palette} navigate={nothing} groups={[]} />
    ),
  },
  toasts: {
    view: (
      <ToastProvider labels={{ region: 'Avisos', dismiss: 'Cerrar' }}>
        <Toasts />
      </ToastProvider>
    ),
  },
  tooltip: {
    view: (
      <Stack>
        <Tooltip text={LONG_TEXT} side="bottom">
          <Button>Guardar</Button>
        </Tooltip>
      </Stack>
    ),
    focus: 'main button',
  },
};
