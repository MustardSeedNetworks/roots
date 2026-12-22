/**
 * A source scan for what pulls a product off the shared type, control and
 * colour scales, for a product's vitest. It reads text, not a parse tree:
 * each rule is a pattern a reviewer would grep for, so a finding is always
 * one line a person can find and fix.
 *
 * Findings are counted per file and rule against a checked-in baseline that
 * only goes down. Debt sits in the baseline; a permanent, reasoned exception
 * sits in `allow`.
 */
import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

export const CONFORMANCE_RULES = [
  'raw-control',
  'arbitrary-type-size',
  'raw-colour',
  'inline-font-size',
  'heading-off-scale',
  'locale-blind-format',
  'shared-class-redefined',
] as const;

export type ConformanceRule = (typeof CONFORMANCE_RULES)[number];

export interface ConformanceFinding {
  /** Relative to `root`, with forward slashes. */
  file: string;
  line: number;
  rule: ConformanceRule;
  text: string;
}

export interface ConformanceAllow {
  file: string;
  rule: ConformanceRule;
  reason: string;
}

/** `file → rule → count`, the debt a product has agreed to pay down. */
export type ConformanceBaseline = Record<string, Partial<Record<ConformanceRule, number>>>;

export interface ConformanceOptions {
  /** The product's ui folder; finding paths are relative to it. */
  root: string;
  /** Folders under `root` to scan, such as `['src']`. */
  dirs: readonly string[];
  allow?: readonly ConformanceAllow[];
  /** Rules to run. Default: all of them. */
  rules?: readonly ConformanceRule[];
}

/**
 * The shared stylesheets, two levels up from this module in the source tree
 * and in the package. Built from a path, not `new URL(..., import.meta.url)`,
 * which Vite rewrites into a served asset URL under a browser-like environment.
 */
const THEME_DIR = resolve(dirname(fileURLToPath(import.meta.url)), '../../theme');
const SHARED_CSS = ['msn-shared.css', 'msn-scale.css'];
/** Theme scopes a product is meant to extend with its own tokens. */
const SCOPES = new Set(['dark']);

const PALETTE =
  'slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose';
const COLOUR_UTILITY =
  'text|bg|border|border-[trblxy]|ring|ring-offset|outline|divide|fill|stroke|from|via|to|placeholder|accent|caret|decoration|shadow';

/** Inputs with no shared component: the browser draws them, not the scale. */
const NATIVE_INPUT = /^<input\b[^>]*\btype=["'{]*(file|hidden|range|color)\b/;

const SOURCE_RULES: readonly {
  rule: ConformanceRule;
  pattern: RegExp;
  skip?: RegExp;
}[] = [
  {
    rule: 'raw-control',
    pattern: /<(button|input|select|textarea|table)\b/g,
    skip: NATIVE_INPUT,
  },
  {
    rule: 'arbitrary-type-size',
    pattern: /\btext-\[(?:\d|\.\d|length:|calc\(|clamp\()[^\]]*\]/g,
  },
  {
    rule: 'raw-colour',
    pattern: new RegExp(
      `\\b(?:${COLOUR_UTILITY})-(?:(?:${PALETTE})-\\d{2,3}|\\[(?:#|rgba?\\(|hsla?\\(|oklch\\())`,
      'g',
    ),
  },
  { rule: 'inline-font-size', pattern: /\bfontSize\s*:/g },
  {
    rule: 'heading-off-scale',
    pattern: /<h[1-4]\b[^>]*?\btext-(?:xs|sm|base|lg|xl|[2-9]xl)\b/g,
  },
  {
    // No locale means the browser's language, and a literal one is fixed: both
    // ignore the language picked in the product. Pass useLocale() or localeFor().
    rule: 'locale-blind-format',
    pattern:
      /(?:\.toLocale(?:Date|Time)?String|\bIntl\.(?:DateTime|Number|RelativeTime|List)Format)\(\s*(?:\)|\[|undefined\b|['"`])/g,
  },
];

function lineAt(text: string, index: number): number {
  let line = 1;
  for (let i = 0; i < index; i++) if (text.charCodeAt(i) === 10) line++;
  return line;
}

/** Class names a stylesheet defines with a bare `.name` or `.name:state` selector. */
export function definedClasses(css: string): Set<string> {
  const names = new Set<string>();
  const uncommented = css.replace(/\/\*[\s\S]*?\*\//g, '');
  for (const [, head = ''] of uncommented.matchAll(/([^{};]+)\{/g)) {
    for (const selector of head.split(',')) {
      const bare = /^\s*\.([a-zA-Z][\w-]*)(?::[\w-]+)*\s*$/.exec(selector);
      if (bare?.[1]) names.add(bare[1]);
    }
  }
  return names;
}

let sharedClassCache: Set<string> | undefined;

/** Every class theme.css and scale.css ship. */
export function sharedClasses(): Set<string> {
  sharedClassCache ??= new Set(
    SHARED_CSS.flatMap((file) => [...definedClasses(readFileSync(join(THEME_DIR, file), 'utf8'))]),
  );
  return sharedClassCache;
}

/** Findings in one file's text. `file` only labels them. */
export function scanText(
  file: string,
  text: string,
  rules: readonly ConformanceRule[] = CONFORMANCE_RULES,
): ConformanceFinding[] {
  const wanted = new Set(rules);
  const found: ConformanceFinding[] = [];
  const add = (rule: ConformanceRule, index: number, match: string) =>
    found.push({ file, line: lineAt(text, index), rule, text: match.trim() });

  if (file.endsWith('.css')) {
    if (!wanted.has('shared-class-redefined')) return found;
    const shared = sharedClasses();
    const uncommented = text.replace(/\/\*[\s\S]*?\*\//g, (c) => c.replace(/[^\n]/g, ' '));
    for (const { 0: head, index } of uncommented.matchAll(/[^{};]+\{/g)) {
      const at = index + head.length - head.trimStart().length;
      for (const name of definedClasses(head)) {
        if (shared.has(name) && !SCOPES.has(name)) add('shared-class-redefined', at, `.${name}`);
      }
    }
    return found;
  }

  for (const { rule, pattern, skip } of SOURCE_RULES) {
    if (!wanted.has(rule)) continue;
    for (const m of text.matchAll(pattern)) {
      if (skip?.test(text.slice(m.index, m.index + 300))) continue;
      add(rule, m.index, m[0]);
    }
  }
  return found;
}

const SCANNED = /\.(tsx|ts|css)$/;
const SKIPPED = /(^|\/)(node_modules|dist)\/|\.(test|spec|stories)\.tsx?$|\.d\.ts$/;

/** Findings under `dirs`, less the allowed ones, sorted by file and line. */
export function findUiConformance({
  root,
  dirs,
  allow = [],
  rules = CONFORMANCE_RULES,
}: ConformanceOptions): ConformanceFinding[] {
  for (const entry of allow) {
    if (!entry.reason.trim()) {
      throw new Error(`Allow entry for ${entry.file} (${entry.rule}) needs a reason.`);
    }
  }
  const allowed = new Set(allow.map((a) => `${a.file}\0${a.rule}`));
  const found: ConformanceFinding[] = [];
  for (const dir of dirs) {
    const base = join(root, dir);
    for (const entry of readdirSync(base, {
      recursive: true,
      encoding: 'utf8',
    })) {
      const file = relative(root, join(base, entry)).split(sep).join('/');
      if (!SCANNED.test(file) || SKIPPED.test(file)) continue;
      const text = readFileSync(join(root, file), 'utf8');
      for (const finding of scanText(file, text, rules)) {
        if (!allowed.has(`${finding.file}\0${finding.rule}`)) found.push(finding);
      }
    }
  }
  return found.sort((a, b) => a.file.localeCompare(b.file) || a.line - b.line);
}

export function conformanceCounts(findings: readonly ConformanceFinding[]): ConformanceBaseline {
  const counts: ConformanceBaseline = {};
  for (const { file, rule } of findings) {
    const perFile = counts[file] ?? {};
    perFile[rule] = (perFile[rule] ?? 0) + 1;
    counts[file] = perFile;
  }
  return counts;
}

/**
 * The baseline file's text: files and rules sorted, one file per line, so two
 * branches that pay down different files do not conflict.
 */
export function formatBaseline(counts: ConformanceBaseline): string {
  const files = Object.entries(counts).sort(([a], [b]) => a.localeCompare(b));
  const lines = files.map(([file, perFile]) => {
    const rules = CONFORMANCE_RULES.filter((rule) => perFile[rule]);
    const body = rules.map((rule) => `"${rule}": ${perFile[rule]}`).join(', ');
    return `  ${JSON.stringify(file)}: { ${body} }`;
  });
  return lines.length ? `{\n${lines.join(',\n')}\n}\n` : '{}\n';
}

/**
 * Throws when a file breaks a rule more often than the baseline allows, and
 * when the baseline allows more than a file now does: a ratchet that is not
 * lowered lets the debt come back.
 */
export function assertUiConformance(
  findings: readonly ConformanceFinding[],
  baseline: ConformanceBaseline,
): void {
  const counts = conformanceCounts(findings);
  const grown: string[] = [];
  const stale: string[] = [];
  const files = new Set([...Object.keys(counts), ...Object.keys(baseline)]);
  for (const file of files) {
    for (const rule of CONFORMANCE_RULES) {
      const now = counts[file]?.[rule] ?? 0;
      const allowed = baseline[file]?.[rule] ?? 0;
      if (now > allowed) {
        grown.push(
          ...findings
            .filter((f) => f.file === file && f.rule === rule)
            .map((f) => `${f.file}:${f.line} ${f.rule}: ${f.text}`),
        );
      } else if (now < allowed) {
        stale.push(`${file} ${rule}: baseline ${allowed}, now ${now}`);
      }
    }
  }
  if (grown.length === 0 && stale.length === 0) return;
  const parts: string[] = [];
  if (grown.length) {
    parts.push(
      `UI conformance: findings above the baseline. Use the shared component or scale class, or add an allow entry with a reason:\n  ${grown.join('\n  ')}`,
    );
  }
  if (stale.length) {
    parts.push(
      `UI conformance: the baseline is higher than the code. Lower it (formatBaseline writes the file):\n  ${stale.join('\n  ')}`,
    );
  }
  throw new Error(parts.join('\n\n'));
}
