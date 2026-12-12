/**
 * Exam mode for one practice exam: exactly that exam's questions in order, options not shuffled, a countdown that
 * submits at zero, flags and a review grid, no explanations until submission. The in-progress exam (answers, flags,
 * deadline) survives a reload. Questions render only in the browser, and the page is noindex.
 */
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import Layout from '@theme/Layout';
import Head from '@docusaurus/Head';
import BrowserOnly from '@docusaurus/BrowserOnly';
import CertHeader from './CertHeader';
import QuestionView from './QuestionView';
import ResultsView from './ResultsView';
import type { ExamResult } from './ResultsView';
import Timer from './Timer';
import { isComplete, letterAt, positionForKey, toggleSelection } from './grading.mjs';
import { examMinutes, scoreExam } from './scoring.mjs';
import { browserStorage, loadProgress, recordAttempt, saveProgress } from './storage.mjs';
import { capture, examCompleted, examStarted } from './analytics.mjs';
import type { CertificationGuide, PracticeExam, Question } from './types';
import styles from './styles.module.css';

interface Session {
  deadline: number;
  answers: Record<string, string[]>;
  flagged: number[];
  current: number;
}

type Phase = 'intro' | 'running' | 'confirm' | 'done';

function Exam({ cert, bank, exam }: { cert: CertificationGuide; bank: Question[]; exam: PracticeExam }): JSX.Element {
  const storage = useMemo(() => browserStorage(), []);
  const questions = useMemo(() => bank.filter((q) => q.source === exam.source), [bank, exam.source]);
  const minutes = examMinutes(cert.exam.minutes, cert.exam.questions, questions.length);
  const [phase, setPhase] = useState<Phase>('intro');
  const [session, setSession] = useState<Session | null>(null);
  const [result, setResult] = useState<ExamResult | null>(null);
  const [timedOut, setTimedOut] = useState(false);
  const sessionRef = useRef<Session | null>(null);
  sessionRef.current = session;

  const persist = useCallback((next: Session | null) => {
    setSession(next);
    const progress = loadProgress(storage, cert.slug);
    const inProgress = { ...progress.inProgress };
    if (next) inProgress[exam.number] = next;
    else delete inProgress[exam.number];
    saveProgress(storage, cert.slug, { ...progress, inProgress });
  }, [storage, cert.slug, exam.number]);

  const submit = useCallback((byTimer: boolean) => {
    const current = sessionRef.current;
    if (!current) return;
    const scored = scoreExam(questions, current.answers, cert.exam.passMark, cert.domains) as ExamResult;
    saveProgress(storage, cert.slug, recordAttempt(loadProgress(storage, cert.slug), exam.number, scored));
    capture(window, examCompleted(cert, exam.number, scored, byTimer));
    setResult(scored);
    setTimedOut(byTimer);
    setPhase('done');
    window.scrollTo(0, 0);
  }, [questions, cert, storage, exam.number]);

  // Resume an exam in progress, or submit it if its time ran out while the page was closed.
  useEffect(() => {
    const saved = loadProgress(storage, cert.slug).inProgress[exam.number] as Session | undefined;
    if (!saved || typeof saved.deadline !== 'number') return;
    const restored: Session = { deadline: saved.deadline, answers: saved.answers || {}, flagged: saved.flagged || [], current: Math.min(saved.current || 0, questions.length - 1) };
    sessionRef.current = restored;
    setSession(restored);
    if (restored.deadline <= Date.now()) submit(true);
    else setPhase('running');
  }, [storage, cert.slug, exam.number, questions.length, submit]);

  const start = () => {
    persist({ deadline: Date.now() + minutes * 60 * 1000, answers: {}, flagged: [], current: 0 });
    capture(window, examStarted(cert, exam.number));
    setResult(null);
    setPhase('running');
  };

  const onExpire = useCallback(() => submit(true), [submit]);
  const question = session ? questions[session.current] : undefined;

  const toggle = useCallback((letter: string) => {
    const current = sessionRef.current;
    if (!current || !question) return;
    const answer = toggleSelection(question, current.answers[question.id] || [], letter);
    persist({ ...current, answers: { ...current.answers, [question.id]: answer } });
  }, [question, persist]);

  const goTo = useCallback((i: number) => {
    const current = sessionRef.current;
    if (!current) return;
    persist({ ...current, current: Math.max(0, Math.min(i, questions.length - 1)) });
    setPhase('running');
  }, [persist, questions.length]);

  const toggleFlag = () => {
    if (!session || !question) return;
    const flagged = session.flagged.includes(question.id)
      ? session.flagged.filter((id) => id !== question.id)
      : [...session.flagged, question.id];
    persist({ ...session, flagged });
  };

  useEffect(() => {
    if (phase !== 'running' || !question || !session) return undefined;
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement;
      if (target && ['SELECT', 'TEXTAREA', 'BUTTON'].includes(target.tagName)) return;
      if (e.key === 'Enter') {
        e.preventDefault();
        if (session.current < questions.length - 1) goTo(session.current + 1);
        else setPhase('confirm');
        return;
      }
      const position = positionForKey(e.key, question.options.length);
      if (position >= 0) toggle(letterAt(position));
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [phase, question, session, questions.length, goTo, toggle]);

  if (phase === 'done' && result) {
    return (
      <ResultsView
        cert={cert}
        result={result}
        questions={questions}
        answers={session ? session.answers : {}}
        timedOut={timedOut}
        onRetake={() => { persist(null); setSession(null); setPhase('intro'); }}
      />
    );
  }

  if (phase === 'intro' || !session || !question) {
    return (
      <div className={styles.examIntro}>
        <ul>
          <li>{questions.length} questions, {minutes} minutes{questions.length !== cert.exam.questions && ` (the full exam has ${cert.exam.questions} questions in ${cert.exam.minutes} minutes)`}.</li>
          <li>Pass mark: {cert.exam.passMark} out of 1000.</li>
          <li>Multi-select questions say how many options to select, and count only when exactly those are selected.</li>
          <li>You can go back, change answers and flag questions. Explanations are shown after you submit.</li>
          <li>When the time runs out, the exam is submitted. Closing the page keeps your answers, but the clock keeps running.</li>
        </ul>
        <button type="button" className="button button--primary button--lg" onClick={start}>Start the exam</button>
      </div>
    );
  }

  const answered = questions.filter((q) => isComplete(q, session.answers[q.id] || [])).length;
  const flagged = session.flagged.includes(question.id);

  return (
    <div className={styles.examLayout}>
      <div className={styles.examBar}>
        <Timer deadline={session.deadline} onExpire={onExpire} />
        <span>{answered} of {questions.length} answered</span>
      </div>

      {phase === 'confirm' ? (
        <div className={styles.confirm} role="dialog" aria-labelledby="confirm-heading">
          <h2 id="confirm-heading">Submit the exam?</h2>
          <p>
            {questions.length - answered} unanswered, {session.flagged.length} flagged. Unanswered questions count as
            wrong.
          </p>
          <div className={styles.actions}>
            <button type="button" className="button button--primary" onClick={() => submit(false)}>Submit</button>
            <button type="button" className="button button--secondary" onClick={() => setPhase('running')}>Keep working</button>
          </div>
        </div>
      ) : (
        <>
          <QuestionView
            question={question}
            order={question.options.map((_, i) => i)}
            selected={session.answers[question.id] || []}
            onToggle={toggle}
            revealed={false}
            heading={`Question ${session.current + 1} of ${questions.length}`}
            certCode={cert.code}
          />
          <div className={styles.actions}>
            <button type="button" className="button button--secondary" disabled={session.current === 0} onClick={() => goTo(session.current - 1)}>Previous</button>
            <button type="button" className={`button ${flagged ? 'button--warning' : 'button--outline button--secondary'}`} aria-pressed={flagged} onClick={toggleFlag}>
              {flagged ? 'Flagged for review' : 'Flag for review'}
            </button>
            {session.current < questions.length - 1
              ? <button type="button" className="button button--primary" onClick={() => goTo(session.current + 1)}>Next</button>
              : <button type="button" className="button button--primary" onClick={() => setPhase('confirm')}>Review and submit</button>}
          </div>
        </>
      )}

      <nav className={styles.reviewGrid} aria-label="Questions">
        {questions.map((q, i) => {
          const done = isComplete(q, session.answers[q.id] || []);
          const isFlagged = session.flagged.includes(q.id);
          const state = `${done ? 'answered' : 'unanswered'}${isFlagged ? ', flagged' : ''}`;
          return (
            <button
              key={q.id}
              type="button"
              className={`${styles.gridItem} ${done ? styles.gridAnswered : ''} ${isFlagged ? styles.gridFlagged : ''} ${i === session.current ? styles.gridCurrent : ''}`}
              aria-label={`Question ${i + 1}, ${state}`}
              aria-current={i === session.current ? 'step' : undefined}
              onClick={() => goTo(i)}
            >
              {i + 1}{isFlagged && <span aria-hidden="true">*</span>}
            </button>
          );
        })}
      </nav>
      <p className={styles.hint}>Keys: 1-{question.options.length} pick an option, Enter moves on. * marks a flagged question.</p>
      {phase === 'running' && (
        <div className={styles.actions}>
          <button type="button" className="button button--outline button--primary" onClick={() => setPhase('confirm')}>Submit now</button>
        </div>
      )}
    </div>
  );
}

interface ExamPageProps {
  certData: CertificationGuide;
  bankData: Question[];
  examData: PracticeExam;
}

export default function ExamPage({ certData: cert, bankData, examData }: ExamPageProps): JSX.Element {
  return (
    <Layout title={`Practice exam ${examData.number} - ${cert.name}`} description={`Timed practice exam ${examData.number} for the ${cert.name} (${cert.code}) certification.`}>
      <Head><meta name="robots" content="noindex" /></Head>
      <main className={`container ${styles.page}`}>
        <CertHeader cert={cert} section="exam" title={`${cert.name}: Practice exam ${examData.number}`} />
        <BrowserOnly fallback={<p>Loading the exam...</p>}>
          {() => <Exam cert={cert} bank={bankData} exam={examData} />}
        </BrowserOnly>
      </main>
    </Layout>
  );
}
