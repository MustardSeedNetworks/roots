/**
 * Every component the package exports is in a picture (`pictures/`): a new one
 * without a scene fails here. That the scenes are all drawn is the picture
 * run's own check.
 */
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { type ESTree, parseAst } from 'vite';
import { expect, it } from 'vitest';

const ROOT = join(import.meta.dirname, '..');

/** Drawn by `DataTable` alone, which the pictures show with each of them. */
const PARTS = ['Pager', 'SkeletonRows', 'Spacer', 'TableHead', 'TableRow', 'Toolbar'];

function programs(folder: string): ESTree.Program[] {
  return readdirSync(join(ROOT, folder))
    .filter((file) => file.endsWith('.tsx'))
    .map((file) => parseAst(readFileSync(join(ROOT, folder, file), 'utf8'), { lang: 'tsx' }));
}

/** Exported functions and classes with a component's name. */
function componentsOf(program: ESTree.Program): string[] {
  return program.body.flatMap((node) => {
    if (node.type !== 'ExportNamedDeclaration' || !node.declaration) return [];
    const { declaration } = node;
    const names =
      declaration.type === 'VariableDeclaration'
        ? declaration.declarations.map(({ id }) => (id.type === 'Identifier' ? id.name : ''))
        : 'id' in declaration &&
            declaration.id &&
            'name' in declaration.id &&
            /^(Function|Class)Declaration$/.test(declaration.type)
          ? [declaration.id.name]
          : [];
    return names.filter((name) => /^[A-Z][a-zA-Z]*[a-z]/.test(name));
  });
}

function elementsOf(value: unknown): string[] {
  if (typeof value !== 'object' || value === null) return [];
  const own =
    'type' in value && value.type === 'JSXOpeningElement'
      ? [(value as ESTree.JSXOpeningElement).name].flatMap((name) =>
          name.type === 'JSXIdentifier' ? [name.name] : [],
        )
      : [];
  return [...own, ...Object.values(value).flatMap(elementsOf)];
}

const exported = programs('src').flatMap(componentsOf);
const drawn = new Set(programs('pictures/scenes').flatMap(elementsOf));

it('draws every exported component in a picture', () => {
  expect(exported.length).toBeGreaterThan(40);
  expect(exported.filter((name) => !drawn.has(name) && !PARTS.includes(name))).toEqual([]);
});

it('excuses only parts that exist and have no picture of their own', () => {
  expect(PARTS.filter((name) => !exported.includes(name) || drawn.has(name))).toEqual([]);
});

it('maps every shared colour, but for the log levels no component shows', () => {
  const css = readFileSync(join(ROOT, 'pictures/pictures.css'), 'utf8');
  const theme = readFileSync(join(ROOT, 'theme/msn-shared.css'), 'utf8');
  const colours = new Set(
    [...theme.matchAll(/^\s*(--color-(?!log-)[\w-]+):/gm)].map(([, name]) => name),
  );
  expect([...colours].filter((name) => !css.includes(`${name}: var(${name})`))).toEqual([]);
});
