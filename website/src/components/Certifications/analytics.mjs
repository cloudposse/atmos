/**
 * Anonymous aggregate analytics for the certification pages (docs/prd/atmos-certifications.md, section 3.4).
 *
 * Events go through the site's existing PostHog integration (window.posthog, loaded by posthog-docusaurus).
 * Never sent: answers, selected options, question ids, exact scores, time per question, or anything the user types.
 * Every call is a no-op when PostHog is not loaded, and never throws.
 */
import { scoreBand } from './scoring.mjs';

/** The only properties each event may carry. analytics.test.mjs enforces this list. */
export const ALLOWED_PROPERTIES = {
  certification_exam_started: ['slug', 'code', 'exam'],
  certification_exam_completed: ['slug', 'code', 'exam', 'score_band', 'passed', 'timed_out', 'weak_domains'],
  certification_practice_session: ['slug', 'code', 'answered_count_band'],
};

/** The answered-count range reported for a practice session. */
export function answeredCountBand(count) {
  if (count >= 50) return '50+';
  if (count >= 10) return '10-49';
  return '1-9';
}

export function examStarted(cert, exam) {
  return { event: 'certification_exam_started', properties: { slug: cert.slug, code: cert.code, exam } };
}

export function examCompleted(cert, exam, result, timedOut) {
  return {
    event: 'certification_exam_completed',
    properties: {
      slug: cert.slug,
      code: cert.code,
      exam,
      score_band: scoreBand(result.score),
      passed: result.passed,
      timed_out: Boolean(timedOut),
      weak_domains: [...result.weakDomains],
    },
  };
}

/** A practice session event, or null when nothing was answered (nothing is sent then). */
export function practiceSession(cert, answeredCount) {
  if (answeredCount < 1) return null;
  return {
    event: 'certification_practice_session',
    properties: { slug: cert.slug, code: cert.code, answered_count_band: answeredCountBand(answeredCount) },
  };
}

/** Send an event through PostHog when it is loaded. Returns whether it was sent. */
export function capture(win, payload) {
  try {
    if (!payload || !win || !win.posthog || typeof win.posthog.capture !== 'function') return false;
    const allowed = ALLOWED_PROPERTIES[payload.event];
    if (!allowed) return false;
    const properties = {};
    for (const key of allowed) {
      if (key in payload.properties) properties[key] = payload.properties[key];
    }
    win.posthog.capture(payload.event, properties);
    return true;
  } catch {
    return false;
  }
}
