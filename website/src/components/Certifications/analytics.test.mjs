import assert from 'node:assert/strict';
import test from 'node:test';
import { ALLOWED_PROPERTIES, answeredCountBand, capture, examCompleted, examStarted, practiceSession } from './analytics.mjs';

const cert = { slug: 'atmos-certified-associate', code: 'ACA-001', title: 'x' };
const result = { score: 733, passed: true, weakDomains: ['stacks'], perDomain: [], correct: 44, total: 60 };

function fakeWindow() {
  const calls = [];
  return { calls, posthog: { capture: (event, properties) => calls.push({ event, properties }) } };
}

test('events carry only the allowed properties, with no exact score', () => {
  const win = fakeWindow();
  assert.equal(capture(win, examStarted(cert, 1)), true);
  assert.equal(capture(win, examCompleted(cert, 1, result, false)), true);
  assert.equal(capture(win, practiceSession(cert, 12)), true);
  for (const { event, properties } of win.calls) {
    assert.deepEqual(Object.keys(properties).sort(), [...ALLOWED_PROPERTIES[event]].sort(), event);
  }
  const completed = win.calls[1].properties;
  assert.equal(completed.score_band, '700-799');
  assert.equal(JSON.stringify(win.calls).includes('733'), false);
});

test('properties outside the allowed list are dropped', () => {
  const win = fakeWindow();
  capture(win, { event: 'certification_exam_started', properties: { slug: 's', code: 'c', exam: 1, answers: { 1: ['A'] } } });
  assert.deepEqual(Object.keys(win.calls[0].properties).sort(), ['code', 'exam', 'slug']);
});

test('unknown events, missing PostHog and throwing PostHog are no-ops', () => {
  assert.equal(capture(fakeWindow(), { event: 'other', properties: {} }), false);
  assert.equal(capture({}, examStarted(cert, 1)), false);
  assert.equal(capture(undefined, examStarted(cert, 1)), false);
  const broken = { posthog: { capture() { throw new Error('boom'); } } };
  assert.equal(capture(broken, examStarted(cert, 1)), false);
});

test('an empty practice session sends nothing; counts are banded', () => {
  assert.equal(practiceSession(cert, 0), null);
  assert.equal(capture(fakeWindow(), null), false);
  assert.equal(answeredCountBand(1), '1-9');
  assert.equal(answeredCountBand(10), '10-49');
  assert.equal(answeredCountBand(50), '50+');
});
