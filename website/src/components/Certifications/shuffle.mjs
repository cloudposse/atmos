/**
 * Optional option shuffling for practice mode (docs/prd/atmos-certifications.md, section 3.4).
 *
 * Shuffling is safe because explanations name options by content, never by letter. Grading always uses the original
 * letters: shuffleOrder only decides the display order.
 */

/** A small seeded PRNG (mulberry32), so the order of a question is stable for one seed. */
export function seededRandom(seed) {
  let a = seed >>> 0;
  return function next() {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/** The display order of n options as original indices. Without shuffling it is 0..n-1. */
export function shuffleOrder(n, seed, enabled) {
  const order = Array.from({ length: n }, (_, i) => i);
  if (!enabled) return order;
  const random = seededRandom(seed);
  for (let i = n - 1; i > 0; i -= 1) {
    const j = Math.floor(random() * (i + 1));
    [order[i], order[j]] = [order[j], order[i]];
  }
  return order;
}
