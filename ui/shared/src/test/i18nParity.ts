/**
 * The en/es locale parity gate every product runs: each translation ships the
 * same namespace files and the same key paths as the reference locale, every
 * namespace the UI loads is under the gate, and do-not-translate terms survive
 * translation.
 *
 * The files come from the product's own `import.meta.glob`, never from a hand
 * list: a hand list of namespaces skipped `pages` once, and deleting a key from
 * it failed nothing.
 *
 * A do-not-translate term matches case-insensitively (a term that opens a
 * sentence still counts) and as a whole word (`EIR` does not match `their`).
 */
import { describe, expect, it } from 'vitest';

/** One locale's files, as `import.meta.glob('<dir>/en/*.json', { eager: true, import: 'default' })`. */
export type LocaleFiles = Readonly<Record<string, unknown>>;

export interface I18nParityOptions {
  /** The locale every translation is checked against, usually en. */
  reference: LocaleFiles;
  /** Each translation's files, keyed by language. */
  translations: Readonly<Record<string, LocaleFiles>>;
  /** Every namespace the UI loads. */
  namespaces: readonly string[];
  /**
   * Standards, protocol names, acronyms and units that must appear verbatim in
   * a translation whenever the reference value has them. Leave out words that
   * double as ordinary English verbs; a translator cannot keep those.
   */
  doNotTranslate?: readonly string[];
}

/** `<dir>/<lang>/<ns>.json` -> `<ns>`. */
function byNamespace(files: LocaleFiles): Map<string, unknown> {
  return new Map(
    Object.entries(files).map(([path, json]) => [path.replace(/^.*\/(.+)\.json$/, '$1'), json]),
  );
}

function join(prefix: string, key: string): string {
  return prefix === '' ? key : `${prefix}.${key}`;
}

function keyPaths(node: unknown, prefix = ''): string[] {
  if (Array.isArray(node)) return node.flatMap((v, i) => keyPaths(v, `${prefix}[${i}]`));
  if (node !== null && typeof node === 'object') {
    return Object.entries(node).flatMap(([k, v]) => keyPaths(v, join(prefix, k)));
  }
  return [prefix];
}

function stringEntries(node: unknown, prefix = ''): [string, string][] {
  if (typeof node === 'string') return [[prefix, node]];
  if (Array.isArray(node)) return node.flatMap((v, i) => stringEntries(v, `${prefix}[${i}]`));
  if (node !== null && typeof node === 'object') {
    return Object.entries(node).flatMap(([k, v]) => stringEntries(v, join(prefix, k)));
  }
  return [];
}

const sorted = (values: Iterable<string>) => [...values].sort((a, b) => a.localeCompare(b));

/** Key paths in `reference` that `translation` lacks, then the reverse. */
export function keyDifferences(
  reference: unknown,
  translation: unknown,
): { missing: string[]; extra: string[] } {
  const ref = new Set(keyPaths(reference));
  const tr = new Set(keyPaths(translation));
  return {
    missing: sorted([...ref].filter((k) => !tr.has(k))),
    extra: sorted([...tr].filter((k) => !ref.has(k))),
  };
}

function termPattern(term: string): RegExp {
  const escaped = term.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  return new RegExp(`(?:^|\\W)${escaped}(?:\\W|$)`, 'i');
}

/** `path: en has "term" but es does not`, for every term a translated value dropped. */
export function untranslatedTermViolations(
  reference: unknown,
  translation: unknown,
  terms: readonly string[],
): string[] {
  const patterns = terms.map((term) => ({ term, rx: termPattern(term) }));
  const translated = new Map(stringEntries(translation));
  return stringEntries(reference).flatMap(([path, value]) => {
    const other = translated.get(path);
    if (!other) return [];
    return patterns
      .filter(({ rx }) => rx.test(value) && !rx.test(other))
      .map(({ term }) => `${path}: reference has "${term}" but the translation does not`);
  });
}

/** Registers the parity suite: one test per namespace and translation, plus the coverage checks. */
export function describeI18nParity({
  reference,
  translations,
  namespaces,
  doNotTranslate = [],
}: I18nParityOptions): void {
  const ref = byNamespace(reference);
  for (const [lang, files] of Object.entries(translations)) {
    const tr = byNamespace(files);
    describe(`i18n parity: ${lang}`, () => {
      it('ships the same namespace files as the reference', () => {
        expect(sorted(tr.keys())).toEqual(sorted(ref.keys()));
      });

      it('covers every namespace the UI loads', () => {
        expect(namespaces.filter((ns) => !ref.has(ns) || !tr.has(ns))).toEqual([]);
      });

      for (const [ns, refJson] of ref) {
        if (!tr.has(ns)) continue;
        const trJson = tr.get(ns);
        it(`${ns}: same key paths`, () => {
          const { missing, extra } = keyDifferences(refJson, trJson);
          expect(missing, `keys missing from ${lang}`).toEqual([]);
          expect(extra, `keys only in ${lang}`).toEqual([]);
        });
        if (doNotTranslate.length > 0) {
          it(`${ns}: do-not-translate terms kept`, () => {
            expect(untranslatedTermViolations(refJson, trJson, doNotTranslate)).toEqual([]);
          });
        }
      }
    });
  }
}
