/**
 * The body of a product's phone-width gate setup-command
 * (MustardSeedNetworks/.github phone-width.yml): sign the fresh E2E daemon in
 * and write BASE_URL's session to STORAGE_STATE, so the gate visits each route
 * signed in rather than judging the login screen.
 *
 * The browser comes from the gate's own Playwright, not the product's: the
 * gate installs a browser for its pinned driver only and passes that driver's
 * node_modules as NODE_PATH, so `playwright` is resolved from there. Resolving
 * from the product finds its own copy, a different version whose browser the
 * runner does not have. It runs under plain node.
 */
import { createRequire } from 'node:module';
import { resolve } from 'node:path';
import type { BrowserContext, BrowserType } from '@playwright/test';

export interface PhoneWidthEnv {
  BASE_URL?: string | undefined;
  STORAGE_STATE?: string | undefined;
  NODE_PATH?: string | undefined;
}

/** Signs `context` in. The session it leaves is what gets persisted. */
export type PhoneWidthSignIn = (context: BrowserContext) => Promise<void>;

export async function runPhoneWidthSetup(
  signIn: PhoneWidthSignIn,
  env: PhoneWidthEnv = process.env,
): Promise<void> {
  const { BASE_URL: baseURL, STORAGE_STATE: outPath, NODE_PATH: gateModules } = env;
  if (!baseURL || !outPath || !gateModules) {
    throw new Error('BASE_URL, STORAGE_STATE and NODE_PATH are required');
  }
  const { chromium } = createRequire(resolve(gateModules, '..', 'package.json'))('playwright') as {
    chromium: BrowserType;
  };
  const browser = await chromium.launch();
  try {
    const context = await browser.newContext({ baseURL, ignoreHTTPSErrors: true });
    await signIn(context);
    await context.storageState({ path: outPath });
  } finally {
    await browser.close();
  }
}
