/**
 * Browser-only progress storage (docs/prd/atmos-certifications.md, section 3.4).
 *
 * Progress is kept in localStorage under a versioned key per certification and never leaves the browser. Question ids
 * are permanent, so stored answers stay valid when a question is fixed in place. Every function takes the storage
 * object as a parameter (window.localStorage in the browser), so the module is testable and safe during SSR.
 */

export const STORAGE_VERSION = 1;

/** The localStorage key of a certification. */
export function storageKey(slug) {
  return `atmos-certifications:v${STORAGE_VERSION}:${slug}`;
}

/** An empty progress record. */
export function emptyProgress() {
  return { practice: {}, attempts: [], inProgress: {} };
}

/** Read the progress of a certification. Missing, unreadable or malformed data yields empty progress. */
export function loadProgress(storage, slug) {
  try {
    const raw = storage ? storage.getItem(storageKey(slug)) : null;
    if (!raw) return emptyProgress();
    const data = JSON.parse(raw);
    if (!data || typeof data !== 'object' || Array.isArray(data)) return emptyProgress();
    return {
      practice: isObject(data.practice) ? data.practice : {},
      attempts: Array.isArray(data.attempts) ? data.attempts : [],
      inProgress: isObject(data.inProgress) ? data.inProgress : {},
    };
  } catch {
    return emptyProgress();
  }
}

/** Write the progress of a certification. Failures (quota, private mode) are ignored. */
export function saveProgress(storage, slug, progress) {
  try {
    if (storage) storage.setItem(storageKey(slug), JSON.stringify(progress));
    return true;
  } catch {
    return false;
  }
}

/** Remove all progress of a certification. */
export function resetProgress(storage, slug) {
  try {
    if (storage) storage.removeItem(storageKey(slug));
  } catch {
    // Ignore: nothing to reset.
  }
}

/** Record a practice answer. Returns the new progress. */
export function recordPractice(progress, questionId, selected, correct, now = new Date()) {
  return {
    ...progress,
    practice: { ...progress.practice, [questionId]: { selected, correct, at: now.toISOString() } },
  };
}

/** Record a finished exam attempt and clear its in-progress state. Returns the new progress. */
export function recordAttempt(progress, exam, result, now = new Date()) {
  const inProgress = { ...progress.inProgress };
  delete inProgress[exam];
  const attempt = {
    exam,
    date: now.toISOString(),
    score: result.score,
    passed: result.passed,
    perDomain: result.perDomain.map((d) => ({ id: d.id, correct: d.correct, total: d.total })),
  };
  return { ...progress, inProgress, attempts: [...progress.attempts, attempt] };
}

/** Practice statistics for a set of question ids. */
export function practiceStats(progress, ids) {
  let answered = 0;
  let correct = 0;
  for (const id of ids) {
    const entry = progress.practice[id];
    if (entry) {
      answered += 1;
      if (entry.correct) correct += 1;
    }
  }
  return { answered, correct, total: ids.length };
}

/** The browser's localStorage, or null during SSR or when access is blocked. */
export function browserStorage() {
  try {
    return typeof window !== 'undefined' && window.localStorage ? window.localStorage : null;
  } catch {
    return null;
  }
}

function isObject(v) {
  return v !== null && typeof v === 'object' && !Array.isArray(v);
}
