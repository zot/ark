// Unit tests for the <ark-link> resolver. Run with `node --test`.
//
// CRC: crc-ArkLink.md | R3942, R3945, R3946

import { test } from 'node:test';
import assert from 'node:assert/strict';

import { createLinkBatcher, isMissing, missingReason, previewURL, type LinkAnswer } from './link-batch.ts';

const ok = (ref: string): LinkAnswer => ({ url: '/content' + ref, indexed: true, path: ref });

function rig() {
  const posts: string[][] = [];
  const flushes: Array<() => void> = [];
  const resolve = createLinkBatcher(
    (refs) => { posts.push(refs); return Promise.resolve(refs.map(ok)); },
    (f) => { flushes.push(f); },
  );
  return { posts, flushes, resolve };
}

test('one render goes in one request, a repeated ref sent once', async () => {
  const { posts, flushes, resolve } = rig();
  const a = resolve('/a'), b = resolve('/b'), a2 = resolve('/a');
  assert.equal(flushes.length, 1, 'only the first ref schedules a flush');
  flushes[0]();
  assert.deepEqual(posts, [['/a', '/b']]);
  assert.deepEqual(await Promise.all([a, b, a2]), [ok('/a'), ok('/b'), ok('/a')]);
});

test('refs queued after a flush start the next batch', async () => {
  const { posts, flushes, resolve } = rig();
  const a = resolve('/a');
  flushes[0]();
  const b = resolve('/b');
  assert.equal(flushes.length, 2);
  flushes[1]();
  await Promise.all([a, b]);
  assert.deepEqual(posts, [['/a'], ['/b']]);
});

test('a failed request fails every ref in its batch', async () => {
  const flushes: Array<() => void> = [];
  const resolve = createLinkBatcher(() => Promise.reject(new Error('HTTP 500')), (f) => { flushes.push(f); });
  const a = resolve('/a'), b = resolve('/b');
  flushes[0]();
  for (const ans of await Promise.all([a, b])) {
    assert.equal(ans.url, '');
    assert.match(ans.error ?? '', /HTTP 500/);
  }
});

test('missing means refused or not indexed', () => {
  assert.equal(isMissing({ url: '/content/x', indexed: true, path: '/x' }), false);
  assert.equal(isMissing({ url: '/content/x', indexed: false, path: '/x' }), true);
  assert.equal(isMissing({ url: '', indexed: false, path: '', error: 'names another host' }), true);
  assert.equal(missingReason({ url: '', indexed: false, path: '', error: 'names another host' }), 'names another host');
  assert.equal(missingReason({ url: '/content/x', indexed: false, path: '/x' }), 'not indexed by ark');
});

test('the preview is the file from the top, controls hidden', () => {
  assert.equal(previewURL('/content/home/me/x.md'), '/content/home/me/x.md?toggle=false');
  assert.equal(previewURL('/content/home/me/x.md#L10-20'), '/content/home/me/x.md?toggle=false');
});
