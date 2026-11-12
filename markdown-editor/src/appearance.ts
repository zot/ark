// ink-mde's light or dark appearance, from the text color the editor's host
// inherits. Pure, so `node --test` covers it.
//
// CRC: crc-InkArkEditor.md | R3933

export type InkAppearance = "dark" | "light" | "auto";

/** Relative luminance above which text counts as light, i.e. a dark theme. */
const LIGHT_TEXT_LUMINANCE = 0.5;

const RGB = /^rgba?\(\s*(\d+(?:\.\d+)?)[\s,]+(\d+(?:\.\d+)?)[\s,]+(\d+(?:\.\d+)?)/i;

/** The appearance for a computed CSS color (`rgb(…)` or `rgba(…)`, as
 *  getComputedStyle reports it): light text gives `dark`, dark text `light`,
 *  anything unparseable `auto`. R3933 */
export function appearanceForColor(color: string): InkAppearance {
  const m = RGB.exec(color.trim());
  if (!m) return "auto";
  const [r, g, b] = [m[1], m[2], m[3]].map(Number);
  const luminance = (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255;
  return luminance > LIGHT_TEXT_LUMINANCE ? "dark" : "light";
}
