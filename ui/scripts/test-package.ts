import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const consumer = mkdtempSync(join(tmpdir(), 'roots-auth-consumer-'));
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
  assert('@mustardseednetworks/auth-ui' in result);
  const artifact = result['@mustardseednetworks/auth-ui'];
  assert(typeof artifact === 'object' && artifact !== null && 'filename' in artifact);
  assert(typeof artifact.filename === 'string');
  assert('files' in artifact && Array.isArray(artifact.files));
  const files = artifact.files.map((file: unknown) => {
    assert(typeof file === 'object' && file !== null && 'path' in file);
    assert(typeof file.path === 'string');
    return file.path;
  });
  assert.deepEqual(files.sort(), [
    'LICENSE',
    'README.md',
    'dist/HostStepCommand.d.ts',
    'dist/HostStepCommand.js',
    'dist/RestartProgress.d.ts',
    'dist/RestartProgress.js',
    ...['AccountSecurity', 'adapter', 'index'].flatMap((m) => [
      `dist/account/${m}.d.ts`,
      `dist/account/${m}.js`,
    ]),
    'dist/clientMessages.d.ts',
    'dist/clientMessages.js',
    'dist/errors.d.ts',
    'dist/errors.js',
    'dist/firstrun.d.ts',
    'dist/firstrun.js',
    'dist/hoststep.d.ts',
    'dist/hoststep.js',
    ...['ReadinessPanel', 'adapter', 'index'].flatMap((m) => [
      `dist/readiness-panel/${m}.d.ts`,
      `dist/readiness-panel/${m}.js`,
    ]),
    'dist/readiness.d.ts',
    'dist/readiness.js',
    ...['PasskeyRecovery', 'adapter', 'index'].flatMap((m) => [
      `dist/recovery/${m}.d.ts`,
      `dist/recovery/${m}.js`,
    ]),
    'dist/refresh.d.ts',
    'dist/refresh.js',
    'dist/restart.d.ts',
    'dist/restart.js',
    'dist/session.d.ts',
    'dist/session.js',
    ...[
      'AccountStep',
      'ReadinessStep',
      'SecureStep',
      'SetupWizard',
      'StepFrame',
      'UpdatesStep',
    ].flatMap((m) => [`dist/setup/${m}.d.ts`, `dist/setup/${m}.js`]),
    ...['adapter', 'index', 'useHeadingFocus', 'useLatest', 'useUnmountSignal'].flatMap((m) => [
      `dist/setup/${m}.d.ts`,
      `dist/setup/${m}.js`,
    ]),
    ...['AuthGate', 'FileRecovery', 'SignIn', 'adapter', 'index'].flatMap((m) => [
      `dist/signin/${m}.d.ts`,
      `dist/signin/${m}.js`,
    ]),
    'dist/stepup.d.ts',
    'dist/stepup.js',
    'dist/updateReason.d.ts',
    'dist/updateReason.js',
    'dist/webauthn.d.ts',
    'dist/webauthn.js',
    'package.json',
  ]);
  // The setup wizard's optional peers, as a product installs them: ui-shared
  // by its release asset URL, which npm 12 fetches only with allow-remote.
  const manifest: unknown = JSON.parse(readFileSync('package.json', 'utf8'));
  assert(typeof manifest === 'object' && manifest !== null && 'devDependencies' in manifest);
  const dev = manifest.devDependencies as Record<string, string>;
  writeFileSync(
    join(consumer, 'package.json'),
    JSON.stringify({
      private: true,
      type: 'module',
      dependencies: Object.fromEntries(
        ['@mustardseednetworks/ui-shared', 'lucide-react', 'react', 'react-dom'].map((name) => [
          name,
          dev[name],
        ]),
      ),
      devDependencies: { '@types/react': dev['@types/react'] },
    }),
  );
  writeFileSync(join(consumer, '.npmrc'), 'allow-remote=all\n');
  execFileSync(
    process.execPath,
    [
      npmCli,
      'install',
      '--ignore-scripts',
      '--package-lock=false',
      join(consumer, artifact.filename),
    ],
    {
      cwd: consumer,
      stdio: 'inherit',
    },
  );
  writeFileSync(
    join(consumer, 'consumer.ts'),
    `
import { type ApiError, toApiError } from '@mustardseednetworks/auth-ui/errors';
import { isSetupStatus, type SetupCompleteRequest } from '@mustardseednetworks/auth-ui/firstrun';
import { type HostStep, isHostStep } from '@mustardseednetworks/auth-ui/hoststep';
import { isReadinessReport, type ReadinessReport } from '@mustardseednetworks/auth-ui/readiness';
import { type ReadinessCapability, ReadinessPanel } from '@mustardseednetworks/auth-ui/readiness-panel';
import { createSessionRefresh, type SessionRefreshOptions } from '@mustardseednetworks/auth-ui/refresh';
import { createSession, type SessionOptions } from '@mustardseednetworks/auth-ui/session';
import { isStepUpRequired, type StepUpGrant } from '@mustardseednetworks/auth-ui/stepup';
import { type WaitForRestartOptions, waitForRestart } from '@mustardseednetworks/auth-ui/restart';
import { RestartProgress, type RestartProgressCopy } from '@mustardseednetworks/auth-ui/restart-progress';
import { type UpdateFailure, updateReason } from '@mustardseednetworks/auth-ui/update-reason';
import { createPasskeyCredential, getPasskeyCredential } from '@mustardseednetworks/auth-ui/webauthn';
import { type SetupAdapter, SetupWizard } from '@mustardseednetworks/auth-ui/setup';
import { type PasskeyRecoveryAdapter, PasskeyRecovery } from '@mustardseednetworks/auth-ui/recovery';
import { AuthGate, FileRecovery, type GateState, SignIn, type SignInAdapter } from '@mustardseednetworks/auth-ui/signin';
import { type AccountAdapter, AccountSecurity } from '@mustardseednetworks/auth-ui/account';
const signOut: AccountAdapter['signOut'] = () => Promise.resolve();
if (typeof AccountSecurity !== 'function' || typeof signOut !== 'function') throw new Error('Invalid account export');
type Result = Awaited<ReturnType<SignInAdapter['password']>>;
const result: Result = { status: 'totp-required', challenge: 'm' };
const gate: GateState = 'signed-out';
if (result.status !== 'totp-required' || gate !== 'signed-out') throw new Error('Invalid signin types');
if (typeof SignIn !== 'function' || typeof FileRecovery !== 'function' || typeof AuthGate !== 'function') {
  throw new Error('Invalid signin export');
}
const normalised: ApiError = toApiError(new TypeError('Failed to fetch'));
if (normalised.code !== 'network') throw new Error('Invalid errors export');
const step: HostStep = { file: '/x', command: 'sudo cat /x', shell: 'posix' };
if (!isHostStep(step)) throw new Error('Invalid hoststep export');
const claim: SetupCompleteRequest = { code: 'c', username: 'admin', password: 'p', updates: 'on' };
if (claim.code !== 'c' || !isSetupStatus({ needsSetup: false })) throw new Error('Invalid firstrun export');
const report: ReadinessReport = { ready: true, items: [] };
if (!isReadinessReport(report)) throw new Error('Invalid readiness export');
const capability: Pick<ReadinessCapability, 'load'> = { load: () => Promise.resolve(report) };
if (typeof ReadinessPanel !== 'function' || typeof capability.load !== 'function') throw new Error('Invalid readiness-panel export');
const grant: StepUpGrant = { token: 't', expiresAt: '2026-12-14T00:00:00Z' };
if (grant.token !== 't' || isStepUpRequired(normalised, 'X-Step-Up')) throw new Error('Invalid stepup export');
const refreshOptions: SessionRefreshOptions = { onSessionChanged: () => undefined };
if (typeof createSessionRefresh(refreshOptions) !== 'function') throw new Error('Invalid refresh export');
const sessionOptions: SessionOptions = { readToken: () => Promise.resolve('t'), onSessionOver: () => undefined };
if (typeof createSession(sessionOptions).send !== 'function') throw new Error('Invalid session export');
const failure: UpdateFailure = { texts: [{ code: 'package' }], detail: 'x' };
if (updateReason(failure, { name: 'W', command: 'w' })?.detail !== 'x') throw new Error('Invalid update-reason export');
const waitOptions: Pick<WaitForRestartOptions, 'since'> = { since: 'x' };
if (typeof waitForRestart !== 'function' || waitOptions.since !== 'x') throw new Error('Invalid restart export');
const restartCopy: Pick<RestartProgressCopy, 'keepWaiting'> = { keepWaiting: 'k' };
if (typeof RestartProgress !== 'function' || restartCopy.keepWaiting !== 'k') throw new Error('Invalid restart-progress export');
const onComplete: SetupAdapter['onComplete'] = (outcome) => {
  if (outcome !== 'signed-in' && outcome !== 'claimed') throw new Error('Invalid setup outcome');
};
if (typeof SetupWizard !== 'function' || typeof onComplete !== 'function') throw new Error('Invalid setup export');
const onSignIn: PasskeyRecoveryAdapter['onSignIn'] = () => undefined;
if (typeof PasskeyRecovery !== 'function' || typeof onSignIn !== 'function') throw new Error('Invalid recovery export');
if (typeof createPasskeyCredential !== 'function' || typeof getPasskeyCredential !== 'function') {
  throw new Error('Missing runtime exports');
}
`,
  );
  assert.deepEqual(
    readFileSync(join(consumer, 'node_modules/@mustardseednetworks/auth-ui/LICENSE')),
    readFileSync(new URL('../../LICENSE', import.meta.url)),
  );
  execFileSync(
    process.execPath,
    [
      resolve('node_modules/typescript/bin/tsc'),
      '--strict',
      '--module',
      'NodeNext',
      '--target',
      'ES2022',
      '--noEmit',
      'consumer.ts',
    ],
    { cwd: consumer, stdio: 'inherit' },
  );
  execFileSync(process.execPath, ['consumer.ts'], { cwd: consumer, stdio: 'inherit' });
  // Publication consumes this exact verified tarball, never a second pack.
  const artifactPath = process.env.AUTH_UI_ARTIFACT_PATH;
  if (artifactPath) copyFileSync(join(consumer, artifact.filename), artifactPath);
} finally {
  rmSync(consumer, { recursive: true, force: true });
}
