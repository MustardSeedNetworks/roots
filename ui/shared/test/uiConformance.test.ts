import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import {
  assertUiConformance,
  type ConformanceFinding,
  conformanceCounts,
  definedClasses,
  findUiConformance,
  formatBaseline,
  scanText,
  sharedClasses,
} from '../src/test/uiConformance.js';

const rulesIn = (file: string, text: string) => scanText(file, text).map((f) => f.rule);

describe('scanText', () => {
  it('finds raw controls but not the inputs the browser draws', () => {
    const tsx = [
      '<button onClick={go}>Go</button>',
      '<input value={v} />',
      '<select>',
      '<textarea />',
      '<table>',
      '<input type="file" />',
      '<input\n  type="hidden"\n  name="x"\n/>',
      '<input type={"range"} />',
      '<Button>ok</Button>',
      '<tbody>',
    ].join('\n');
    expect(scanText('a.tsx', tsx).map((f) => [f.line, f.text])).toEqual([
      [1, '<button'],
      [2, '<input'],
      [3, '<select'],
      [4, '<textarea'],
      [5, '<table'],
    ]);
  });

  it('finds arbitrary type sizes but not arbitrary colours or scale sizes', () => {
    expect(
      rulesIn(
        'a.tsx',
        '"text-[11px] text-[.8rem] text-[length:var(--x)] text-[clamp(1rem,2vw,2rem)]"',
      ),
    ).toEqual(Array(4).fill('arbitrary-type-size'));
    expect(rulesIn('a.tsx', '"text-sm text-xl text-[#fff]"')).toEqual(['raw-colour']);
  });

  it('finds palette and literal colours but not theme tokens', () => {
    expect(
      rulesIn(
        'a.tsx',
        '"bg-red-500 text-slate-700 border-t-gray-200 ring-[rgba(0,0,0,0.1)] fill-[#0af] hover:bg-blue-50"',
      ),
    ).toEqual(Array(6).fill('raw-colour'));
    expect(rulesIn('a.tsx', '"bg-status-error text-text-primary border-border-subtle"')).toEqual(
      [],
    );
  });

  it('finds inline font sizes and headings sized outside the scale', () => {
    expect(rulesIn('a.tsx', 'style={{ fontSize: 12 }}')).toEqual(['inline-font-size']);
    expect(rulesIn('a.tsx', '<h2 className="text-lg font-semibold">')).toEqual([
      'heading-off-scale',
    ]);
    expect(rulesIn('a.tsx', '<h2 className="heading-2">')).toEqual([]);
    expect(rulesIn('a.tsx', '<h5 className="text-lg">')).toEqual([]);
  });

  it('finds dates and numbers formatted without the chosen language', () => {
    const blind = [
      'at.toLocaleString()',
      'at.toLocaleDateString(undefined, opts)',
      "at.toLocaleTimeString([], { hour: '2-digit' })",
      "n.toLocaleString('en-US')",
      'at.toLocaleString(\n  undefined,\n)',
      'new Intl.DateTimeFormat()',
      "new Intl.NumberFormat('en-US', opts)",
    ];
    for (const text of blind) expect(rulesIn('a.ts', text)).toEqual(['locale-blind-format']);
    const aware =
      'at.toLocaleString(locale); n.toLocaleString(localeFor(lang), o); new Intl.NumberFormat(locale)';
    expect(rulesIn('a.ts', aware)).toEqual([]);
  });

  it('finds product CSS that redefines a shared class, on its own line', () => {
    const css = [
      '/* .heading-1 { } in a comment */',
      '@layer components {',
      '  .card { color: red; }',
      '  .heading-1,',
      '  .stack-sm:hover { font-size: 2rem; }',
      '}',
      '.dark { --color-brand: #000; }',
      '.panel .heading-2 { margin: 0; }',
    ].join('\n');
    expect(scanText('index.css', css).map((f) => [f.line, f.text])).toEqual([
      [4, '.heading-1'],
      [4, '.stack-sm'],
    ]);
  });

  it('runs only the rules asked for', () => {
    expect(scanText('a.tsx', '<button className="bg-red-500">', ['raw-colour'])).toHaveLength(1);
    expect(scanText('a.css', '.heading-1 {}', ['raw-control'])).toEqual([]);
  });
});

describe('sharedClasses', () => {
  it('reads the classes theme.css and scale.css ship', () => {
    const shared = sharedClasses();
    for (const name of ['heading-1', 'section-title', 'flex-between', 'panel', 'target']) {
      expect(shared.has(name)).toBe(true);
    }
  });

  it('takes only bare class selectors', () => {
    expect([...definedClasses('.a, .b:hover:focus, .c .d, div.e, .f > .g { x: 1 }')]).toEqual([
      'a',
      'b',
    ]);
  });
});

describe('findUiConformance', () => {
  let root = '';
  afterEach(() => rmSync(root, { recursive: true, force: true }));

  const write = (files: Record<string, string>) => {
    root = mkdtempSync(join(tmpdir(), 'conformance-'));
    for (const [file, text] of Object.entries(files)) {
      mkdirSync(dirname(join(root, file)), { recursive: true });
      writeFileSync(join(root, file), text);
    }
  };

  it('walks the folders, skips tests and stories, and applies the allow-list', () => {
    write({
      'src/pages/A.tsx': '<button>\n<table>',
      'src/pages/B.tsx': '<select>\n\n<textarea>',
      'src/pages/A.test.tsx': '<button>',
      'src/pages/A.stories.tsx': '<button>',
      'src/index.css': '.heading-1 { }',
      'src/types.d.ts': 'fontSize: number',
      'e2e/x.ts': '<button>',
    });
    const findings = findUiConformance({
      root,
      dirs: ['src'],
      allow: [{ file: 'src/pages/A.tsx', rule: 'raw-control', reason: 'virtualized grid' }],
    });
    expect(findings.map((f) => `${f.file}:${f.line} ${f.rule}`)).toEqual([
      'src/index.css:1 shared-class-redefined',
      'src/pages/B.tsx:1 raw-control',
      'src/pages/B.tsx:3 raw-control',
    ]);
  });

  it('refuses an allow entry with no reason', () => {
    write({ 'src/a.tsx': '' });
    expect(() =>
      findUiConformance({
        root,
        dirs: ['src'],
        allow: [{ file: 'src/a.tsx', rule: 'raw-colour', reason: ' ' }],
      }),
    ).toThrow(/needs a reason/);
  });
});

describe('the baseline', () => {
  const finding = (file: string, rule: ConformanceFinding['rule'], line = 1) => ({
    file,
    line,
    rule,
    text: '<button',
  });
  const findings = [
    finding('src/b.tsx', 'raw-control'),
    finding('src/a.tsx', 'raw-colour'),
    finding('src/a.tsx', 'raw-control', 2),
    finding('src/a.tsx', 'raw-control', 9),
  ];

  it('counts per file and rule and writes one sorted file per line', () => {
    expect(conformanceCounts(findings)).toEqual({
      'src/b.tsx': { 'raw-control': 1 },
      'src/a.tsx': { 'raw-colour': 1, 'raw-control': 2 },
    });
    expect(formatBaseline(conformanceCounts(findings))).toBe(
      '{\n  "src/a.tsx": { "raw-control": 2, "raw-colour": 1 },\n  "src/b.tsx": { "raw-control": 1 }\n}\n',
    );
    expect(JSON.parse(formatBaseline(conformanceCounts(findings)))).toEqual(
      conformanceCounts(findings),
    );
    expect(formatBaseline({})).toBe('{}\n');
  });

  it('passes at the baseline', () => {
    expect(() => assertUiConformance(findings, conformanceCounts(findings))).not.toThrow();
    expect(() => assertUiConformance([], {})).not.toThrow();
  });

  it('fails above the baseline, listing every finding of that file and rule', () => {
    expect(() =>
      assertUiConformance(findings, {
        'src/a.tsx': { 'raw-colour': 1, 'raw-control': 1 },
        'src/b.tsx': { 'raw-control': 1 },
      }),
    ).toThrow(/src\/a\.tsx:2 raw-control: <button\n {2}src\/a\.tsx:9 raw-control/);
    expect(() => assertUiConformance([finding('src/new.tsx', 'raw-control')], {})).toThrow(
      /src\/new\.tsx:1/,
    );
  });

  it('fails when the baseline is higher than the code', () => {
    expect(() =>
      assertUiConformance(findings, {
        ...conformanceCounts(findings),
        'src/gone.tsx': { 'inline-font-size': 3 },
      }),
    ).toThrow(/src\/gone\.tsx inline-font-size: baseline 3, now 0/);
  });
});
