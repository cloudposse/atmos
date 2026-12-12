/**
 * One question: the text, the options as a native radio group (single answer) or checkbox group (multi-select), and
 * after grading the result and the explanation. Right and wrong are shown with an icon and text, never color alone.
 */
import React from 'react';
import { letterAt, optionText, requiredSelections } from './grading.mjs';
import RichText from './RichText';
import type { Question } from './types';
import styles from './styles.module.css';

interface QuestionViewProps {
  question: Question;
  /** Display order of the options as original indices (see shuffle.mjs). */
  order: number[];
  /** Selected original letters. */
  selected: string[];
  onToggle?: (letter: string) => void;
  /** Show the correct options and the explanation. */
  revealed: boolean;
  /** Whether the revealed answer is correct (shown as a result line). */
  correct?: boolean;
  heading: string;
  certCode: string;
}

const REPORT_URL = 'https://github.com/cloudposse/atmos/issues/new';

export default function QuestionView({ question, order, selected, onToggle, revealed, correct, heading, certCode }: QuestionViewProps): JSX.Element {
  const name = `question-${question.id}`;
  const n = requiredSelections(question);
  const reportHref = `${REPORT_URL}?title=${encodeURIComponent(`Certification ${certCode}: question ${question.id}`)}`;
  return (
    <section className={styles.question} aria-labelledby={`${name}-heading`}>
      <h2 id={`${name}-heading`} className={styles.questionHeading}>{heading}</h2>
      <RichText className={styles.questionText}>{question.question}</RichText>
      <fieldset className={styles.options} disabled={revealed || !onToggle}>
        <legend className={styles.legend}>{question.multiSelect ? `Select ${n}` : 'Select one'}</legend>
        {order.map((index, position) => {
          const letter = letterAt(index);
          const isSelected = selected.includes(letter);
          const isAnswer = question.correctAnswers.includes(letter);
          let mark = '';
          if (revealed && isAnswer) mark = isSelected ? 'correct' : 'missed';
          else if (revealed && isSelected) mark = 'wrong';
          return (
            <label key={letter} className={`${styles.option} ${isSelected ? styles.optionSelected : ''} ${mark ? styles[`option_${mark}`] : ''}`}>
              <input
                type={question.multiSelect ? 'checkbox' : 'radio'}
                name={name}
                value={letter}
                checked={isSelected}
                onChange={() => onToggle && onToggle(letter)}
              />
              <span className={styles.optionLetter}>{letterAt(position)}.</span>
              <RichText inline className={styles.optionText}>{optionText(question.options[index])}</RichText>
              {mark === 'correct' && <span className={styles.markRight}><span aria-hidden="true">&#10003;</span> Correct answer, selected</span>}
              {mark === 'missed' && <span className={styles.markRight}><span aria-hidden="true">&#10003;</span> Correct answer</span>}
              {mark === 'wrong' && <span className={styles.markWrong}><span aria-hidden="true">&#10007;</span> Your answer</span>}
            </label>
          );
        })}
      </fieldset>
      {revealed && (
        <div className={styles.explanation}>
          {correct !== undefined && (
            <p className={correct ? styles.resultRight : styles.resultWrong} role="status">
              <span aria-hidden="true">{correct ? '✓' : '✗'}</span> {correct ? 'Correct' : selected.length === 0 ? 'Not answered' : 'Incorrect'}
            </p>
          )}
          <RichText>{question.explanation}</RichText>
          <p className={styles.questionMeta}>
            Objective {question.objective}
            {' - '}
            <a href={reportHref} target="_blank" rel="noopener noreferrer">Report a problem with this question</a>
          </p>
        </div>
      )}
    </section>
  );
}
