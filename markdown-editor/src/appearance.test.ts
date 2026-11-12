// Unit tests for the editor's appearance rule. Run with `node --test`.
//
// CRC: crc-InkArkEditor.md | R3933

import { test } from 'node:test';
import assert from 'node:assert/strict';

import { appearanceForColor } from './appearance.ts';

test('light text means a dark theme', () => {
  assert.equal(appearanceForColor('rgb(224, 224, 232)'), 'dark'); // ark's dark theme, measured
  assert.equal(appearanceForColor('rgba(255, 255, 255, 0.9)'), 'dark');
  assert.equal(appearanceForColor('rgb(224 224 232)'), 'dark');
});

test('dark text means a light theme', () => {
  assert.equal(appearanceForColor('rgb(0, 0, 0)'), 'light');
  assert.equal(appearanceForColor('rgb(40, 40, 48)'), 'light');
});

test('an unreadable color leaves ink its own choice', () => {
  assert.equal(appearanceForColor(''), 'auto');
  assert.equal(appearanceForColor('color(display-p3 1 1 1)'), 'auto');
});
