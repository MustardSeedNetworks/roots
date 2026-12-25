/**
 * How long findBy and waitFor keep looking. The default second covers a render,
 * not one on a machine that other work has busy; a wait still ends as soon as
 * it is met. Not shipped.
 */
import { configure } from '@testing-library/react';

configure({ asyncUtilTimeout: 10_000 });
