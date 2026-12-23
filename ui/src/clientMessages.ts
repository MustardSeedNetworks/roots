// The failures the interface words itself, because no server did: nothing
// answered, or the answer carried no message.

const en = {
  aborted: 'The action was cancelled.',
  network: 'Could not reach the server.',
  networkHint: 'Check that the service is running and reachable, then retry.',
  internal: 'Something went wrong in the interface.',
  internalHint: 'Retry the action. If it keeps failing, report it with what you were doing.',
  noDetails: (status: string) => `The server answered ${status} without details.`,
  logHint: 'Look in the service log for the cause.',
  logLineHint: (requestId: string) =>
    `Look in the service log for the line with request_id=${requestId}.`,
};

const es: typeof en = {
  aborted: 'La acción se canceló.',
  network: 'No se pudo contactar con el servidor.',
  networkHint: 'Compruebe que el servicio esté en marcha y accesible, y vuelva a intentarlo.',
  internal: 'Algo falló en la interfaz.',
  internalHint: 'Repita la acción. Si sigue fallando, informe del problema y de lo que hacía.',
  noDetails: (status) => `El servidor respondió ${status} sin más detalles.`,
  logHint: 'Busque la causa en el registro del servicio.',
  logLineHint: (requestId) =>
    `Busque en el registro del servicio la línea con request_id=${requestId}.`,
};

/** In the page's language: every product keeps `<html lang>` on the one picked in it. */
export function clientMessages(): typeof en {
  const language = typeof document === 'undefined' ? '' : document.documentElement.lang;
  return language.toLowerCase().split('-')[0] === 'es' ? es : en;
}
