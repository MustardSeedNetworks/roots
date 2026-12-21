import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import {
  copyFileSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const NAME = '@mustardseednetworks/topology-map';
const consumer = mkdtempSync(join(tmpdir(), 'roots-topology-consumer-'));
const npmCli = process.env.npm_execpath;
assert(npmCli, 'Run this check with npm run test:package');

try {
  mkdirSync('dist', { recursive: true });
  writeFileSync('dist/stale-build-output.js', '');
  const result: unknown = JSON.parse(
    execFileSync(process.execPath, [npmCli, 'pack', '--json', '--pack-destination', consumer], {
      encoding: 'utf8',
    }),
  );
  assert(typeof result === 'object' && result !== null);
  assert(NAME in result);
  const artifact = result[NAME];
  assert(typeof artifact === 'object' && artifact !== null && 'filename' in artifact);
  assert(typeof artifact.filename === 'string');
  assert('files' in artifact && Array.isArray(artifact.files));
  const files = artifact.files.map((file: unknown) => {
    assert(typeof file === 'object' && file !== null && 'path' in file);
    assert(typeof file.path === 'string');
    return file.path;
  });
  const modules = [
    'DeviceNode',
    'GroupNode',
    'NodeName',
    'buildLayout',
    'canvasNodes',
    'chains',
    'graph',
    'group',
    'icons',
    'index',
    'labelPlacement',
    'layout',
    'layoutMessages',
    'model',
    'names',
    'react',
    'tierBands',
    'tiers',
    'types',
    'vocabulary',
  ];
  assert.deepEqual(
    files.sort(),
    [
      'LICENSE',
      'NOTICE.md',
      'README.md',
      'package.json',
      ...modules.flatMap((m) => [`dist/${m}.d.ts`, `dist/${m}.js`]),
    ].sort(),
  );
  const manifest: unknown = JSON.parse(readFileSync('package.json', 'utf8'));
  assert(typeof manifest === 'object' && manifest !== null && 'devDependencies' in manifest);
  const dev = manifest.devDependencies as Record<string, string>;
  writeFileSync(
    join(consumer, 'package.json'),
    JSON.stringify({
      private: true,
      type: 'module',
      dependencies: {
        react: dev.react,
        'react-dom': dev['react-dom'],
        '@xyflow/react': dev['@xyflow/react'],
      },
      devDependencies: { '@types/react': dev['@types/react'] },
    }),
  );
  execFileSync(
    process.execPath,
    [
      npmCli,
      'install',
      '--ignore-scripts',
      '--package-lock=false',
      join(consumer, artifact.filename),
    ],
    { cwd: consumer, stdio: 'inherit' },
  );
  writeFileSync(
    join(consumer, 'consumer.ts'),
    `
import {
  buildLayout,
  filterGraph,
  groupId,
  type LayoutRequest,
  mergeLinks,
  normalizeDeviceType,
  type TopologyLink,
  type TopologyNode,
} from '@mustardseednetworks/topology-map';
import {
  DeviceSymbolNode,
  GroupSymbolNode,
  getTopologyDeviceIcon,
  useTierBands,
} from '@mustardseednetworks/topology-map/react';
const nodes: TopologyNode[] = [
  { name: 'core', type: 'router', ips: [], protocols: [] },
  { name: 'ap-1', type: 'access_point', ips: [], protocols: [] },
];
const links: TopologyLink[] = mergeLinks([], [{ protocol: 'LLDP', localDevice: 'core', remoteDevice: 'ap-1' }]);
const shown = filterGraph(nodes, links, { hidden: new Set(), types: new Set(), search: '', site: null });
const request: LayoutRequest = {
  id: 1,
  nodes: shown.nodes,
  links: shown.links,
  mode: 'hierarchical',
  expanded: new Set([groupId('core')]),
};
const layout = buildLayout(request.nodes, request.links, request.mode, request.expanded);
if (layout.nodes.length !== 2 || layout.edges.length !== 1) throw new Error('Invalid layout export');
if (normalizeDeviceType('ap') !== 'access-point') throw new Error('Invalid vocabulary export');
if (
  typeof DeviceSymbolNode !== 'object' ||
  typeof GroupSymbolNode !== 'object' ||
  typeof getTopologyDeviceIcon('router') !== 'function'
) {
  throw new Error('Invalid react export');
}
if (typeof useTierBands !== 'function') throw new Error('Missing hook export');
`,
  );
  assert.deepEqual(
    readFileSync(join(consumer, `node_modules/${NAME}/LICENSE`)),
    readFileSync(new URL('../../../LICENSE', import.meta.url)),
  );
  // A product never compiles node_modules, so every React module must ship
  // already compiled or it renders without the memoisation the compiler adds.
  const installed = join(consumer, `node_modules/${NAME}/dist`);
  const uncompiled = readdirSync(installed).filter((file) => {
    if (!file.endsWith('.js')) return false;
    const code = readFileSync(join(installed, file), 'utf8');
    return /from "react(?:\/jsx-runtime)?"/.test(code) && !code.includes('react/compiler-runtime');
  });
  assert.deepEqual(uncompiled, []);
  execFileSync(
    process.execPath,
    [
      resolve('node_modules/typescript/bin/tsc'),
      '--strict',
      '--module',
      'NodeNext',
      '--target',
      'ES2022',
      '--lib',
      'ES2022,DOM',
      '--skipLibCheck',
      '--noEmit',
      'consumer.ts',
    ],
    { cwd: consumer, stdio: 'inherit' },
  );
  execFileSync(process.execPath, ['consumer.ts'], { cwd: consumer, stdio: 'inherit' });
  // Publication consumes this exact verified tarball, never a second pack.
  const artifactPath = process.env.TOPOLOGY_MAP_ARTIFACT_PATH;
  if (artifactPath) copyFileSync(join(consumer, artifact.filename), artifactPath);
} finally {
  rmSync(consumer, { recursive: true, force: true });
}
