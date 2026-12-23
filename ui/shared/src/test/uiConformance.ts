/**
 * A source scan for what pulls a product off the shared type, control and
 * colour scales, for a product's vitest. It reads text, not a parse tree:
 * each rule is a pattern a reviewer would grep for, so a finding is always
 * one line a person can find and fix.
 *
 * There is no list of accepted findings. What has a reason to break a rule says
 * so where it does, in a comment that names the rule and covers the one line
 * below it:
 *
 *   // raw-control: the whole row is the target, with several columns in it
 *   <button …
 *
 * An exemption that covers nothing is itself a finding, so none outlives its
 * reason, and the check prints how many there are, so growth shows.
 */
import { appendFileSync, readdirSync, readFileSync } from 'node:fs';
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

/**
 * The rules a design can have a reason to break. A date in the wrong language or
 * a heading off the scale is always a defect.
 */
const EXEMPTIBLE: readonly ConformanceRule[] = ['raw-control', 'raw-colour', 'inline-font-size'];

export interface ConformanceFinding {
  /** Relative to `root`, with forward slashes. */
  file: string;
  line: number;
  rule: ConformanceRule;
  text: string;
}

export interface ConformanceOptions {
  /** The product's ui folder; finding paths are relative to it. */
  root: string;
  /** Folders under `root` to scan, such as `['src']`. */
  dirs: readonly string[];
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
    // Reads the browser's time zone and formats nothing.
    skip: /^Intl\.DateTimeFormat\(\)\.resolvedOptions\b/,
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

const COMMENT = `\\/\\*[\\s\\S]*?\\*\\/|(?<=^|[\\s{(,;])\\/\\/[^\\n]*(?:\\n[ \\t]*\\/\\/[^\\n]*)*`;
/** Strings come first, so the `/*` in a glob does not open a comment. */
const STRING_OR_COMMENT = new RegExp(
  `'(?:\\\\.|[^'\\\\\\n])*'|"(?:\\\\.|[^"\\\\\\n])*"|(${COMMENT})`,
  'gm',
);
const EXEMPTION = new RegExp(`^(${CONFORMANCE_RULES.join('|')}):\\s*(.*)$`, 's');

interface Exemption {
  line: number;
  rule: ConformanceRule;
  reason: string;
  /** The line it covers. */
  covers: number;
}

/** The source with its comments blanked, line by line, and the exemptions they hold. */
function readComments(text: string): { code: string; exemptions: Exemption[] } {
  const comments: { index: number; end: number; body: string }[] = [];
  const code = text.replace(STRING_OR_COMMENT, (match, comment: string | undefined, index) => {
    if (comment === undefined) return match;
    const body = comment.replace(/^\/\*+|\*\/$|^[ \t]*\/\/|^[ \t]*\*(?!\/)/gm, '').trim();
    comments.push({ index, end: index + match.length, body });
    return match.replace(/[^\n]/g, ' ');
  });
  const lines = code.split('\n');
  const isCode = (line: string): boolean => /[^\s{}]/.test(line);
  const exemptions = comments.flatMap(({ index, end, body }): Exemption[] => {
    const [, rule, reason = ''] = EXEMPTION.exec(body) ?? [];
    if (rule === undefined) return [];
    const line = lineAt(text, index);
    let covers = lineAt(text, end);
    while (covers < lines.length && !isCode(lines[covers - 1] ?? '')) covers++;
    return [{ line, rule: rule as ConformanceRule, reason, covers }];
  });
  return { code, exemptions };
}

function countByRule(
  entries: readonly { rule: ConformanceRule }[],
): ConformanceReport['exemptions'] {
  const counts: ConformanceReport['exemptions'] = {};
  for (const { rule } of entries) counts[rule] = (counts[rule] ?? 0) + 1;
  return counts;
}

function exemptionProblem({ rule, reason }: Exemption, used: boolean): string | undefined {
  if (!EXEMPTIBLE.includes(rule)) return 'this rule has no exemptions: fix what it finds';
  if (!used) return 'this exemption covers nothing: delete it';
  return reason === '' ? 'this exemption gives no reason' : undefined;
}

export interface ConformanceReport {
  findings: ConformanceFinding[];
  /** How many lines are exempt, by rule. */
  exemptions: Partial<Record<ConformanceRule, number>>;
}

/** One file's text. `file` only labels the findings. */
export function scanText(
  file: string,
  text: string,
  rules: readonly ConformanceRule[] = CONFORMANCE_RULES,
): ConformanceReport {
  const wanted = new Set(rules);
  const found: ConformanceFinding[] = [];
  const add = (rule: ConformanceRule, index: number, match: string) =>
    found.push({ file, line: lineAt(text, index), rule, text: match.trim() });

  if (file.endsWith('.css')) {
    if (!wanted.has('shared-class-redefined')) return { findings: found, exemptions: {} };
    const shared = sharedClasses();
    const uncommented = text.replace(/\/\*[\s\S]*?\*\//g, (c) => c.replace(/[^\n]/g, ' '));
    for (const { 0: head, index } of uncommented.matchAll(/[^{};]+\{/g)) {
      const at = index + head.length - head.trimStart().length;
      for (const name of definedClasses(head)) {
        if (shared.has(name) && !SCOPES.has(name)) add('shared-class-redefined', at, `.${name}`);
      }
    }
    return { findings: found, exemptions: {} };
  }

  const { code, exemptions } = readComments(text);
  const used = new Set<Exemption>();
  for (const { rule, pattern, skip } of SOURCE_RULES) {
    if (!wanted.has(rule)) continue;
    for (const m of code.matchAll(pattern)) {
      if (skip?.test(code.slice(m.index, m.index + 300))) continue;
      const line = lineAt(code, m.index);
      const exemption = EXEMPTIBLE.includes(rule)
        ? exemptions.find((e) => e.rule === rule && e.covers === line)
        : undefined;
      if (exemption) used.add(exemption);
      else add(rule, m.index, m[0]);
    }
  }
  for (const exemption of exemptions) {
    if (!wanted.has(exemption.rule)) continue;
    const problem = exemptionProblem(exemption, used.has(exemption));
    if (problem) found.push({ file, line: exemption.line, rule: exemption.rule, text: problem });
  }
  return { findings: found, exemptions: countByRule([...used]) };
}

const SCANNED = /\.(tsx|ts|css)$/;
const SKIPPED = /(^|\/)(node_modules|dist)\/|\.(test|spec|stories)\.tsx?$|\.d\.ts$/;

/** What `dirs` hold, findings sorted by file and line. */
export function findUiConformance({
  root,
  dirs,
  rules = CONFORMANCE_RULES,
}: ConformanceOptions): ConformanceReport {
  const found: ConformanceFinding[] = [];
  const exemptions: ConformanceReport['exemptions'] = {};
  for (const dir of dirs) {
    const base = join(root, dir);
    for (const entry of readdirSync(base, {
      recursive: true,
      encoding: 'utf8',
    })) {
      const file = relative(root, join(base, entry)).split(sep).join('/');
      if (!SCANNED.test(file) || SKIPPED.test(file)) continue;
      const text = readFileSync(join(root, file), 'utf8');
      const report = scanText(file, text, rules);
      found.push(...report.findings);
      for (const rule of CONFORMANCE_RULES) {
        const count = report.exemptions[rule];
        if (count) exemptions[rule] = (exemptions[rule] ?? 0) + count;
      }
    }
  }
  found.sort((a, b) => a.file.localeCompare(b.file) || a.line - b.line);
  return { findings: found, exemptions };
}

/**
 * Throws when anything under `dirs` breaks a rule with no exemption beside it.
 * Prints the exemptions there are, and adds them to a GitHub job's summary.
 */
export function assertUiConformance(options: ConformanceOptions): void {
  const { findings, exemptions } = findUiConformance(options);
  const counts = Object.entries(exemptions).map(([rule, count]) => `${rule} ${count}`);
  const summary = `UI conformance exemptions: ${counts.join(', ') || 'none'}\n`;
  process.stdout.write(summary);
  if (process.env.GITHUB_STEP_SUMMARY) appendFileSync(process.env.GITHUB_STEP_SUMMARY, summary);
  if (findings.length === 0) return;
  const lines = findings.map((f) => `${f.file}:${f.line} ${f.rule}: ${f.text}`);
  throw new Error(
    `UI conformance: use the shared component or scale class. Where the design needs otherwise, say why in a comment above the line, such as \`// raw-control: <reason>\`:\n  ${lines.join('\n  ')}`,
  );
}
