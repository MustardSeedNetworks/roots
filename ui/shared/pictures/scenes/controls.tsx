import { Plus, Trash2 } from 'lucide-react';
import { Button, ButtonLink, type ButtonVariant } from '../../src/Button.js';
import { Checkbox } from '../../src/Checkbox.js';
import { CopyButton } from '../../src/CopyButton.js';
import { FormField } from '../../src/FormField.js';
import { FormSection } from '../../src/FormSection.js';
import { HelpIcon } from '../../src/HelpIcon.js';
import { HostCommand } from '../../src/HostCommand.js';
import { Input } from '../../src/Input.js';
import { RadioGroup } from '../../src/RadioGroup.js';
import { SearchInput } from '../../src/SearchInput.js';
import { SegmentedControl } from '../../src/SegmentedControl.js';
import { Select } from '../../src/Select.js';
import { Textarea } from '../../src/Textarea.js';
import { Toggle } from '../../src/Toggle.js';
import { LONG, LONG_TEXT, LONG_WORD, nothing, Row, type Scenes, Stack } from '../scene.js';

const variants: readonly ButtonVariant[] = ['primary', 'secondary', 'ghost', 'destructive', 'link'];
const copy = { copy: 'Copiar', copied: 'Copiado', failed: 'No se pudo copiar' };
const radios = [
  { value: 'a', label: 'Automático', description: LONG_TEXT },
  { value: 'b', label: LONG },
  { value: 'c', label: 'Manual', disabled: true },
];
const segments = [
  { value: 'day', label: 'Día' },
  { value: 'week', label: 'Semana', icon: <Plus /> },
  { value: 'month', label: 'Mes', disabled: true },
];
const options = [
  { value: 'a', label: 'Automático' },
  { value: 'b', label: LONG },
];

export const scenes: Scenes = {
  button: {
    view: (
      <Stack>
        {variants.map((variant) => (
          <Row key={variant}>
            <Button variant={variant}>Guardar</Button>
            <Button variant={variant} size="sm" icon={<Plus />}>
              Guardar
            </Button>
            <Button variant={variant} size="xs">
              Guardar
            </Button>
            <Button variant={variant} iconOnly icon={<Trash2 />} aria-label="Eliminar" />
            <Button variant={variant} disabled>
              Guardar
            </Button>
            <Button variant={variant} loading>
              Guardar
            </Button>
            <ButtonLink variant={variant} href="#main">
              Abrir
            </ButtonLink>
            <ButtonLink variant={variant} href="#main" disabled>
              Abrir
            </ButtonLink>
          </Row>
        ))}
        <Row>
          <Button>{LONG}</Button>
        </Row>
      </Stack>
    ),
  },
  'button-disabled-reason': {
    view: (
      <Button disabled disabledReason={LONG_TEXT}>
        Guardar
      </Button>
    ),
    focus: 'main button',
  },
  'host-command': {
    view: (
      <Stack>
        <HostCommand command="sudo widget setup" where="En un terminal" labels={copy} />
        <HostCommand command={`widget restore --from ${LONG_WORD}`} where={LONG} labels={copy} />
      </Stack>
    ),
  },
  'copy-button': {
    view: <CopyButton text="10.0.0.1" labels={copy} />,
  },
  checkbox: {
    view: (
      <Stack>
        <Checkbox checked={false} onChange={nothing} label="Sin marcar" />
        <Checkbox checked onChange={nothing} label={LONG} description={LONG_TEXT} />
        <Checkbox checked onChange={nothing} label="Desactivada" disabled />
        <Checkbox checked={false} onChange={nothing} label="Con error" aria-invalid />
      </Stack>
    ),
  },
  toggle: {
    view: (
      <Stack>
        <Toggle checked={false} onChange={nothing} label="Apagado" />
        <Toggle checked onChange={nothing} label={LONG} description={LONG_TEXT} />
        <Toggle checked={false} onChange={nothing} label="Apagado, desactivado" disabled />
        <Toggle checked onChange={nothing} label="Encendido, desactivado" disabled />
      </Stack>
    ),
  },
  radio: {
    view: (
      <Stack>
        <RadioGroup
          label="Modo"
          name="mode"
          options={radios}
          value="a"
          onValueChange={nothing}
          hint={LONG}
        />
        <RadioGroup
          label="Modo"
          name="mode-row"
          options={radios}
          value="b"
          onValueChange={nothing}
          orientation="horizontal"
          error="Elija un modo"
          required
        />
        <RadioGroup
          label="Modo"
          name="mode-off"
          options={radios}
          value="a"
          onValueChange={nothing}
          disabled
        />
      </Stack>
    ),
  },
  segmented: {
    view: (
      <Stack>
        <SegmentedControl options={segments} value="day" onChange={nothing} label="Periodo" />
        <SegmentedControl options={options} value="b" onChange={nothing} label="Modo" />
      </Stack>
    ),
  },
  search: {
    view: (
      <Stack>
        <SearchInput
          value=""
          onValueChange={nothing}
          label="Buscar"
          clearLabel="Borrar"
          placeholder={LONG}
        />
        <SearchInput
          value={LONG_WORD}
          onValueChange={nothing}
          label="Buscar"
          clearLabel="Borrar"
          size="sm"
        />
      </Stack>
    ),
  },
  field: {
    view: (
      <FormSection
        title={LONG}
        description={LONG_TEXT}
        help={<HelpIcon label="Ayuda" text={LONG} />}
      >
        <FormField label="Nombre" required hint={LONG}>
          <Input defaultValue={LONG_WORD} />
        </FormField>
        <FormField label={LONG} error={LONG_TEXT}>
          <Input size="sm" placeholder="10.0.0.1" />
        </FormField>
        <FormField label="Desactivado">
          <Input defaultValue="10.0.0.1" disabled />
        </FormField>
        <FormField label="Modo">
          <Select options={options} defaultValue="b" />
        </FormField>
        <FormField label="Modo" error="Elija un modo">
          <Select options={options} placeholder="Elija…" defaultValue="" size="sm" />
        </FormField>
        <FormField label="Modo">
          <Select options={options} disabled />
        </FormField>
        <FormField label="Notas" size="lg">
          <Textarea defaultValue={LONG_TEXT} />
        </FormField>
        <FormField label="Notas" error="Falta el texto">
          <Textarea />
        </FormField>
        <FormField label="Notas">
          <Textarea defaultValue={LONG} disabled />
        </FormField>
        <FormField label="Grupo" group error="Elija una">
          <Checkbox checked={false} onChange={nothing} label="Una" />
        </FormField>
      </FormSection>
    ),
  },
  'help-icon-open': {
    view: <HelpIcon label="Ayuda" text={LONG_TEXT} />,
    focus: 'main button',
  },
};
