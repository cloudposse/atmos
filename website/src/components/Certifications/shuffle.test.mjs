import assert from 'node:assert/strict';
import test from 'node:test';
import { seededRandom, shuffleOrder } from './shuffle.mjs';

test('without shuffling the order is the original order', () => {
  assert.deepEqual(shuffleOrder(5, 42, false), [0, 1, 2, 3, 4]);
});

test('shuffling is a stable permutation for one seed', () => {
  const a = shuffleOrder(6, 1234, true);
  assert.deepEqual(a, shuffleOrder(6, 1234, true));
  assert.deepEqual([...a].sort(), [0, 1, 2, 3, 4, 5]);
});

test('different seeds produce different orders', () => {
  const orders = new Set(Array.from({ length: 20 }, (_, seed) => shuffleOrder(4, seed, true).join('')));
  assert.ok(orders.size > 1);
});

test('the PRNG stays in [0, 1)', () => {
  const r = seededRandom(7);
  for (let i = 0; i < 1000; i += 1) {
    const v = r();
    assert.ok(v >= 0 && v < 1);
  }
});
