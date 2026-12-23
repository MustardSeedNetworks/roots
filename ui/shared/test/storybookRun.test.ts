import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { runStorybook } from '../src/test/storybookRun.js';

/** Stands in for Vitest: records its arguments, then runs the test's own lines. */
const FAKE = `
import { appendFileSync, readFileSync, writeFileSync } from 'node:fs';
const { CALLS, STORYBOOK_RERUN_LIST: list } = process.env;
appendFileSync(CALLS, JSON.stringify(process.argv.slice(2)) + '\\n');
const first = readFileSync(CALLS, 'utf8').trim().split('\\n').length === 1;
`;

describe('runStorybook', () => {
  let dir: string;
  let stdout: string;

  beforeEach(() => {
    dir = mkdtempSync(join(tmpdir(), 'run-'));
    writeFileSync(join(dir, 'summary'), '');
    vi.stubEnv('CALLS', join(dir, 'calls'));
    vi.stubEnv('GITHUB_STEP_SUMMARY', join(dir, 'summary'));
    stdout = '';
    vi.spyOn(process.stdout, 'write').mockImplementation((text) => {
      stdout += String(text);
      return true;
    });
  });

  afterEach(() => {
    vi.unstubAllEnvs();
    vi.restoreAllMocks();
    rmSync(dir, { recursive: true });
  });

  function run(body: string) {
    const vitest = join(dir, 'vitest.mjs');
    writeFileSync(vitest, FAKE + body);
    const status = runStorybook(['run', '--project=storybook'], vitest);
    const calls = readFileSync(join(dir, 'calls'), 'utf8').trim().split('\n');
    return {
      status,
      calls: calls.map((line) => JSON.parse(line) as string[]),
      summary: readFileSync(join(dir, 'summary'), 'utf8'),
    };
  }

  const stall = `writeFileSync(list, process.cwd() + '/src/Dns.stories.tsx'); process.exit(1);`;

  it('reruns only the listed file, once, and reports it', () => {
    const { status, calls, summary } = run(`if (first) { ${stall} }`);
    expect(status).toBe(0);
    expect(calls).toEqual([
      ['run', '--project=storybook'],
      ['run', '--project=storybook', 'src/Dns.stories.tsx'],
    ]);
    expect(summary).toMatch(/^Storybook stall: .*vitest#11243.*: src\/Dns\.stories\.tsx\n$/);
    expect(stdout).toBe(`::warning title=Storybook stall::${summary}`);
  });

  it('fails when the rerun fails, which gets no list to write', () => {
    const { status, calls } = run(`if (first) { ${stall} } process.exit(list === '' ? 3 : 4);`);
    expect(status).toBe(3);
    expect(calls).toHaveLength(2);
  });

  it('does not rerun a failed run that listed nothing', () => {
    const { status, calls, summary } = run('process.exit(1);');
    expect([status, calls.length, summary]).toEqual([1, 1, '']);
  });

  it('works outside GitHub Actions, and fails a run that was killed', () => {
    vi.stubEnv('GITHUB_STEP_SUMMARY', '');
    const { status, summary } = run(
      `if (first) { ${stall} } process.kill(process.pid, 'SIGKILL');`,
    );
    expect([status, summary]).toEqual([1, '']);
  });
});
