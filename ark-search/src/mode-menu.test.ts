// Unit tests for the mode menu's pure rules. Run with `node --test` (Node
// strips the types natively).
//
// CRC: crc-ArkSearchElement.md | R3929-R3932

import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  huntAttrAvailable,
  modeAfterOffer,
  offeredModes,
  rememberBefore,
  selectableMode,
} from './mode-menu.ts';

test('bloodhound is offered first, only with hunt and availability', () => {
  assert.deepEqual(offeredModes(true, true), ['bloodhound', 'contains', 'fuzzy', 'regex', 'tag']);
  assert.deepEqual(offeredModes(true, false), ['contains', 'fuzzy', 'regex', 'tag']);
  assert.deepEqual(offeredModes(false, true), ['contains', 'fuzzy', 'regex', 'tag']);
});

test('only hunt="off" makes hunting unavailable', () => {
  assert.equal(huntAttrAvailable(null), true);
  assert.equal(huntAttrAvailable('on'), true);
  assert.equal(huntAttrAvailable('true'), true);
  assert.equal(huntAttrAvailable('off'), false);
});

test('the host cannot select a mode the menu does not offer', () => {
  const without = offeredModes(true, false);
  assert.equal(selectableMode('bloodhound', without), null);
  assert.equal(selectableMode('nonsense', without), null);
  assert.equal(selectableMode('regex', without), 'regex');
  assert.equal(selectableMode('bloodhound', offeredModes(true, true)), 'bloodhound');
});

test('the bloodhound going away returns to the mode before it', () => {
  let before = rememberBefore('tag', 'regex', 'tag'); // a plain change remembers nothing
  assert.equal(before, 'tag');
  before = rememberBefore('regex', 'bloodhound', before); // into bloodhound: remember regex
  assert.equal(before, 'regex');
  before = rememberBefore('bloodhound', 'bloodhound', before); // reselecting keeps it
  assert.equal(before, 'regex');
  assert.equal(modeAfterOffer('bloodhound', before, offeredModes(true, false)), 'regex');
  // A mode still offered stays selected.
  assert.equal(modeAfterOffer('fuzzy', before, offeredModes(true, false)), 'fuzzy');
});
