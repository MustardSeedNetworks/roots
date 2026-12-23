import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { RERUN_LIST_ENV, storybookStallReporter } from '../src/test/storybookStall.js';

const file = (moduleId: string, ok = true) => ({
  moduleId,
  relativeModuleId: moduleId.slice(1),
  ok: () => ok,
});

describe('storybookStallReporter', () => {
  const vitest = { exit: vi.fn(() => Promise.resolve()) };
  let dir: string;
  let stderr: string;
  let stdout: string;
  const { exitCode } = process;

  beforeEach(() => {
    vi.useFakeTimers();
    dir = mkdtempSync(join(tmpdir(), 'stall-'));
    vi.stubEnv(RERUN_LIST_ENV, join(dir, 'rerun'));
    stderr = '';
    stdout = '';
    vi.spyOn(process.stderr, 'write').mockImplementation((text) => {
      stderr += String(text);
      return true;
    });
    vi.spyOn(process.stdout, 'write').mockImplementation((text) => {
      stdout += String(text);
      return true;
    });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllEnvs();
    vi.restoreAllMocks();
    vitest.exit.mockClear();
    process.exitCode = exitCode;
    rmSync(dir, { recursive: true });
  });

  function start(...files: string[]) {
    const reporter = storybookStallReporter();
    reporter.onInit(vitest);
    reporter.onTestRunStart(files.map((moduleId) => ({ moduleId })));
    return reporter;
  }

  const rerun = () =>
    existsSync(join(dir, 'rerun')) ? readFileSync(join(dir, 'rerun'), 'utf8').split('\n') : [];

  it('ends the run after a minute without a report, and lists a file that never started', () => {
    const reporter = start('/a', '/dns');
    reporter.onTestModuleQueued(file('/a'));
    reporter.onTestModuleEnd(file('/a'));

    vi.advanceTimersByTime(59_999);
    expect(vitest.exit).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(vitest.exit).toHaveBeenCalledOnce();
    expect(process.exitCode).toBe(1);
    expect(stderr).toContain('never started: /dns\nstarted, not finished: none\n');
    expect(rerun()).toEqual(['/dns']);
  });

  it('asks for no rerun when another file started and did not finish', () => {
    start('/a', '/dns').onTestModuleQueued(file('/a'));
    vi.advanceTimersByTime(60_000);
    expect(stderr).toContain('never started: /dns\nstarted, not finished: /a\n');
    expect(rerun()).toEqual([]);
  });

  it('asks for no rerun when another file failed', () => {
    const reporter = start('/a', '/dns');
    reporter.onTestModuleQueued(file('/a'));
    reporter.onTestModuleEnd(file('/a', false));
    vi.advanceTimersByTime(60_000);
    expect(vitest.exit).toHaveBeenCalledOnce();
    expect(rerun()).toEqual([]);
  });

  it('ends a run that does not finish after its last file, with nothing to rerun', () => {
    const reporter = start('/a');
    reporter.onTestModuleQueued(file('/a'));
    reporter.onTestModuleEnd(file('/a'));
    vi.advanceTimersByTime(60_000);
    expect(vitest.exit).toHaveBeenCalledOnce();
    expect(rerun()).toEqual([]);
  });

  it('announces each story, and leaves a slow run alone while it reports', () => {
    const reporter = start('/a');
    for (const report of [
      () => reporter.onTestModuleQueued(file('/a')),
      reporter.onUserConsoleLog,
      reporter.onTestModuleCollected,
      () => reporter.onTestCaseReady({ fullName: 'Default', module: file('/a') }),
      reporter.onTestCaseResult,
    ]) {
      vi.advanceTimersByTime(59_000);
      report();
    }
    reporter.onTestRunEnd();
    vi.advanceTimersByTime(120_000);
    expect(vitest.exit).not.toHaveBeenCalled();
    expect(stdout).toBe('started a > Default\n');
  });
});
