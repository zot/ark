// A filter group's polarity. The group owns it: the chunk filters it sends
// carry the group's polarity, so a row cannot differ from its group. Pure, so
// `node --test` covers the rule; the element only wires it to the row's select.
//
// CRC: crc-ArkSearchElement.md | R1439, R1446

export type Polarity = "with" | "without";

/** Set a group's polarity, and every row's with it. Rows keep a copy because
 *  files-mode rows read their own. R1439, R1446 */
export function setGroupPolarity(
  group: { polarity: Polarity; rows: { polarity: Polarity }[] },
  polarity: Polarity,
): void {
  group.polarity = polarity;
  for (const row of group.rows) row.polarity = polarity;
}
