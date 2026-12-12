import assert from 'node:assert/strict';
import test from 'node:test';
import { isComplete, positionForKey, isCorrect, letterAt, optionText, requiredSelections, toggleSelection } from './grading.mjs';

const single = { id: 1, multiSelect: false, correctAnswers: ['C'], options: ['A. a', 'B. b', 'C. c', 'D. d'] };
const multi = { id: 2, multiSelect: true, correctAnswers: ['A', 'D'], options: ['A. a', 'B. b', 'C. c', 'D. d', 'E. e'] };

test('a single-answer click replaces the selection', () => {
  assert.deepEqual(toggleSelection(single, [], 'B'), ['B']);
  assert.deepEqual(toggleSelection(single, ['B'], 'C'), ['C']);
});

test('a multi-select click toggles and stops at N selections', () => {
  let s = toggleSelection(multi, [], 'D');
  s = toggleSelection(multi, s, 'A');
  assert.deepEqual(s, ['A', 'D']);
  assert.deepEqual(toggleSelection(multi, s, 'B'), ['A', 'D'], 'a third option is ignored');
  assert.deepEqual(toggleSelection(multi, s, 'A'), ['D'], 'clicking a selected option clears it');
});

test('multi-select is graded only with exactly N selections, as a set', () => {
  assert.equal(requiredSelections(multi), 2);
  assert.equal(isComplete(multi, ['A']), false);
  assert.equal(isCorrect(multi, ['A']), false);
  assert.equal(isCorrect(multi, ['D', 'A']), true);
  assert.equal(isCorrect(multi, ['A', 'B']), false);
  assert.equal(isCorrect(multi, ['A', 'D', 'B']), false);
});

test('single answer grading', () => {
  assert.equal(isCorrect(single, ['C']), true);
  assert.equal(isCorrect(single, ['A']), false);
  assert.equal(isCorrect(single, []), false);
  assert.equal(isCorrect(single, undefined), false);
});

test('option helpers strip prefixes and map letters', () => {
  assert.equal(optionText('B. `vars` only'), '`vars` only');
  assert.equal(letterAt(0), 'A');
  assert.equal(letterAt(5), 'F');
});

test('number keys pick display positions within the option count', () => {
  assert.equal(positionForKey('1', 4), 0);
  assert.equal(positionForKey('4', 4), 3);
  assert.equal(positionForKey('5', 4), -1);
  assert.equal(positionForKey('0', 4), -1);
  assert.equal(positionForKey('a', 4), -1);
  assert.equal(positionForKey('Enter', 6), -1);
});
