/**
 * Exam scoring (docs/prd/atmos-certifications.md, sections 1.4 and 3.4).
 *
 * The score is round(correct / total * 1000). There is no item-response scaling, so it is never called a scaled score.
 */
import { isCorrect } from './grading.mjs';

/** A domain is weak when the user answered less than this share of its questions correctly. */
export const WEAK_DOMAIN_PERCENT = 70;

/** Score out of 1000. */
export function scoreOf(correct, total) {
  if (!total) return 0;
  return Math.round((correct / total) * 1000);
}

/**
 * Score an exam.
 * questions: the exam's questions; answers: {questionId: [letters]}; domains: [{id, name, weight}].
 */
export function scoreExam(questions, answers, passMark, domains) {
  const byDomain = new Map(domains.map((d) => [d.id, { ...d, correct: 0, total: 0 }]));
  let correct = 0;
  for (const q of questions) {
    const ok = isCorrect(q, answers[q.id] || []);
    if (ok) correct += 1;
    const d = byDomain.get(q.domain);
    if (d) {
      d.total += 1;
      if (ok) d.correct += 1;
    }
  }
  const score = scoreOf(correct, questions.length);
  const perDomain = [...byDomain.values()]
    .filter((d) => d.total > 0)
    .map((d) => ({ ...d, percent: Math.round((d.correct / d.total) * 100) }));
  return {
    correct,
    total: questions.length,
    score,
    passMark,
    passed: score >= passMark,
    perDomain,
    weakDomains: perDomain.filter((d) => d.percent < WEAK_DOMAIN_PERCENT).map((d) => d.id),
  };
}

/** The score range reported to analytics instead of the exact score. */
export function scoreBand(score) {
  if (score < 500) return '0-499';
  if (score >= 900) return '900-1000';
  const low = Math.floor(score / 100) * 100;
  return `${low}-${low + 99}`;
}

/** Remaining time in whole seconds, never negative. */
export function remainingSeconds(deadline, now) {
  return Math.max(0, Math.ceil((deadline - now) / 1000));
}

/** Format seconds as h:mm:ss or m:ss. */
export function formatDuration(seconds) {
  const h = Math.floor(seconds / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  const s = seconds % 60;
  const pad = (n) => String(n).padStart(2, '0');
  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`;
}

/**
 * The time of an exam with count questions. A full exam gets the certification's minutes; a shorter one (a draft or
 * a partial practice exam) gets a proportional share, at least one minute.
 */
export function examMinutes(minutes, fullCount, count) {
  if (!fullCount || count >= fullCount) return minutes;
  return Math.max(1, Math.ceil((minutes * count) / fullCount));
}
