// Why an update or a check failed, in the reader's language. roots' update package sends
// a code for each part of it (update.TextCodes); a new one needs its sentences here.

export interface UpdateText {
  code: string;
  values?: Readonly<Record<string, string | number>>;
}

/** What an update attempt or a check for updates says about its failure. */
export interface UpdateFailure {
  texts?: readonly UpdateText[];
  /** What no code covers, such as the system's own message: plain text, not translated. */
  detail?: string;
}

export interface UpdateProduct {
  /** The product's name as a reader knows it. */
  name: string;
  /** Its command on the host, without sudo. */
  command: string;
}

export interface UpdateReason {
  sentences: string[];
  /** What no sentence covers, not translated, to be shown below the sentences under {@link UpdateReason.detailLabel}. */
  detail?: string;
  detailLabel: string;
}

// The first sentence of a code whose names all have a value is the one that is shown.
const en = {
  in_use: [
    'Another copy of {product} is running on this computer (process {process}). Stop that copy, then try again.',
    'Another copy of {product} is running on this computer. Stop that copy, then try again.',
  ],
  no_room: [
    'There is too little free space at {place}: {need} MB are needed and {free} MB are free. Free at least {more} MB more.',
  ],
  packages_busy: [
    'Another program ({program}, process {process}) is installing or removing packages on this computer. It holds {lock}.',
    'Another program is installing or removing packages on this computer. It holds {lock}.',
    'Another program is installing or removing packages on this computer.',
  ],
  goes_on: ['The update goes on by itself within {minutes} minutes after that program has ended.'],
  stays_stopped: [
    'If {product} is stopped, it stays stopped until that program has ended, because its data and the installed version may not fit together.',
  ],
  not_started: ['The {product} service could not be started. Its log says why.'],
  not_running: ['{product} {version} did not come up as it should.'],
  start_limit: ['{product} {version} was still starting after {minutes} minutes.'],
  disabled: [
    'The {service} service is switched off, so an update could not start it. Switch it on with "{enable}", then try again.',
    'The {product} service is switched off, so an update could not start it. Switch it on, then try again.',
  ],
  not_packaged: [
    'This copy of {product} was not installed from a release package, so it cannot update itself. Install the package once.',
  ],
  data_folder: [
    'The {product} data directory is not safe to use: the service would not start again on it. Nothing was changed.',
  ],
  link_in_data: [
    'There is a link in the data directory: {path}. An update could not restore data with a link in it. If you did not make the link, remove it. If you made it, put what it leads to in its place, or remove it, then try again.',
  ],
  source: [
    'The release could not be found or downloaded. Check the connection of this computer and the release source.',
  ],
  not_verified: ['The download is not a genuine release, so it was not installed.'],
  package: ['The package could not be installed.'],
  no_way_back: ['There is no update to roll back.'],
  ask_again: ['If you still want to roll back, ask for it again.'],
  update_running: ['Another update is running. Wait for it to end.'],
  cut_short: ['An update or a rollback was cut off before it was finished.'],
  not_undone: ['Going back to {product} {version} failed too.'],
  not_replaced: ['The data was left as it is, because it could not be replaced safely.'],
  data_kept: ['A copy of the data is in {folder}.'],
  saved_since: [
    'What {product} saved since the update began is in that copy, not in the data that is in use now.',
  ],
  data_lost: [
    'No copy could be made of the data that was replaced, so what {product} saved since the update began is lost.',
  ],
  run_update: [
    'To go on with it now, run "sudo {command} update" on this computer (on Windows, "{command} update" as administrator).',
  ],
  too_many_copies: [
    'It was cut off too often, and {product} stays stopped. {folder} holds {copies} copies of the data: save what you need from them and delete one. Then run "sudo {command} update" on this computer (on Windows, "{command} update" as administrator).',
  ],
  newer_installed: ['{product} {version} was installed since then, and stays.'],
  older_data: [
    '{product} {version} stays, but on the data from before the update, when {dataOf} was running.',
  ],
  tried_again: ['The next update tries it again.'],
  record_lost: [
    'An update or a rollback was cut off and cannot be finished, because its record is damaged.',
  ],
  check_data: [
    '{product} stays stopped, because the data in {data} may be incomplete. The data from before are in {folder}. Put them back, or check the ones that are there. Then move the folder {attempt} elsewhere, run "sudo {command} update" (on Windows, "{command} update" as administrator) and start the service.',
  ],
  leftover: [
    'What an earlier update left in {folder} cannot be cleared away or finished. If {product} runs and nobody needs the older data in it, move that folder elsewhere.',
    'An earlier update was cut off and cannot be finished. Try again. If that does not help, restart this computer and have its disk checked.',
  ],
  updater_down: [
    'The part of {product} that installs updates does not start ({name}).',
    'The part of {product} that installs updates does not start.',
  ],
  request_not_gone: [
    'The request could not be withdrawn, so the daily update may still carry it out.',
  ],
  not_begun: [
    'Another program was installing packages on this computer, so the update did not start. It will be tried again automatically.',
  ],
  packages_too_long: [
    'The update was not installed because other programs kept changing packages on this computer. Nothing was changed. Ask for the update again.',
  ],
  saved_apart: ['What {product} saves until then may end up only in {folder}.'],
  kept_gone: ['The saved package of {product} {version} is gone.'],
  kept_damaged: ['The saved package of {product} {version} is damaged or was changed.'],
  kept_refused: ['The saved package of {product} {version} could not be installed completely.'],
  not_repaired: [
    'The installed {product} {version} was checked and is complete, so it was left as it is.',
  ],
  not_whole: ['It is not certain that {product} {version} is installed completely.'],
  install_by_hand: [
    'Install {product} {version}, or a version later than {later}, by hand. After that, updates work again.',
    'Install a version of {product} later than {later} by hand. After that, updates work again.',
  ],
  data_back: [
    'When you install it, the data from before the update is put back. What was saved since the update is no longer in use after that; a copy is kept if one can be made.',
  ],
  data_back_if: [
    'If {product} {version} does not work with the data as it is, the data from before the update is put back when you install it. What was saved since the update is no longer in use after that; a copy is kept if one can be made.',
  ],
  part_unchecked: [
    'It was not checked whether everything else that belongs to {product} {version} is installed.',
  ],
  cannot_go_back: ['Going back to {product} {version} is not possible.'],
  being_replaced: [
    'If {product} is stopped, it stays stopped until that program has ended, because that program may be replacing it.',
  ],
  may_start: [
    'Windows may still start the {product} service after its last failure. Stop it again if it runs.',
  ],
  not_stopped: [
    'The {product} service was stopped before and could not be stopped again, so it may be running.',
  ],
  start_later: [
    'The version from before is back, and {product} stays stopped, as it was. The part of {product} that installs updates is still making sure that it stays so. To run {product}, start it once that part has ended.',
  ],
  not_tried_again: ['The update will not be tried again automatically, so ask for it again.'],
} satisfies Record<string, readonly string[]>;

const es: Record<keyof typeof en, readonly string[]> = {
  in_use: [
    'Hay otra copia de {product} en marcha en este equipo (proceso {process}). Deténgala y vuelva a intentarlo.',
    'Hay otra copia de {product} en marcha en este equipo. Deténgala y vuelva a intentarlo.',
  ],
  no_room: [
    'Falta espacio libre en {place}: se necesitan {need} MB y hay {free} MB libres. Libere al menos {more} MB más.',
  ],
  packages_busy: [
    'Otro programa ({program}, proceso {process}) está instalando o eliminando paquetes en este equipo. Tiene bloqueado {lock}.',
    'Otro programa está instalando o eliminando paquetes en este equipo. Tiene bloqueado {lock}.',
    'Otro programa está instalando o eliminando paquetes en este equipo.',
  ],
  goes_on: [
    'La actualización continúa por sí sola en un plazo de {minutes} minutos después de que termine ese programa.',
  ],
  stays_stopped: [
    'Si {product} está detenido, seguirá así hasta que termine ese programa, porque sus datos y la versión instalada podrían no ser compatibles.',
  ],
  not_started: ['No se pudo iniciar el servicio de {product}. Su registro indica el motivo.'],
  not_running: ['{product} {version} no se puso en marcha como debía.'],
  start_limit: ['{product} {version} seguía arrancando después de {minutes} minutos.'],
  disabled: [
    'El servicio {service} está desactivado, así que una actualización no pudo iniciarlo. Actívelo con "{enable}" y vuelva a intentarlo.',
    'El servicio de {product} está desactivado, así que una actualización no pudo iniciarlo. Actívelo y vuelva a intentarlo.',
  ],
  not_packaged: [
    'Esta copia de {product} no se instaló con el paquete de una versión publicada, así que no puede actualizarse sola. Instale el paquete una vez.',
  ],
  data_folder: [
    'El directorio de datos de {product} no es seguro: el servicio no volvería a iniciarse con él. No se cambió nada.',
  ],
  link_in_data: [
    'Hay un enlace en el directorio de datos: {path}. Una actualización no podría restaurar datos que contengan un enlace. Si no creó usted el enlace, elimínelo. Si lo creó usted, ponga en su lugar aquello a lo que apunta, o elimínelo, y vuelva a intentarlo.',
  ],
  source: [
    'No se pudo encontrar ni descargar la versión. Compruebe la conexión de este equipo y el origen de versiones.',
  ],
  not_verified: ['Lo descargado no es una versión auténtica, así que no se instaló.'],
  package: ['No se pudo instalar el paquete.'],
  no_way_back: ['No hay ninguna actualización que revertir.'],
  ask_again: ['Si todavía quiere volver a la versión anterior, solicítelo de nuevo.'],
  update_running: ['Hay otra actualización en curso. Espere a que termine.'],
  cut_short: [
    'Una actualización o una vuelta a la versión anterior se interrumpió antes de terminar.',
  ],
  not_undone: ['Tampoco se pudo volver a {product} {version}.'],
  not_replaced: [
    'Los datos quedaron como estaban, porque no se podían reemplazar de forma segura.',
  ],
  data_kept: ['Hay una copia de los datos en {folder}.'],
  saved_since: [
    'Lo que {product} guardó desde el inicio de la actualización está en esa copia, no en los datos que se usan ahora.',
  ],
  data_lost: [
    'No se pudo hacer una copia de los datos reemplazados, así que se perdió lo que {product} guardó desde el inicio de la actualización.',
  ],
  run_update: [
    'Para continuar ahora, ejecute "sudo {command} update" en este equipo (en Windows, "{command} update" como administrador).',
  ],
  too_many_copies: [
    'Se interrumpió demasiadas veces y {product} sigue detenido. {folder} contiene {copies} copias de los datos: guarde lo que necesite de ellas y elimine una. Después ejecute "sudo {command} update" en este equipo (en Windows, "{command} update" como administrador).',
  ],
  newer_installed: ['Desde entonces se instaló {product} {version}, que se mantiene.'],
  older_data: [
    '{product} {version} se mantiene, pero con los datos de antes de la actualización, cuando funcionaba la versión {dataOf}.',
  ],
  tried_again: ['La próxima actualización lo intentará de nuevo.'],
  record_lost: [
    'Una actualización o una vuelta a la versión anterior se interrumpió y no puede terminarse, porque está dañado el archivo que guarda su estado.',
  ],
  check_data: [
    '{product} sigue detenido, porque los datos que hay en {data} podrían estar incompletos. Los datos anteriores están en {folder}. Restáurelos o compruebe los datos actuales. Después mueva el directorio {attempt} a otro sitio, ejecute "sudo {command} update" (en Windows, "{command} update" como administrador) e inicie el servicio.',
  ],
  leftover: [
    'Lo que una actualización anterior dejó en {folder} no puede eliminarse ni terminarse. Si {product} funciona y nadie necesita los datos antiguos que contiene, mueva ese directorio a otro sitio.',
    'Una actualización anterior se interrumpió y no puede terminarse. Vuelva a intentarlo. Si no sirve, reinicie este equipo y haga revisar su disco.',
  ],
  updater_down: [
    'La parte de {product} que instala las actualizaciones no se inicia ({name}).',
    'La parte de {product} que instala las actualizaciones no se inicia.',
  ],
  request_not_gone: [
    'No se pudo retirar la solicitud, así que la actualización diaria todavía podría atenderla.',
  ],
  not_begun: [
    'Otro programa estaba instalando paquetes en este equipo, así que la actualización no empezó. Se volverá a intentar automáticamente.',
  ],
  packages_too_long: [
    'La actualización no se instaló porque otros programas estuvieron cambiando paquetes en este equipo todo el tiempo. No se cambió nada. Solicite la actualización de nuevo.',
  ],
  saved_apart: ['Lo que {product} guarde hasta entonces podría quedar solo en {folder}.'],
  kept_gone: ['Ya no está el paquete guardado de {product} {version}.'],
  kept_damaged: ['El paquete guardado de {product} {version} está dañado o fue modificado.'],
  kept_refused: ['El paquete guardado de {product} {version} no se pudo instalar por completo.'],
  not_repaired: [
    'Se comprobó que la instalación de {product} {version} está completa, así que se dejó como estaba.',
  ],
  not_whole: ['No se sabe con certeza si {product} {version} está instalado por completo.'],
  install_by_hand: [
    'Instale manualmente {product} {version} o una versión posterior a {later}. Después, las actualizaciones volverán a funcionar.',
    'Instale manualmente una versión de {product} posterior a {later}. Después, las actualizaciones volverán a funcionar.',
  ],
  data_back: [
    'Al instalarlo, se restaurarán los datos de antes de la actualización. Lo que se haya guardado desde la actualización dejará de usarse; se conservará una copia si se puede hacer.',
  ],
  data_back_if: [
    'Si {product} {version} no funciona con los datos tal como están, al instalarlo se restaurarán los de antes de la actualización. Lo que se haya guardado desde la actualización dejará de usarse; se conservará una copia si se puede hacer.',
  ],
  part_unchecked: [
    'No se comprobó si está instalado todo lo demás que pertenece a {product} {version}.',
  ],
  cannot_go_back: ['No es posible volver a {product} {version}.'],
  being_replaced: [
    'Si {product} está detenido, seguirá así hasta que termine ese programa, porque este podría estar reemplazándolo.',
  ],
  may_start: [
    'Tras el último fallo del servicio de {product}, Windows todavía podría volver a iniciarlo. Si está en marcha, deténgalo de nuevo.',
  ],
  not_stopped: [
    'El servicio de {product} estaba detenido antes y no se pudo volver a detener, así que podría estar en marcha.',
  ],
  start_later: [
    'Se ha restaurado la versión anterior y {product} sigue detenido, como estaba. La parte de {product} que instala las actualizaciones todavía se está asegurando de que siga así. Para usar {product}, inícielo cuando esa parte haya terminado.',
  ],
  not_tried_again: [
    'La actualización no se volverá a intentar automáticamente, así que solicítela de nuevo.',
  ],
};

const detailLabels = { en: 'Details:', es: 'Detalles:' };

/** Every code there is a sentence for. */
export const updateTextCodes: readonly string[] = Object.keys(en);

/**
 * The reason of a failure in the page's language, or undefined if it has no code or one that
 * this version has no sentence for: then show the message that came with it, which is whole.
 */
export function updateReason(
  failure: UpdateFailure,
  product: UpdateProduct,
): UpdateReason | undefined {
  const tag = typeof document === 'undefined' ? '' : document.documentElement.lang;
  const language = tag.toLowerCase().split('-')[0] === 'es' ? 'es' : 'en';
  const texts = failure.texts ?? [];
  if (texts.length === 0) return undefined;
  const sentences: string[] = [];
  for (const text of texts) {
    const sentence = worded(text, product, language);
    if (sentence === undefined) return undefined;
    sentences.push(sentence);
  }
  return {
    sentences,
    ...(failure.detail && { detail: failure.detail }),
    detailLabel: detailLabels[language],
  };
}

function worded(
  { code, values }: UpdateText,
  product: UpdateProduct,
  language: 'en' | 'es',
): string | undefined {
  if (!isKnown(code)) return undefined;
  const names = new Map<string, string | number>([
    ['product', product.name],
    ['command', product.command],
    ...Object.entries(values ?? {}),
  ]);
  const number = new Intl.NumberFormat(language);
  for (const sentence of { en, es }[language][code]) {
    if (placeholders(sentence).every((name) => (names.get(name) ?? '') !== '')) {
      return sentence.replace(/\{(\w+)\}/g, (_, name: string) => {
        const value = names.get(name) ?? '';
        return typeof value === 'number' && name !== 'process' ? number.format(value) : `${value}`;
      });
    }
  }
  return undefined;
}

function isKnown(code: string): code is keyof typeof en {
  return Object.hasOwn(en, code);
}

function placeholders(sentence: string): string[] {
  return Array.from(sentence.matchAll(/\{(\w+)\}/g), (match) => match[1] ?? '');
}
