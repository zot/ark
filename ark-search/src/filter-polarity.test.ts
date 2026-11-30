// Unit tests for a filter group's polarity rule. Run with `node --test` (Node
// strips the types natively).
//
// CRC: crc-ArkSearchElement.md | R1439, R1446

import { test } from 'node:test';
import assert from 'node:assert/strict';

import { setGroupPolarity, type Polarity } from './filter-polarity.ts';

const group = (p: Polarity, n: number) => ({
  polarity: p,
  rows: Array.from({ length: n }, () => ({ polarity: p })),
});

test('a single row\'s polarity change reaches the group the search reads', () => {
  const g = group('with', 1);
  setGroupPolarity(g, 'without');
  assert.equal(g.polarity, 'without', 'the group polarity the chunk filter sends did not change');
  assert.equal(g.rows[0].polarity, 'without');
});

test('every row of an OR group follows the group', () => {
  const g = group('without', 3);
  setGroupPolarity(g, 'with');
  assert.equal(g.polarity, 'with');
  assert.deepEqual(g.rows.map(r => r.polarity), ['with', 'with', 'with']);
});
