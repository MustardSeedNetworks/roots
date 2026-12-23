import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  assertUiConformance,
  definedClasses,
  findUiConformance,
  scanText,
  sharedClasses,
} from '../src/test/uiConformance.js';

const findingsIn = (file: string, text: string) => scanText(file, text).findings;
const rulesIn = (file: string, text: string) => findingsIn(file, text).map((f) => f.rule);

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
    expect(findingsIn('a.tsx', tsx).map((f) => [f.line, f.text])).toEqual([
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
    expect(rulesIn('a.ts', 'Intl.DateTimeFormat().resolvedOptions().timeZone')).toEqual([]);
  });

  it('reads past comments, but not past a glob or a URL', () => {
    expect(
      rulesIn('a.ts', '/**\n * <button>Save</button>\n */\n// a real <select> in a node\n'),
    ).toEqual([]);
    const code = "const pages = import.meta.glob('./pages/*Page.tsx');\n<button>\n/* end */";
    expect(findingsIn('a.tsx', code).map((f) => f.line)).toEqual([2]);
    expect(rulesIn('a.tsx', '<a href="https://x.test"><button>')).toEqual(['raw-control']);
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
    expect(findingsIn('index.css', css).map((f) => [f.line, f.text])).toEqual([
      [4, '.heading-1'],
      [4, '.stack-sm'],
    ]);
  });

  it('runs only the rules asked for', () => {
    expect(
      scanText('a.tsx', '<button className="bg-red-500">', ['raw-colour']).findings,
    ).toHaveLength(1);
    expect(scanText('a.css', '.heading-1 {}', ['raw-control']).findings).toEqual([]);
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

describe('exemptions', () => {
  const linesIn = (text: string) =>
    findingsIn('a.tsx', text).map((f) => `${f.line} ${f.rule}: ${f.text}`);

  it.each([
    ['a line comment', '// raw-control: a whole row\n<button'],
    ['a longer line comment', '// raw-control: a whole row,\n// in several columns\n<button'],
    ['a JSX comment', '{/* raw-control: a whole row,\n    in several columns */}\n<button'],
    ['a comment on the line itself', '<button // raw-control: a whole row'],
  ])('come from %s', (_, text) => {
    expect(linesIn(text)).toEqual([]);
  });

  it('cover the next line only', () => {
    expect(linesIn('// raw-control: a whole row\n<button>\n<button>')).toEqual([
      '3 raw-control: <button',
    ]);
  });

  it('cover one line of a table, not the table', () => {
    const table = [
      '// raw-colour: the colours of the wires themselves',
      'const WIRE = {',
      "  orange: 'bg-orange-500',",
      '  // raw-colour: the colour of the wire itself',
      "  blue: 'bg-blue-500',",
      '};',
    ].join('\n');
    expect(linesIn(table)).toEqual([
      '3 raw-colour: bg-orange-500',
      '1 raw-colour: this exemption covers nothing: delete it',
    ]);
  });

  it('cover only the rule they name', () => {
    expect(linesIn('// raw-control: a swatch\n<button className="bg-red-500">')).toEqual([
      '2 raw-colour: bg-red-500',
    ]);
  });

  it('are findings themselves when they cover nothing or give no reason', () => {
    expect(linesIn('// raw-control: a whole row\n<Button>')).toEqual([
      '1 raw-control: this exemption covers nothing: delete it',
    ]);
    expect(linesIn('// raw-control:\n<button>')).toEqual([
      '1 raw-control: this exemption gives no reason',
    ]);
  });

  it('do not exist for a date or a heading', () => {
    expect(linesIn('// locale-blind-format: later\nat.toLocaleString()')).toEqual([
      '2 locale-blind-format: .toLocaleString()',
      '1 locale-blind-format: this rule has no exemptions: fix what it finds',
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

  it('walks the folders, skips tests and stories, and honours an exemption', () => {
    write({
      'src/pages/A.tsx': '// raw-control: virtualized grid\n<table>',
      'src/pages/B.tsx': '<select>\n\n<textarea>',
      'src/pages/A.test.tsx': '<button>',
      'src/pages/A.stories.tsx': '<button>',
      'src/index.css': '.heading-1 { }',
      'src/types.d.ts': 'fontSize: number',
      'e2e/x.ts': '<button>',
    });
    const { findings, exemptions } = findUiConformance({ root, dirs: ['src'] });
    expect(exemptions).toEqual({ 'raw-control': 1 });
    expect(findings.map((f) => `${f.file}:${f.line} ${f.rule}`)).toEqual([
      'src/index.css:1 shared-class-redefined',
      'src/pages/B.tsx:1 raw-control',
      'src/pages/B.tsx:3 raw-control',
    ]);
  });

  it('fails naming every finding, and passes when there is none', () => {
    write({ 'src/a.tsx': '<button>\n\n<select>', 'lib/b.tsx': '<Button>' });
    expect(() => assertUiConformance({ root, dirs: ['src'] })).toThrow(
      /src\/a\.tsx:1 raw-control: <button\n {2}src\/a\.tsx:3 raw-control: <select/,
    );
    expect(() => assertUiConformance({ root, dirs: ['lib'] })).not.toThrow();
  });

  it('prints how many exemptions there are, and adds them to the job summary', () => {
    write({
      'src/a.tsx': '// raw-control: a row\n<button>\n// raw-control: a node\n<button>',
      'src/b.ts': "// raw-colour: a wire\n'bg-blue-500'",
      'summary.md': '',
    });
    const summary = join(root, 'summary.md');
    vi.stubEnv('GITHUB_STEP_SUMMARY', summary);
    const stdout = vi.spyOn(process.stdout, 'write').mockReturnValue(true);
    assertUiConformance({ root, dirs: ['src'] });
    const line = 'UI conformance exemptions: raw-control 2, raw-colour 1\n';
    expect(stdout).toHaveBeenCalledWith(line);
    expect(readFileSync(summary, 'utf8')).toBe(line);
    stdout.mockRestore();
    vi.unstubAllEnvs();
  });
});
