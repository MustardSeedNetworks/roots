/**
 * Neither interface package words anything itself: a product passes its labels
 * in, and the few messages no product can word sit in clientMessages.ts in
 * every language. The fleet's copy gate reads JSX text and known props; this
 * reads every string the parser sees, so a default value, a search keyword or
 * a message in a `.ts` file is found too.
 */
import { readdirSync, readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { type ParserPlugin, parse } from '@babel/parser';
import { describe, expect, it } from 'vitest';

interface Node {
  type: string;
  loc: { start: { line: number } };
  [key: string]: unknown;
}

const isNode = (value: unknown): value is Node =>
  typeof value === 'object' && value !== null && 'type' in value && 'loc' in value;

/** A capitalised word, or two lower-case words in a row: how text for a reader looks. */
const PROSE = /^[A-Z][a-z]+(?![\w-])|^[a-z]+ [a-z]+/;
const CLASS_NAMES =
  /(?:^|[\s:])(?:absolute|block|border|fixed|flex|grid|hidden|inline-flex|relative|sr-only|sticky|truncate)(?:[\s-]|$)|-(?:\d|\[|(?:xs|sm|base|lg|xl)\b)/;

/** Strings a person never reads: compared values, developer errors, imports and types. */
function isInternal(parent: Node | null): boolean {
  switch (parent?.type) {
    case 'BinaryExpression':
    case 'ExportAllDeclaration':
    case 'ExportNamedDeclaration':
    case 'ImportDeclaration':
    case 'TSLiteralType':
      return true;
    case 'JSXAttribute':
      return (
        isNode(parent.name) && /^(?:autoComplete|className|rel)$/.test(String(parent.name.name))
      );
    case 'NewExpression':
      return isNode(parent.callee) && /(?:Error|Exception)$/.test(String(parent.callee.name));
    case 'CallExpression':
      return (
        isNode(parent.callee) && (parent.callee.type === 'Super' || parent.callee.name === 'Symbol')
      );
    case 'AssignmentExpression':
      // `this.name = 'PageLoadError'`
      return (
        isNode(parent.left) && isNode(parent.left.property) && parent.left.property.name === 'name'
      );
    default:
      return false;
  }
}

function textOf(node: Node): string | undefined {
  if (node.type === 'JSXText' || node.type === 'StringLiteral') return String(node.value);
  if (node.type === 'TemplateElement') return (node.value as { raw: string }).raw;
  return undefined;
}

function hardCodedCopy(file: string, source: string): string[] {
  const plugins: ParserPlugin[] = file.endsWith('x') ? ['typescript', 'jsx'] : ['typescript'];
  const found: string[] = [];
  const walk = (node: Node, parent: Node | null): void => {
    const text = textOf(node)?.trim().replace(/\s+/g, ' ');
    if (text && PROSE.test(text) && !CLASS_NAMES.test(text) && !isInternal(parent)) {
      found.push(`${file}:${node.loc.start.line} ${text}`);
    }
    for (const value of Object.values(node)) {
      for (const child of Array.isArray(value) ? value : [value]) {
        if (isNode(child)) walk(child, node);
      }
    }
  };
  const { program } = parse(source, { sourceType: 'module', plugins });
  walk(program as unknown as Node, null);
  return found;
}

describe('hard-coded copy', () => {
  it.each([
    ['text', '<p>Try again</p>'],
    ['a prop', '<Icon aria-label="Close" />'],
    ['a default value', "function A({ label = 'Close' }) { return label; }"],
    ['a search keyword', '<Item value="open settings" />'],
    ['a constant', "const FALLBACK = 'The action failed.';"],
    ['a template', `\`The server answered \${status}\``],
  ])('is found in %s', (_, source) => {
    expect(hardCodedCopy('a.tsx', source)).toHaveLength(1);
  });

  it.each([
    ['class names', '<p className="flex items-center text-sm" />'],
    ['a compared key', "if (event.key === 'Escape') close();"],
    ['a developer error', "throw new Error('useToast must be used inside a ToastProvider');"],
    ['a label', '<p>{labels.retry}</p>'],
  ])('leaves %s alone', (_, source) => {
    expect(hardCodedCopy('a.tsx', source)).toEqual([]);
  });

  it.each(['src', 'shared/src'])('is absent from ui/%s', (dir) => {
    const root = resolve(import.meta.dirname, '..', dir);
    const found = readdirSync(root, { recursive: true, encoding: 'utf8' })
      // Product test helpers, never shipped to a page.
      .filter((file) => /\.tsx?$/.test(file) && !/^(?:test|e2e)[\\/]/.test(file))
      // Both languages side by side.
      .filter((file) => !['clientMessages.ts', 'updateReason.ts'].includes(file))
      .flatMap((file) => hardCodedCopy(file, readFileSync(join(root, file), 'utf8')));
    expect(found).toEqual([]);
  });
});
