// @vitest-environment node
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import {
  classesDefined,
  classesIn,
  describeClassNames,
  undefinedClasses,
} from '../src/test/classNames.js';

const root = join(import.meta.dirname, 'fixtures', 'class-names');
const names = (code: string) => classesIn(code).map(({ name }) => name);

describe('classesIn', () => {
  it.each([
    ['a plain attribute', '<p className="a b" />', ['a', 'b']],
    ['another component’s class prop', '<P panelClassName="a" title="b" />', ['a']],
    [
      'both sides of a choice, not its condition',
      "<p className={x === 'no' ? 'a' : 'b'} />",
      ['a', 'b'],
    ],
    ['a fallback', "<p className={x ?? 'a'} />", ['a']],
    ['cn and cx, not other calls', "f(cn('a', x && 'b'), cx(['c']), t('no'))", ['a', 'b', 'c']],
    [
      'a joined list',
      "<p className={['a', x ? 'b' : ''].filter(Boolean).join(' ')} />",
      ['a', 'b'],
    ],
    [
      'the whole words of a template',
      `<p className={\`a b-\${x} \${y}-c \${z ? 'd' : ''} e\`} />`,
      ['a', 'e', 'd'],
    ],
    ['a constant of the file', "const box = 'a' as const; <p className={box} />", ['a']],
    ['one entry of a table', "const t = { x: 'a', 'y': 'b' }; <p className={t.x} />", ['a']],
    [
      'every entry of a table by key',
      "const t = { x: 'a', y: { z: 'b' } }; <p className={t[k]} />",
      ['a'],
    ],
    [
      'a table inside a table',
      "const t = { y: { z: 'b' } } satisfies T; <p className={t.y!.z} />",
      ['b'],
    ],
    ['nothing it cannot see', '<p className={props.className} id="no" {...rest} />', []],
    [
      'a constant used twice, once',
      "const box = 'a'; <p className={box}><b className={box} /></p>",
      ['a'],
    ],
    [
      'the entries a table spells out, not those it spreads',
      "const t = { ...base, x: 'a' }; <><p className={t.x} /><p className={t[k]} /></>",
      ['a'],
    ],
    ['no member of a list', "const l = ['a', 'b']; <p className={l[0]} />", []],
    ['no number', '<p className={cn(0, x && 1)} />', []],
    ['a constant that names itself', 'const a = a; <p className={a} />', []],
  ])('reads %s', (_, code, expected) => {
    expect(names(code)).toEqual(expected);
  });

  it('gives the line of each use', () => {
    expect(classesIn("const a = 1;\n<p\n  className='x' />")).toEqual([{ name: 'x', line: 3 }]);
  });
});

it('classesDefined undoes the escapes of a selector', () => {
  expect([...classesDefined('.a.b:hover,.w-1\\/2>.\\32 xl\\:p-0\\.5{margin:.5rem}')]).toEqual([
    'a',
    'b',
    'w-1/2',
    '2xl:p-0.5',
  ]);
});

it('undefinedClasses names the file, the line and the class, and leaves stories and tests out', async () => {
  expect(await undefinedClasses({ root })).toEqual([
    'src/Notice.tsx:2 mb-default',
    'src/Notice.tsx:2 found-by-script',
  ]);
});

describeClassNames({ root, unstyled: ['mb-default', 'found-by-script'] });
