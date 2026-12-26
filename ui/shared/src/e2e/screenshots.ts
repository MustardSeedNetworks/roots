/**
 * How closely a screenshot must match its baseline, for a product's visual
 * Playwright config:
 *
 *   expect: { toHaveScreenshot: SCREENSHOT_MATCH },
 *
 * The limit is a pixel count, not a ratio. A ratio grows with the page: 1% of a
 * 1280x800 page is 10,240 pixels, enough to hide a changed word. Redrawing the
 * same page in the pinned Playwright container changes 0 pixels; changing one
 * digit changes about 32. A new container image may need new baselines.
 *
 * `threshold` is how far one pixel's colour may move before it counts.
 * Playwright's own 0.2 let a whole surface turn 50 levels (of 255) darker unseen.
 * At 0.02 a grey moved by 6 levels is seen and by 5 is not. At 0 the drawing
 * itself raises false alarms.
 */
export const SCREENSHOT_MATCH = {
  maxDiffPixels: 10,
  threshold: 0.02,
  animations: 'disabled',
} as const;
