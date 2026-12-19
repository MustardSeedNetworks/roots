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

  it('turns motion off in the page', async () => {
    await disableAnimations(fakePage().page);
    expect(document.head.querySelector('style')?.textContent).toContain('animation:none!important');
  });

  it('waits for <html> when the init script runs before it exists', async () => {
    const doc = document.implementation.createDocument(null, null);
    const original = globalThis.document;
    vi.stubGlobal('document', doc);
    try {
      await disableAnimations(fakePage().page);
      expect(doc.querySelector('style')).toBeNull();
      doc.append(doc.createElement('html'));
      await new Promise((resolve) => setTimeout(resolve));
      expect(doc.documentElement?.querySelector('style')?.textContent).toContain('transition:none');
    } finally {
      vi.stubGlobal('document', original);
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
