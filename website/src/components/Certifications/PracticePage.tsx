/**
 * Practice mode: one question at a time with filters, optional option shuffling, the explanation right after
 * grading, and progress saved after each answer. Questions render only in the browser (BrowserOnly), so crawlers see
 * no answers; the page is also noindex.
 */
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import Layout from '@theme/Layout';
import Head from '@docusaurus/Head';
import BrowserOnly from '@docusaurus/BrowserOnly';
import CertHeader from './CertHeader';
import QuestionView from './QuestionView';
import { isComplete, isCorrect, letterAt, positionForKey, toggleSelection } from './grading.mjs';
import { shuffleOrder } from './shuffle.mjs';
import { browserStorage, loadProgress, recordPractice, saveProgress } from './storage.mjs';
import { filterQuestions, sourcesOf } from './practice.mjs';
import { capture, practiceSession } from './analytics.mjs';
import type { CertificationGuide, Question } from './types';
import styles from './styles.module.css';

interface Filters {
  domain: string;
  source: string;
  mode: string;
}

function Practice({ cert, bank }: { cert: CertificationGuide; bank: Question[] }): JSX.Element {
  const storage = useMemo(() => browserStorage(), []);
  const [progress, setProgress] = useState(() => loadProgress(storage, cert.slug));
  const progressRef = useRef(progress);
  progressRef.current = progress;

  const [filters, setFilters] = useState<Filters>({ domain: 'all', source: 'all', mode: 'all' });
  const [shuffle, setShuffle] = useState(false);
  // The question list is fixed when the filters change, so answering does not move questions out from under the user.
  const [list, setList] = useState<Question[]>(() => filterQuestions(bank, filters, progress));
  const [index, setIndex] = useState(0);
  const [selected, setSelected] = useState<string[]>([]);
  const [graded, setGraded] = useState(false);
  const [seed] = useState(() => Math.floor(Math.random() * 2 ** 31));
  const answeredThisVisit = useRef(0);

  useEffect(() => {
    setList(filterQuestions(bank, filters, progressRef.current));
    setIndex(0);
    setSelected([]);
    setGraded(false);
  }, [bank, filters]);

  // One anonymous practice-session event per visit, when the user leaves.
  useEffect(() => {
    let sent = false;
    const send = () => {
      if (sent) return;
      sent = true;
      capture(window, practiceSession(cert, answeredThisVisit.current));
    };
    window.addEventListener('pagehide', send);
    return () => {
      window.removeEventListener('pagehide', send);
      send();
    };
  }, [cert]);

  const question = list[index];
  const order = useMemo(
    () => (question ? shuffleOrder(question.options.length, seed + question.id, shuffle) : []),
    [question, seed, shuffle],
  );

  const grade = useCallback((q: Question, answer: string[]) => {
    const correct = isCorrect(q, answer);
    const next = recordPractice(progressRef.current, q.id, answer, correct);
    setProgress(next);
    saveProgress(storage, cert.slug, next);
    answeredThisVisit.current += 1;
    setGraded(true);
  }, [storage, cert.slug]);

  const toggle = useCallback((letter: string) => {
    if (!question || graded) return;
    const next = toggleSelection(question, selected, letter);
    setSelected(next);
    if (!question.multiSelect) grade(question, next);
  }, [question, graded, selected, grade]);

  const goTo = useCallback((i: number) => {
    setIndex(i);
    setSelected([]);
    setGraded(false);
  }, []);

  const primaryAction = useCallback(() => {
    if (!question) return;
    if (graded) {
      if (index < list.length - 1) goTo(index + 1);
    } else if (question.multiSelect && isComplete(question, selected)) {
      grade(question, selected);
    }
  }, [question, graded, index, list.length, selected, goTo, grade]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement;
      if (target && ['SELECT', 'TEXTAREA', 'BUTTON'].includes(target.tagName)) return;
      if (target && target.tagName === 'INPUT' && (target as HTMLInputElement).type === 'text') return;
      if (e.key === 'Enter') {
        e.preventDefault();
        primaryAction();
        return;
      }
      const position = question ? positionForKey(e.key, order.length) : -1;
      if (position >= 0) toggle(letterAt(order[position]));
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [question, order, toggle, primaryAction]);

  const setFilter = (key: keyof Filters) => (e: React.ChangeEvent<HTMLSelectElement>) => setFilters({ ...filters, [key]: e.target.value });

  return (
    <div>
      <div className={styles.filters}>
        <label>
          Domain
          <select value={filters.domain} onChange={setFilter('domain')}>
            <option value="all">All domains</option>
            {cert.domains.map((d) => <option key={d.id} value={String(d.id)}>{d.id}. {d.name}</option>)}
          </select>
        </label>
        <label>
          Source
          <select value={filters.source} onChange={setFilter('source')}>
            <option value="all">All questions</option>
            {sourcesOf(bank).map((s) => <option key={s} value={s}>{s}</option>)}
          </select>
        </label>
        <label>
          Show
          <select value={filters.mode} onChange={setFilter('mode')}>
            <option value="all">All</option>
            <option value="unanswered">Only unanswered</option>
            <option value="missed">Only missed</option>
          </select>
        </label>
        <label className={styles.checkboxLabel}>
          <input type="checkbox" checked={shuffle} onChange={(e) => setShuffle(e.target.checked)} /> Shuffle options
        </label>
      </div>

      {!question && <p className={styles.notice}>No questions match these filters.</p>}
      {question && (
        <>
          <QuestionView
            question={question}
            order={order}
            selected={selected}
            onToggle={toggle}
            revealed={graded}
            correct={graded ? isCorrect(question, selected) : undefined}
            heading={`Question ${index + 1} of ${list.length}`}
            certCode={cert.code}
          />
          <div className={styles.actions}>
            <button type="button" className="button button--secondary" disabled={index === 0} onClick={() => goTo(index - 1)}>Previous</button>
            {!graded && question.multiSelect && (
              <button type="button" className="button button--primary" disabled={!isComplete(question, selected)} onClick={primaryAction}>
                Check answer
              </button>
            )}
            {graded && index < list.length - 1 && (
              <button type="button" className="button button--primary" onClick={primaryAction}>Next question</button>
            )}
            {graded && index === list.length - 1 && <span className={styles.muted}>End of this set.</span>}
          </div>
          <p className={styles.hint}>Keys: 1-{order.length} pick an option, Enter checks the answer or moves on.</p>
        </>
      )}
    </div>
  );
}

export default function PracticePage({ certData: cert, bankData }: { certData: CertificationGuide; bankData: Question[] }): JSX.Element {
  return (
    <Layout title={`Practice - ${cert.name}`} description={`Practice questions for the ${cert.name} (${cert.code}) certification.`}>
      <Head><meta name="robots" content="noindex" /></Head>
      <main className={`container ${styles.page}`}>
        <CertHeader cert={cert} section="practice" title={`${cert.name}: Practice`} />
        <BrowserOnly fallback={<p>Loading practice questions...</p>}>
          {() => <Practice cert={cert} bank={bankData} />}
        </BrowserOnly>
      </main>
    </Layout>
  );
}
