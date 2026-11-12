// The base query's mode menu: which modes it offers, and where the selection
// goes when the bloodhound comes and goes. Pure, so `node --test` covers every
// rule; the element only wires it to the DOM.
//
// CRC: crc-ArkSearchElement.md | R3929-R3932

export const BLOODHOUND = "bloodhound";
export const SEARCH_MODES = ["contains", "fuzzy", "regex", "tag", BLOODHOUND] as const;
export type SearchMode = (typeof SEARCH_MODES)[number];

/** The `hunt` attribute value that marks hunting unavailable. R3930 */
export const HUNT_OFF = "off";

/** The menu's modes in order: bloodhound first, and only when the host
 *  supplies `hunt` and hunting is available. R3929 */
export function offeredModes(hasHunt: boolean, huntAvailable: boolean): SearchMode[] {
  const literal = SEARCH_MODES.filter((m) => m !== BLOODHOUND);
  return hasHunt && huntAvailable ? [BLOODHOUND, ...literal] : [...literal];
}

/** Whether a `hunt` attribute value leaves hunting available: only `off`
 *  turns it off, and no attribute leaves it on. R3930 */
export function huntAttrAvailable(value: string | null): boolean {
  return value !== HUNT_OFF;
}

/** A mode change the menu offers, or null for one it does not. R3932 */
export function selectableMode(name: string, offered: readonly SearchMode[]): SearchMode | null {
  return (offered as readonly string[]).includes(name) ? (name as SearchMode) : null;
}

/** The mode to return to when the bloodhound goes away: the current mode is
 *  remembered as each change into bloodhound happens. R3931 */
export function rememberBefore(current: SearchMode, next: SearchMode, before: SearchMode): SearchMode {
  return next === BLOODHOUND && current !== BLOODHOUND ? current : before;
}

/** The selection once the offered modes change: the current mode if still
 *  offered, else the one the user had before bloodhound. R3931 */
export function modeAfterOffer(current: SearchMode, before: SearchMode, offered: readonly SearchMode[]): SearchMode {
  return offered.includes(current) ? current : before;
}
