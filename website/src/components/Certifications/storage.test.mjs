import assert from 'node:assert/strict';
import test from 'node:test';
import {
  emptyProgress,
  loadProgress,
  practiceStats,
  recordAttempt,
  recordPractice,
  resetProgress,
  saveProgress,
  storageKey,
} from './storage.mjs';

function memoryStorage() {
  const data = new Map();
  return {
    getItem: (k) => (data.has(k) ? data.get(k) : null),
    setItem: (k, v) => data.set(k, String(v)),
    removeItem: (k) => data.delete(k),
    data,
  };
}

const now = new Date('2026-12-11T10:00:00Z');

test('the storage key is versioned per certification', () => {
  assert.equal(storageKey('atmos-certified-associate'), 'atmos-certifications:v1:atmos-certified-associate');
});

test('progress round-trips through storage', () => {
  const s = memoryStorage();
  let p = recordPractice(emptyProgress(), 7, ['B'], true, now);
  assert.equal(saveProgress(s, 'aca', p), true);
  p = loadProgress(s, 'aca');
  assert.deepEqual(p.practice[7], { selected: ['B'], correct: true, at: '2026-12-11T10:00:00.000Z' });
  resetProgress(s, 'aca');
  assert.deepEqual(loadProgress(s, 'aca'), emptyProgress());
});

test('missing, malformed or blocked storage yields empty progress', () => {
  const s = memoryStorage();
  assert.deepEqual(loadProgress(s, 'x'), emptyProgress());
  s.setItem(storageKey('x'), '{not json');
  assert.deepEqual(loadProgress(s, 'x'), emptyProgress());
  s.setItem(storageKey('x'), '[1,2]');
  assert.deepEqual(loadProgress(s, 'x'), emptyProgress());
  s.setItem(storageKey('x'), JSON.stringify({ practice: [], attempts: 'no', inProgress: null }));
  assert.deepEqual(loadProgress(s, 'x'), emptyProgress());
  assert.deepEqual(loadProgress(null, 'x'), emptyProgress());
  const blocked = { getItem() { throw new Error('denied'); }, setItem() { throw new Error('quota'); }, removeItem() { throw new Error('denied'); } };
  assert.deepEqual(loadProgress(blocked, 'x'), emptyProgress());
  assert.equal(saveProgress(blocked, 'x', emptyProgress()), false);
  assert.doesNotThrow(() => resetProgress(blocked, 'x'));
});

test('recordAttempt appends the attempt, clears in-progress state and keeps no answers', () => {
  const start = { ...emptyProgress(), inProgress: { 1: { answers: { 3: ['A'] } }, 2: { answers: {} } } };
  const result = { score: 750, passed: true, perDomain: [{ id: 'd1', name: 'One', correct: 3, total: 4, percent: 75 }] };
  const p = recordAttempt(start, 1, result, now);
  assert.deepEqual(Object.keys(p.inProgress), ['2']);
  assert.deepEqual(p.attempts, [{ exam: 1, date: '2026-12-11T10:00:00.000Z', score: 750, passed: true, perDomain: [{ id: 'd1', correct: 3, total: 4 }] }]);
  assert.deepEqual(Object.keys(start.inProgress), ['1', '2'], 'the input is not mutated');
});

test('practiceStats counts answered and correct questions in a set', () => {
  let p = recordPractice(emptyProgress(), 1, ['A'], true, now);
  p = recordPractice(p, 2, ['B'], false, now);
  p = recordPractice(p, 9, ['C'], true, now);
  assert.deepEqual(practiceStats(p, [1, 2, 3]), { answered: 2, correct: 1, total: 3 });
});
