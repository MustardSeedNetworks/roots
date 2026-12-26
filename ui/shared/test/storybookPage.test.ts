import { describe, expect, it, vi } from 'vitest';
import { steadyPage } from '../src/test/storybookPage.js';

type Command = (context: unknown, size: { width: number; height: number }) => void;

function run(own: string[]) {
  const resize = vi.fn();
  const commands: { __vitest_viewport?: Command; click?: Command; [name: string]: Command } = {};
  const registerCommand = (name: string, command: Command) => {
    commands[name] = command;
  };
  const playwright = vi.fn((options: object) => ({
    name: 'playwright',
    options,
    providerFactory: (_project: object) => {
      for (const name of own) registerCommand(name, resize);
      return 'made';
    },
  }));
  const provider = steadyPage(playwright);
  const make = () => provider.providerFactory({ browser: { commands, registerCommand } });
  return { commands, make, playwright, provider, resize };
}

describe('steadyPage', () => {
  it('leaves the page at one size whatever a story asks for', () => {
    const { commands, make, playwright, provider, resize } = run(['__vitest_viewport', 'click']);
    expect(playwright).toHaveBeenCalledWith({
      contextOptions: { viewport: { width: 1440, height: 1100 } },
    });
    expect(provider.name).toBe('playwright');
    expect(make()).toBe('made');

    commands.__vitest_viewport?.({}, { width: 320, height: 568 });
    expect(resize).not.toHaveBeenCalled();
    expect(commands.click).toBe(resize);
  });

  it.each([
    [1441, 900],
    [1200, 1101],
  ])('refuses a story of %ix%i, which would not fit', (width, height) => {
    const { commands, make } = run(['__vitest_viewport']);
    make();
    expect(() => commands.__vitest_viewport?.({}, { width, height })).toThrow(
      `a story of ${width}x${height} does not fit the page of 1440x1100`,
    );
  });

  it('says so when Vitest has renamed its command', () => {
    expect(run(['resize']).make).toThrow('Vitest has no command __vitest_viewport any more');
  });
});
