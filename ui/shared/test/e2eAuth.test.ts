import type { APIRequestContext, Route } from '@playwright/test';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  AUTH_STORAGE_STATE,
  disableAnimations,
  loginViaApi,
  skipSetupWizard,
} from '../src/e2e/auth.js';
import { fakePage } from './e2eFakes.js';

afterEach(() => {
  document.head.innerHTML = '';
});

describe('e2e auth helpers', () => {
  it('names the shared storage state path', () => {
    expect(AUTH_STORAGE_STATE).toBe('playwright/.auth/user.json');
  });

  // jsdom has no constructable stylesheets.
  it('turns motion off with an adopted sheet, which no CSP refuses', async () => {
    const replaceSync = vi.fn();
    class Sheet {
      replaceSync = replaceSync;
    }
    vi.stubGlobal('CSSStyleSheet', Sheet);
    const adopted: unknown[] = [];
    Object.defineProperty(document, 'adoptedStyleSheets', { value: adopted, configurable: true });
    try {
      await disableAnimations(fakePage().page);
      expect(adopted).toEqual([expect.any(Sheet)]);
      expect(replaceSync).toHaveBeenCalledWith(expect.stringContaining('animation:none!important'));
      expect(document.querySelector('style')).toBeNull();
    } finally {
      Reflect.deleteProperty(document, 'adoptedStyleSheets');
      vi.unstubAllGlobals();
    }
  });

  it('answers the setup-status probe as already set up', async () => {
    const { page, routes } = fakePage();
    await skipSetupWizard(page);
    const fulfill = vi.fn();
    await routes.get('**/api/v1/setup/status')?.({ fulfill } as unknown as Route);
    expect(fulfill).toHaveBeenCalledWith({
      status: 200,
      contentType: 'application/json',
      body: '{"needsSetup":false}',
    });
  });

  it('signs in through the API and reports a refusal', async () => {
    const post = vi.fn().mockResolvedValueOnce({ ok: () => true });
    const request = { post } as unknown as APIRequestContext;
    const credentials = { username: 'admin', password: 'pw' };
    await loginViaApi(request, credentials);
    expect(post).toHaveBeenCalledWith('/api/v1/auth/login', { data: credentials });
    post.mockResolvedValueOnce({
      ok: () => false,
      status: () => 401,
      text: () => Promise.resolve('bad credentials'),
    });
    await expect(loginViaApi(request, credentials)).rejects.toThrow(
      'sign-in: /api/v1/auth/login returned 401: bad credentials',
    );
  });
});
