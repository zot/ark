// The <ark-link> resolver's batching and answer rules. Pure apart from the
// injected post and scheduler, so `node --test` covers every rule.
//
// CRC: crc-ArkLink.md | R3942, R3945, R3946

/** One POST /content-links answer (R3928, R3941). */
export interface LinkAnswer {
  url: string;
  indexed: boolean;
  path: string;
  error?: string;
}

export type PostRefs = (refs: string[]) => Promise<LinkAnswer[]>;
export type Schedule = (flush: () => void) => void;

function failed(error: string): LinkAnswer {
  return { url: "", indexed: false, path: "", error };
}

/** A resolver that batches refs: the first ref queued schedules a flush, so
 *  one render's links go in one request; a ref queued twice in a batch is
 *  sent once; refs queued after a flush start the next batch; a failed
 *  request fails every ref in its batch. R3942 */
export function createLinkBatcher(post: PostRefs, schedule: Schedule = queueMicrotask): (ref: string) => Promise<LinkAnswer> {
  let pending: Map<string, Array<(a: LinkAnswer) => void>> | null = null;

  function flush(batch: Map<string, Array<(a: LinkAnswer) => void>>): void {
    if (pending === batch) pending = null;
    const refs = [...batch.keys()];
    const deliver = (answerFor: (i: number) => LinkAnswer) =>
      refs.forEach((ref, i) => batch.get(ref)!.forEach((done) => done(answerFor(i))));
    post(refs).then(
      (answers) => deliver((i) => answers[i] ?? failed("no answer for this link")),
      (err) => deliver(() => failed(String(err))),
    );
  }

  return (ref: string) =>
    new Promise<LinkAnswer>((resolve) => {
      if (!pending) {
        const batch = new Map<string, Array<(a: LinkAnswer) => void>>();
        pending = batch;
        schedule(() => flush(batch));
      }
      const waiters = pending.get(ref);
      if (waiters) waiters.push(resolve);
      else pending.set(ref, [resolve]);
    });
}

/** A link ark cannot serve: refused, or not indexed. R3946 */
export function isMissing(a: LinkAnswer): boolean {
  return !!a.error || !a.indexed;
}

/** Why a link is missing, for its title. R3946 */
export function missingReason(a: LinkAnswer): string {
  return a.error || "not indexed by ark";
}

/** The preview frame's URL: the file from the top with the editor controls
 *  hidden; a fragment is dropped, since it maps to no chunk yet. R3945 */
export function previewURL(url: string): string {
  const hash = url.indexOf("#");
  const base = hash < 0 ? url : url.slice(0, hash);
  return base + (base.includes("?") ? "&" : "?") + "toggle=false";
}
