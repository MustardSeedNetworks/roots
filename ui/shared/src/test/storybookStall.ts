/**
 * Ends a Storybook run that is stuck, and names the files it is stuck on.
 *
 * Vitest's browser mode waits without a limit for a test page to load
 * (vitest-dev/vitest#11243), so one stuck page holds a run until the CI job
 * times out, with nothing in the log saying why.
 *
 * The types are structural rather than imported from vitest/node: that module
 * pulls @vitest/browser's matcher typings into a jsdom test program, where they
 * replace jest-dom's.
 */
import { writeFileSync } from 'node:fs';

/** Set by `test/storybookRun` to the file that takes the paths to run again. */
export const RERUN_LIST_ENV = 'STORYBOOK_RERUN_LIST';

interface Exitable {
  exit(): Promise<void>;
}

interface Module {
  moduleId: string;
  relativeModuleId: string;
  ok(): boolean;
}

export interface StorybookStallReporter {
  onInit(vitest: Exitable): void;
  onTestRunStart(specifications: ReadonlyArray<{ moduleId: string }>): void;
  onTestModuleQueued(testModule: Module): void;
  onTestModuleCollected(): void;
  onTestModuleEnd(testModule: Module): void;
  onTestCaseReady(testCase: { fullName: string; module: Module }): void;
  onTestCaseResult(): void;
  onUserConsoleLog(): void;
  onTestRunEnd(): void;
}

/**
 * A reporter for the Storybook project in CI. It announces each story as it
 * starts, because the default reporter prints a file only once it has finished.
 * It fails a run that reports nothing for `stallMs`: any file, story or console
 * line counts as progress.
 */
export function storybookStallReporter({
  stallMs = 60_000,
}: {
  stallMs?: number;
} = {}): StorybookStallReporter {
  let vitest: Exitable | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let failed = false;
  const waiting = new Set<string>();
  const running = new Set<string>();

  function stalled() {
    const list = (files: Set<string>) => [...files].join(', ') || 'none';
    process.stderr.write(
      `stall watchdog: nothing was reported for ${stallMs / 1000} s\n` +
        `never started: ${list(waiting)}\n` +
        `started, not finished: ${list(running)}\n` +
        `active resources: ${process.getActiveResourcesInfo().join(', ')}\n`,
    );
    // Only a file whose page never ran any of our code may run again, and only
    // when that can still pass the run.
    const rerunList = process.env[RERUN_LIST_ENV];
    if (rerunList && waiting.size > 0 && running.size === 0 && !failed) {
      writeFileSync(rerunList, [...waiting].join('\n'));
    }
    process.exitCode = 1;
    void vitest?.exit();
  }

  function progress() {
    clearTimeout(timer);
    timer = setTimeout(stalled, stallMs);
  }

  return {
    onInit(ctx) {
      vitest = ctx;
    },
    onTestRunStart(specifications) {
      for (const { moduleId } of specifications) waiting.add(moduleId);
      progress();
    },
    // The page reports this before it imports the setup files or the story.
    onTestModuleQueued({ moduleId }) {
      waiting.delete(moduleId);
      running.add(moduleId);
      progress();
    },
    onTestModuleEnd(testModule) {
      waiting.delete(testModule.moduleId);
      running.delete(testModule.moduleId);
      failed ||= !testModule.ok();
      progress();
    },
    onTestCaseReady({ fullName, module }) {
      process.stdout.write(`started ${module.relativeModuleId} > ${fullName}\n`);
      progress();
    },
    onTestModuleCollected: progress,
    onTestCaseResult: progress,
    onUserConsoleLog: progress,
    onTestRunEnd() {
      clearTimeout(timer);
    },
  };
}
