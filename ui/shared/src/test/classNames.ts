/**
 * The class-name gate every product runs: a class used in the source that the
 * product's CSS does not define styles nothing, and nothing else says so
 * (four notices once shipped with `mb-default` and no space below them).
 *
 * It reads `className` (and `fooClassName`) attributes and the arguments of
 * `cn()` and `cx()`, following a constant declared in the same file. A class
 * put together from parts (`bg-${tone}`) or imported from another module is not
 * read. The CSS comes from Vite with the product's own PostCSS setup, so the
 * gate needs no build. Run it in Vitest's node environment.
 */
import { readdirSync, readFileSync } from 'node:fs';
import { join, relative, sep } from 'node:path';
import { type ESTree, parseAst, preprocessCSS, resolveConfig } from 'vite';
import { describe, expect, it } from 'vitest';

export interface ClassNamesOptions {
  /** The UI's root, where its PostCSS config is. */
  root: string;
  /** The stylesheet the app loads, from the root. */
  css?: string;
  /** The folder whose components are read, from the root. */
  source?: string;
  /** Classes that are there for a script or a test to find, not to style. Keep it to a handful. */
  unstyled?: readonly string[];
}

export interface ClassUse {
  name: string;
  line: number;
}

type Node = ESTree.Node;

const attribute = /^(class|\w*[cC]lassName)$/;
const composers = new Set(['cn', 'cx']);
/** Tailwind's own markers for `group-hover:` and `peer-checked:`; they have no rule. */
const marker = /^(group|peer)(\/|$)/;
const skipped = /\.(test|spec|stories)\.tsx?$/;

function isNode(value: unknown): value is Node {
  return typeof value === 'object' && value !== null && 'type' in value;
}

function visit(node: Node, enter: (node: Node) => void): void {
  enter(node);
  for (const value of Object.values(node)) {
    for (const child of Array.isArray(value) ? value : [value]) {
      if (isNode(child)) visit(child, enter);
    }
  }
}

function property(object: ESTree.ObjectExpression, name: string): Node[] {
  return object.properties.flatMap((entry) =>
    entry.type === 'Property' &&
    ((entry.key.type === 'Identifier' && entry.key.name === name) ||
      (entry.key.type === 'Literal' && entry.key.value === name))
      ? [entry.value]
      : [],
  );
}

/** Every class a component's source names outright, with its line. */
export function classesIn(code: string, lang: 'ts' | 'tsx' = 'tsx'): ClassUse[] {
  const program = parseAst(code, { lang });
  const constants = new Map<string, Node[]>();
  visit(program, (node) => {
    if (node.type === 'VariableDeclarator' && node.id.type === 'Identifier' && node.init) {
      constants.set(node.id.name, [...(constants.get(node.id.name) ?? []), node.init]);
    }
  });

  const uses = new Map<string, ClassUse>();
  const read = new Set<Node>();
  const add = (text: string, at: number) => {
    for (const name of text.split(/\s+/)) {
      if (name === '') continue;
      const line = code.slice(0, at).split('\n').length;
      uses.set(`${line}:${name}`, { name, line });
    }
  };

  /** What an expression can stand for: objects and arrays a member is taken from. */
  const sources = (node: Node, via: readonly string[] = []): Node[] => {
    const from = (next: Node) => sources(next, via);
    switch (node.type) {
      case 'Identifier':
        return via.includes(node.name)
          ? []
          : (constants.get(node.name) ?? []).flatMap((init) => sources(init, [...via, node.name]));
      case 'TSAsExpression':
      case 'TSSatisfiesExpression':
      case 'TSNonNullExpression':
      case 'ChainExpression':
      case 'ParenthesizedExpression':
        return from(node.expression);
      case 'MemberExpression':
        return from(node.object).flatMap((object) => {
          if (object.type !== 'ObjectExpression') return [];
          if (!node.computed && node.property.type === 'Identifier') {
            return property(object, node.property.name).flatMap(from);
          }
          return object.properties.flatMap((entry) =>
            entry.type === 'Property' ? from(entry.value) : [],
          );
        });
      default:
        return [node];
    }
  };

  const collect = (node: Node): void => {
    for (const source of sources(node)) {
      if (read.has(source)) continue;
      read.add(source);
      switch (source.type) {
        case 'Literal':
          if (typeof source.value === 'string') add(source.value, source.start);
          break;
        case 'TemplateLiteral':
          source.quasis.forEach((quasi, index) => {
            // A word that touches a hole is only part of a class.
            let text = quasi.value.raw;
            if (index > 0) text = text.replace(/^\S+/, '');
            if (!quasi.tail) text = text.replace(/\S+$/, '');
            add(text, quasi.start);
          });
          source.expressions.forEach(collect);
          break;
        case 'ConditionalExpression':
          collect(source.consequent);
          collect(source.alternate);
          break;
        case 'LogicalExpression':
          if (source.operator !== '&&') collect(source.left);
          collect(source.right);
          break;
        case 'ArrayExpression':
          for (const element of source.elements) if (element) collect(element);
          break;
        case 'JSXExpressionContainer':
          collect(source.expression);
          break;
        case 'CallExpression':
          // [a, b].filter(Boolean).join(' ')
          if (source.callee.type === 'MemberExpression') collect(source.callee.object);
          break;
        default:
          break;
      }
    }
  };

  visit(program, (node) => {
    if (
      node.type === 'JSXAttribute' &&
      node.name.type === 'JSXIdentifier' &&
      attribute.test(node.name.name) &&
      node.value
    ) {
      collect(node.value);
    }
    if (
      node.type === 'CallExpression' &&
      node.callee.type === 'Identifier' &&
      composers.has(node.callee.name)
    ) {
      node.arguments.forEach(collect);
    }
  });
  return [...uses.values()];
}

/** Every class a stylesheet has a rule for, with its escapes undone. */
export function classesDefined(css: string): Set<string> {
  const names = new Set<string>();
  for (const [, name = ''] of css.matchAll(
    /\.(?!\d)((?:\\[0-9a-f]{1,6} ?|\\.|[\w-]|[^\0-\x7f])+)/gi,
  )) {
    names.add(
      name.replace(/\\(?:([0-9a-f]{1,6}) ?|(.))/gi, (_, hex?: string, char?: string) =>
        hex ? String.fromCodePoint(Number.parseInt(hex, 16)) : (char ?? ''),
      ),
    );
  }
  return names;
}

/** `file:line class` for each class the source uses and the CSS does not define. */
export async function undefinedClasses({
  root,
  css = 'src/index.css',
  source = 'src',
  unstyled = [],
}: ClassNamesOptions): Promise<string[]> {
  const config = await resolveConfig({ root, configFile: false, logLevel: 'error' }, 'build');
  const file = join(root, css);
  const defined = classesDefined(
    (await preprocessCSS(readFileSync(file, 'utf8'), file, config)).code,
  );
  const files = readdirSync(join(root, source), { recursive: true, encoding: 'utf8' })
    .filter((name) => /\.tsx?$/.test(name) && !skipped.test(name))
    .map((name) => join(root, source, name))
    .sort();
  return files.flatMap((path) => {
    const shown = relative(root, path).replaceAll(sep, '/');
    return classesIn(readFileSync(path, 'utf8'), path.endsWith('x') ? 'tsx' : 'ts')
      .filter(({ name }) => !defined.has(name) && !marker.test(name) && !unstyled.includes(name))
      .map(({ name, line }) => `${shown}:${line} ${name}`);
  });
}

export function describeClassNames(options: ClassNamesOptions): void {
  describe('class names', () => {
    it('the CSS defines every class the source uses', async () => {
      expect(await undefinedClasses(options)).toEqual([]);
    }, 60_000);
  });
}
