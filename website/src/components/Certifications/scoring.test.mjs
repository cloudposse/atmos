import assert from 'node:assert/strict';
import test from 'node:test';
import { examMinutes, formatDuration, remainingSeconds, scoreBand, scoreExam, scoreOf } from './scoring.mjs';

const domains = [
  { id: 'd1', name: 'One', weight: 50 },
  { id: 'd2', name: 'Two', weight: 50 },
  { id: 'd3', name: 'Unused', weight: 0 },
];
const q = (id, domain, correct) => ({ id, domain, multiSelect: false, correctAnswers: [correct] });
const questions = [q(1, 'd1', 'A'), q(2, 'd1', 'B'), q(3, 'd2', 'C'), q(4, 'd2', 'D')];

test('score is round(correct / total * 1000)', () => {
  assert.equal(scoreOf(0, 0), 0);
  assert.equal(scoreOf(2, 3), 667);
  assert.equal(scoreOf(42, 60), 700);
  assert.equal(scoreOf(60, 60), 1000);
});

test('scoreExam reports pass state, per-domain results and weak domains', () => {
  const r = scoreExam(questions, { 1: ['A'], 2: ['B'], 3: ['C'], 4: ['A'] }, 700, domains);
  assert.equal(r.correct, 3);
  assert.equal(r.score, 750);
  assert.equal(r.passed, true);
  assert.deepEqual(r.perDomain.map((d) => [d.id, d.correct, d.total, d.percent]), [['d1', 2, 2, 100], ['d2', 1, 2, 50]]);
  assert.deepEqual(r.weakDomains, ['d2']);
});

test('the pass mark is inclusive and unanswered questions count as wrong', () => {
  assert.equal(scoreExam(questions, { 1: ['A'], 2: ['B'], 3: ['C'] }, 750, domains).passed, true);
  const none = scoreExam(questions, {}, 700, domains);
  assert.equal(none.score, 0);
  assert.equal(none.passed, false);
});

test('scoreBand hides the exact score', () => {
  assert.equal(scoreBand(0), '0-499');
  assert.equal(scoreBand(499), '0-499');
  assert.equal(scoreBand(500), '500-599');
  assert.equal(scoreBand(749), '700-799');
  assert.equal(scoreBand(899), '800-899');
  assert.equal(scoreBand(900), '900-1000');
  assert.equal(scoreBand(1000), '900-1000');
});

test('time helpers', () => {
  assert.equal(remainingSeconds(10_000, 8_500), 2);
  assert.equal(remainingSeconds(10_000, 20_000), 0);
  assert.equal(formatDuration(65), '1:05');
  assert.equal(formatDuration(5400), '1:30:00');
});

test('shorter exams get a proportional share of the time', () => {
  assert.equal(examMinutes(90, 60, 60), 90);
  assert.equal(examMinutes(90, 60, 10), 15);
  assert.equal(examMinutes(90, 60, 1), 2);
  assert.equal(examMinutes(80, 40, 0), 1);
  assert.equal(examMinutes(90, 0, 10), 90);
});
