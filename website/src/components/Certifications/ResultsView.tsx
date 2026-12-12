/** Exam results: score, pass or fail, the score per domain with weights, weak-domain links and a full review. */
import React from 'react';
import Link from '@docusaurus/Link';
import QuestionView from './QuestionView';
import { isCorrect } from './grading.mjs';
import type { CertificationGuide, Question } from './types';
import styles from './styles.module.css';

interface DomainResult {
  id: string | number;
  name: string;
  weight: number;
  correct: number;
  total: number;
  percent: number;
}

export interface ExamResult {
  correct: number;
  total: number;
  score: number;
  passMark: number;
  passed: boolean;
  perDomain: DomainResult[];
  weakDomains: Array<string | number>;
}

interface ResultsViewProps {
  cert: CertificationGuide;
  result: ExamResult;
  questions: Question[];
  answers: Record<string, string[]>;
  timedOut: boolean;
  onRetake: () => void;
}

export default function ResultsView({ cert, result, questions, answers, timedOut, onRetake }: ResultsViewProps): JSX.Element {
  const weak = cert.domains.filter((d) => result.weakDomains.includes(d.id));
  return (
    <div className={styles.results}>
      <div className={`${styles.scoreBox} ${result.passed ? styles.scorePass : styles.scoreFail}`} role="status">
        <p className={styles.scoreValue}>{result.score} / 1000</p>
        <p className={styles.scoreVerdict}>
          <span aria-hidden="true">{result.passed ? '✓' : '✗'}</span> {result.passed ? 'Passed' : 'Not passed'}
          {' '}(pass mark {result.passMark}, {result.correct} of {result.total} correct)
        </p>
        {timedOut && <p>Time ran out, so the exam was submitted automatically.</p>}
        <p className={styles.scoreNote}>This is a practice result. It is stored only in this browser.</p>
      </div>

      <h2>Score by domain</h2>
      <ul className={styles.domainBars}>
        {result.perDomain.map((d) => (
          <li key={d.id}>
            <div className={styles.domainBarLabel}>
              <span>{d.name} <span className={styles.muted}>({d.weight}% of the exam)</span></span>
              <span>{d.correct} / {d.total} ({d.percent}%)</span>
            </div>
            <div className={styles.bar} role="img" aria-label={`${d.name}: ${d.percent}%`}>
              <div className={styles.barFill} style={{ width: `${d.percent}%` }} />
            </div>
          </li>
        ))}
      </ul>

      {weak.length > 0 && (
        <>
          <h2>Domains to review</h2>
          {weak.map((d) => (
            <div key={d.id} className={styles.weakDomain}>
              <h3>{d.name}</h3>
              <ul>
                {(d.objectives || []).map((o) => (
                  <li key={o.id}>
                    {o.id} {o.text}
                    {o.docs.length > 0 && ' - '}
                    {o.docs.map((doc, i) => (
                      <React.Fragment key={doc}>{i > 0 && ', '}<Link to={doc}>{doc}</Link></React.Fragment>
                    ))}
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </>
      )}

      <div className={styles.actions}>
        <button type="button" className="button button--primary" onClick={onRetake}>Take this exam again</button>
        <Link className="button button--secondary" to={`${cert.path}/practice`}>Practice by domain</Link>
      </div>

      <h2>Review</h2>
      {questions.map((q, i) => {
        const selected = answers[q.id] || [];
        return (
          <QuestionView
            key={q.id}
            question={q}
            order={q.options.map((_, index) => index)}
            selected={selected}
            revealed
            correct={isCorrect(q, selected)}
            heading={`Question ${i + 1} of ${questions.length}`}
            certCode={cert.code}
          />
        );
      })}
    </div>
  );
}
