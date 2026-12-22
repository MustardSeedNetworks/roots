/**
 * A 44px-high hit area on touch screens for a control that has to stay small:
 * an icon button, or anything in a dense row. The control looks the same; on a
 * coarse pointer an invisible ::after takes the extra taps. It reaches 4px past
 * each side, so two neighbours 8px apart do not take each other's.
 *
 * Controls with a label grow to 44px instead (`pointer-coarse:min-h-11`), and
 * so do the fields beside them, so a row still lines up.
 */
export const touchTarget =
  "relative pointer-coarse:after:absolute pointer-coarse:after:-inset-x-1 pointer-coarse:after:top-1/2 pointer-coarse:after:h-11 pointer-coarse:after:-translate-y-1/2 pointer-coarse:after:content-['']";
