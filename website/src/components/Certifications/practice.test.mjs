import assert from 'node:assert/strict';
import test from 'node:test';
import { filterQuestions, sourcesOf } from './practice.mjs';

const bank = [
  { id: 1, domain: 1, source: 'Practice Exam 01' },
  { id: 2, domain: 2, source: 'Practice Exam 01' },
  { id: 3, domain: 2, source: 'Practice Exam 02' },
  { id: 4, domain: 1, source: 'Supplementary Questions' },
];
const progress = { practice: { 1: { correct: true }, 2: { correct: false } } };
const ids = (qs) => qs.map((q) => q.id);

test('no filters keep the whole bank in order', () => {
  assert.deepEqual(ids(filterQuestions(bank)), [1, 2, 3, 4]);
});

test('domain and source filters combine; domain matches numbers and strings', () => {
  assert.deepEqual(ids(filterQuestions(bank, { domain: '2' })), [2, 3]);
  assert.deepEqual(ids(filterQuestions(bank, { domain: 2, source: 'Practice Exam 01' })), [2]);
});

test('unanswered and missed use stored progress', () => {
  assert.deepEqual(ids(filterQuestions(bank, { mode: 'unanswered' }, progress)), [3, 4]);
  assert.deepEqual(ids(filterQuestions(bank, { mode: 'missed' }, progress)), [2]);
});

test('sources list practice exams first', () => {
  assert.deepEqual(sourcesOf([...bank].reverse()), ['Practice Exam 01', 'Practice Exam 02', 'Supplementary Questions']);
});
