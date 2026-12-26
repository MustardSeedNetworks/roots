import type { ReactNode } from 'react';

/** One picture of one or more components. `main.tsx` draws it, `pictures.spec.ts` takes it. */
export interface Scene {
  view: ReactNode;
  /** Selectors of what is clicked, in order, once the view is there: a menu, a copy button. */
  press?: readonly string[];
  /** The selector of what then takes the keyboard focus: a tooltip, a focus ring. */
  focus?: string;
}

/** By picture name. A file in `scenes/` exports one of these as `scenes`. */
export type Scenes = Readonly<Record<string, Scene>>;

/** Text as long as the longest Spanish label a product has, and one word that cannot break. */
export const LONG =
  'Configuración avanzada de la sincronización de los puntos de acceso inalámbricos';
export const LONG_WORD = 'Desoxirribonucleótido-electroencefalografista-2026';
export const LONG_TEXT = `${LONG}. Compruebe que el servicio esté en marcha y que la dirección sea la correcta antes de volver a intentarlo; los cambios que no se hayan guardado se perderán.`;

export const nothing = () => undefined;

export function Stack({ children }: { children: ReactNode }) {
  return <div className="flex flex-col gap-4">{children}</div>;
}

export function Row({ children }: { children: ReactNode }) {
  return <div className="flex flex-wrap items-center gap-3">{children}</div>;
}
