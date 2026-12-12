/**
 * Grading rules for certification questions (docs/prd/atmos-certifications.md, section 3.4).
 *
 * Single answer: graded on the first selection.
 * Multi-select: graded only when exactly N options are selected (N = number of correct answers), comparing sets.
 */

const LETTERS = 'ABCDEF';

/** The number of options the user must select. */
export function requiredSelections(question) {
  return question.correctAnswers.length;
}

/** The option text without its "A. " prefix. */
export function optionText(option) {
  return option.replace(/^[A-F]\.\s?/, '');
}

/** The letter of the option at index i. */
export function letterAt(i) {
  return LETTERS[i];
}

/**
 * Apply a click on an option. Single answer: the clicked option replaces the selection.
 * Multi-select: toggles the option; a new option is ignored once N are selected.
 */
export function toggleSelection(question, selected, letter) {
  if (!question.multiSelect) return [letter];
  if (selected.includes(letter)) return selected.filter((l) => l !== letter);
  if (selected.length >= requiredSelections(question)) return selected;
  return [...selected, letter].sort();
}

/** Whether the selection can be graded. */
export function isComplete(question, selected) {
  return Array.isArray(selected) && selected.length === requiredSelections(question);
}

/** Whether the selection is correct. An incomplete selection is never correct. */
export function isCorrect(question, selected) {
  if (!isComplete(question, selected)) return false;
  const want = [...question.correctAnswers].sort().join(',');
  const got = [...selected].sort().join(',');
  return want === got;
}

/**
 * The display position picked by a number key ("1" to "6"), or -1. Positions are display positions, so the key
 * matches the letter the user sees when options are shuffled.
 */
export function positionForKey(key, optionCount) {
  if (!/^[1-6]$/.test(key)) return -1;
  const position = Number(key) - 1;
  return position < optionCount ? position : -1;
}
