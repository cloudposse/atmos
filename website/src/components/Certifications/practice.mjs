/**
 * Practice mode filters (docs/prd/atmos-certifications.md, section 3.4): by domain, by source, and only unanswered
 * or only missed questions. "all" means no filter.
 */

export const MODES = ['all', 'unanswered', 'missed'];

/** The questions matching the filters, in bank order. */
export function filterQuestions(bank, { domain = 'all', source = 'all', mode = 'all' } = {}, progress = { practice: {} }) {
  return bank.filter((q) => {
    if (domain !== 'all' && String(q.domain) !== String(domain)) return false;
    if (source !== 'all' && q.source !== source) return false;
    const entry = progress.practice[q.id];
    if (mode === 'unanswered' && entry) return false;
    if (mode === 'missed' && (!entry || entry.correct)) return false;
    return true;
  });
}

/** The distinct sources of a bank, practice exams first, in order. */
export function sourcesOf(bank) {
  return [...new Set(bank.map((q) => q.source))].sort((a, b) => {
    const pa = a.startsWith('Practice Exam') ? 0 : 1;
    const pb = b.startsWith('Practice Exam') ? 0 : 1;
    return pa - pb || a.localeCompare(b);
  });
}
