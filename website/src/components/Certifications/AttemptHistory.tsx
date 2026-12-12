/** Browser-only attempt history and practice progress, with a reset button. Reads localStorage after mount. */
import React, { useEffect, useState } from 'react';
import { browserStorage, emptyProgress, loadProgress, practiceStats, resetProgress } from './storage.mjs';
import type { CertificationGuide } from './types';
import styles from './styles.module.css';

export default function AttemptHistory({ cert }: { cert: CertificationGuide }): JSX.Element | null {
  const [progress, setProgress] = useState(emptyProgress());
  const [loaded, setLoaded] = useState(false);

  useEffect(() => {
    setProgress(loadProgress(browserStorage(), cert.slug));
    setLoaded(true);
  }, [cert.slug]);

  if (!loaded) return null;
  // Stored answers are keyed by permanent question id; the total is the current bank size.
  const stats = { ...practiceStats(progress, Object.keys(progress.practice)), total: cert.questionCount };
  const hasData = progress.attempts.length > 0 || stats.answered > 0 || Object.keys(progress.inProgress).length > 0;
  if (!hasData) return null;

  const reset = () => {
    if (!window.confirm('Remove your practice answers and exam attempts for this certification from this browser?')) return;
    resetProgress(browserStorage(), cert.slug);
    setProgress(emptyProgress());
  };

  return (
    <section className={styles.history}>
      <h2>Your progress</h2>
      {stats.answered > 0 && (
        <p>Practice: {stats.answered} of {stats.total} questions answered, {stats.correct} correct.</p>
      )}
      {progress.attempts.length > 0 && (
        <table className={styles.table}>
          <thead><tr><th>Date</th><th>Exam</th><th>Score</th><th>Result</th></tr></thead>
          <tbody>
            {[...progress.attempts].reverse().map((a) => (
              <tr key={`${a.date}-${a.exam}`}>
                <td>{new Date(a.date).toLocaleDateString()}</td>
                <td>Practice exam {a.exam}</td>
                <td>{a.score} / 1000</td>
                <td>{a.passed ? 'Passed' : 'Not passed'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <p className={styles.muted}>Stored only in this browser.</p>
      <button type="button" className="button button--sm button--outline button--danger" onClick={reset}>Reset progress</button>
    </section>
  );
}
