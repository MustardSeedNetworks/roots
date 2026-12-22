/** Sign-in plumbing every product's Playwright suite repeats. */
import type { APIRequestContext, Page } from '@playwright/test';

/** Where global setup writes the signed-in session the suite reuses. */
export const AUTH_STORAGE_STATE = 'playwright/.auth/user.json';

/**
 * Turns off transitions, animations and smooth scrolling before any page
 * script runs, so a screenshot or a click never lands mid-motion. The sheet is
 * adopted, not a <style> element, which the products' CSP refuses.
 */
export async function disableAnimations(page: Page): Promise<void> {
  await page.addInitScript(() => {
    const sheet = new CSSStyleSheet();
    sheet.replaceSync(
      '*,*::before,*::after{transition:none!important;animation:none!important;scroll-behavior:auto!important}',
    );
    document.adoptedStyleSheets.push(sheet);
  });
}

/** Answers the setup-status probe with "set up", so the first-run wizard stays away. */
export async function skipSetupWizard(page: Page): Promise<void> {
  await page.route('**/api/v1/setup/status', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ needsSetup: false }),
    }),
  );
}

/** Signs in through the API, leaving the session cookie on `request`'s context. */
export async function loginViaApi(
  request: APIRequestContext,
  credentials: { username: string; password: string },
): Promise<void> {
  const response = await request.post('/api/v1/auth/login', { data: credentials });
  if (!response.ok()) {
    const body = await response.text();
    throw new Error(
      `sign-in: /api/v1/auth/login returned ${response.status()}: ${body.slice(0, 200)}`,
    );
  }
}
