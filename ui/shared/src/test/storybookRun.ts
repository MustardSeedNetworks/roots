/**
 * Runs Vitest with the given arguments, from the folder that holds its config:
 *
 *   node node_modules/@mustardseednetworks/ui-shared/dist/test/storybookRun.js \
 *     run --config vitest.storybook.config.ts --project=storybook
 *
 * WORKAROUND for vitest-dev/vitest#11243: Vitest can wait forever for a test
 * page to load. When `storybookStallReporter` lists files whose page never ran
 * any of our code, those files run once more, without a list, so a second stall
 * fails. Each rerun is reported in the job summary. Remove this module once
 * Vitest bounds the wait.
 */
import { spawnSync } from 'node:child_process';
import { appendFileSync, existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, relative, sep } from 'node:path';
import { RERUN_LIST_ENV } from './storybookStall.js';

const VITEST = 'node_modules/vitest/vitest.mjs';

/** Runs Vitest and returns its exit code. */
export function runStorybook(args: readonly string[], vitest = VITEST): number {
  const dir = mkdtempSync(join(tmpdir(), 'storybook-rerun-'));
  const rerunList = join(dir, 'files');
  const run = (extra: readonly string[], env: Record<string, string>) =>
    spawnSync(process.execPath, ['--disable-warning=DEP0205', vitest, ...args, ...extra], {
      stdio: 'inherit',
      env: { ...process.env, ...env },
    }).status ?? 1;

  try {
    const status = run([], { [RERUN_LIST_ENV]: rerunList });
    if (status === 0 || !existsSync(rerunList)) return status;

    const files = readFileSync(rerunList, 'utf8')
      .split('\n')
      // Forward slashes on Windows too, as Vitest names its files.
      .map((file) => relative(process.cwd(), file).replaceAll(sep, '/'));
    const note = `Storybook stall: rerunning once, because the test page never loaded (vitest-dev/vitest#11243): ${files.join(' ')}\n`;
    process.stdout.write(`::warning title=Storybook stall::${note}`);
    const summary = process.env.GITHUB_STEP_SUMMARY;
    if (summary) appendFileSync(summary, note);
    return run(files, { [RERUN_LIST_ENV]: '' });
  } finally {
    rmSync(dir, { recursive: true });
  }
}

if (import.meta.main) process.exitCode = runStorybook(process.argv.slice(2));
