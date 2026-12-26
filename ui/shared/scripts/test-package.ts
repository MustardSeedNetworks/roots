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

const NAME = '@mustardseednetworks/ui-shared';
const consumer = mkdtempSync(join(tmpdir(), 'roots-ui-shared-consumer-'));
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
    'ActionError',
    'Alert',
    'AppNav',
    'AppRail',
    'AppSwitcher',
    'Breadcrumbs',
    'Button',
    'Card',
    'CategoryChip',
    'Checkbox',
    'CollapsibleSection',
    'CommandPalette',
    'ConfirmDialog',
    'CopyButton',
    'DataTable',
    'DataTableHead',
    'DataTableModel',
    'DataTableParts',
    'DataTableRow',
    'DataTableSort',
    'DataTableStyles',
    'DataTableTypes',
    'EmptyState',
    'ErrorBoundary',
    'FormField',
    'FormSection',
    'HelpIcon',
    'HostCommand',
    'Input',
    'InputModal',
    'MobileNav',
    'Modal',
    'NotFound',
    'PageHeader',
    'PageLoader',
    'RadioGroup',
    'RailFooter',
    'RailProductSlot',
    'RightDrawer',
    'SearchInput',
    'SegmentedControl',
    'Select',
    'SettingsTabs',
    'Skeleton',
    'SkipLink',
    'Spinner',
    'StatusPill',
    'StatusRollup',
    'Textarea',
    'Toast',
    'Toggle',
    'Tooltip',
    'TrustCertificate',
    'UndoneUpdateNotice',
    'accessibleName',
    'cx',
    'documentTitle',
    'lazyPage',
    'eventStream',
    'productIcons',
    'railVersion',
    'storage',
    'themeStore',
    'toastContext',
    'touchTarget',
    'useActionError',
    'useBuildVersion',
    'useConnectionStatus',
    'useDialog',
    'useEventStream',
    'useLocale',
    'useScrollable',
    'useTableLabels',
    'useVirtualWindow',
    'e2e/a11y',
    'e2e/auth',
    'e2e/controlScale',
    'e2e/density',
    'e2e/languageLayout',
    'e2e/phoneWidth',
    'e2e/screenshots',
    'test/DataTableTestUtils',
    'test/a11y',
    'test/browserStubs',
    'test/classNames',
    'test/i18nMissingKeyGate',
    'test/i18nParity',
    'test/palette',
    'test/processGuard',
    'test/renderSettled',
    'test/renderWithToasts',
    'test/storybookRun',
    'test/storybookStall',
    'test/tooltipTestUtils',
    'test/uiConformance',
  ];
  assert.deepEqual(
    files.sort((a: string, b: string) => a.localeCompare(b)),
    [
      'LICENSE',
      'README.md',
      'package.json',
      'theme/msn-scale.css',
      'theme/msn-shared.css',
      ...modules.flatMap((m) => [`dist/${m}.d.ts`, `dist/${m}.js`]),
    ].sort((a, b) => a.localeCompare(b)),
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
        'lucide-react': dev['lucide-react'],
      },
      devDependencies: { '@types/node': dev['@types/node'], '@types/react': dev['@types/react'] },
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
import { Button } from '@mustardseednetworks/ui-shared/Button';
import { DataTable } from '@mustardseednetworks/ui-shared/DataTable';
import type { DataTableColumn } from '@mustardseednetworks/ui-shared/DataTableTypes';
import { PageHeader } from '@mustardseednetworks/ui-shared/PageHeader';
import { cx } from '@mustardseednetworks/ui-shared/cx';
import { AUTH_STORAGE_STATE } from '@mustardseednetworks/ui-shared/e2e/auth';
import { findHorizontalOverflow } from '@mustardseednetworks/ui-shared/e2e/density';
import { runPhoneWidthSetup } from '@mustardseednetworks/ui-shared/e2e/phoneWidth';
import { findOffScaleControls } from '@mustardseednetworks/ui-shared/e2e/controlScale';
import { sharedClasses } from '@mustardseednetworks/ui-shared/test/uiConformance';
import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';
type Row = { id: string };
const columns: DataTableColumn<Row>[] = [];
if (typeof Button !== 'function' || typeof DataTable !== 'function' || typeof PageHeader !== 'function') {
  throw new Error('Invalid component export');
}
if (cx('a', false, 'b') !== 'a b' || columns.length !== 0) throw new Error('Invalid cx export');
// The e2e helpers import Playwright for types only, so they load without it.
if (typeof findHorizontalOverflow !== 'function' || typeof runPhoneWidthSetup !== 'function' || typeof findOffScaleControls !== 'function' || !AUTH_STORAGE_STATE) {
  throw new Error('Invalid e2e export');
}
const theme = readFileSync(createRequire(import.meta.url).resolve('@mustardseednetworks/ui-shared/theme.css'), 'utf8');
if (!theme.includes('--color-surface-base')) throw new Error('Invalid theme export');
const scale = readFileSync(createRequire(import.meta.url).resolve('@mustardseednetworks/ui-shared/scale.css'), 'utf8');
if (!scale.includes('.heading-1')) throw new Error('Invalid scale export');
// The checker finds the shipped stylesheets from dist/test, not from the source tree.
if (!sharedClasses().has('heading-1') || !sharedClasses().has('panel')) throw new Error('Invalid uiConformance theme path');
`,
  );
  assert.deepEqual(
    readFileSync(join(consumer, `node_modules/${NAME}/LICENSE`)),
    readFileSync(new URL('../../../LICENSE', import.meta.url)),
  );
  // A product never compiles node_modules, so every React module must ship
  // already compiled or it loses the memoisation the in-tree copies had.
  const installed = join(consumer, `node_modules/${NAME}/dist`);
  const shipped = readdirSync(installed);
  assert.deepEqual(
    shipped.filter((file) => file.endsWith('.jsx')),
    [],
  );
  const uncompiled = shipped.filter((file) => {
    if (!file.endsWith('.js')) return false;
    const code = readFileSync(join(installed, file), 'utf8');
    return /from "react(?:\/jsx-runtime)?"/.test(code) && !code.includes('react/compiler-runtime');
  });
  // ErrorBoundary's class is left alone by design, but its fallback component
  // compiles, so the file ships compiled too.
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
      '--types',
      'node',
      '--skipLibCheck',
      '--noEmit',
      'consumer.ts',
    ],
    { cwd: consumer, stdio: 'inherit' },
  );
  execFileSync(process.execPath, ['consumer.ts'], { cwd: consumer, stdio: 'inherit' });
  // Publication consumes this exact verified tarball, never a second pack.
  const artifactPath = process.env.UI_SHARED_ARTIFACT_PATH;
  if (artifactPath) copyFileSync(join(consumer, artifact.filename), artifactPath);
} finally {
  rmSync(consumer, { recursive: true, force: true });
}
