/** Shared builders for the certifications plugin tests. */
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

export function meta(overrides = {}) {
  return {
    slug: 'sample-cert',
    name: 'Sample Certification',
    code: 'SMP-001',
    level: 'associate',
    wave: 1,
    status: 'live',
    order: 10,
    summary: 'A sample.',
    atmos_version: 'v1.236.x',
    edition: '2026-12',
    facts_date: '2026-12-11',
    exam: { questions: 2, minutes: 4, pass_mark: 700, practice_exams: 1, supplementary: 1 },
    domains: [
      { id: 1, name: 'One', weight: 60, objectives: [{ id: '1.1', text: 'First.', docs: ['/stacks'] }] },
      { id: 2, name: 'Two', weight: 40, objectives: [{ id: '2.1', text: 'Second.' }] },
    ],
    ...overrides,
  };
}

export function question(id, overrides = {}) {
  return {
    id,
    question: `Question ${id}?`,
    options: ['A. one', 'B. two', 'C. three', 'D. four'],
    correctAnswers: ['B'],
    multiSelect: false,
    explanation: 'Because two.',
    source: 'Practice Exam 01',
    domain: 1,
    objective: '1.1',
    ...overrides,
  };
}

export function bank() {
  return [question(1), question(2, { domain: 2, objective: '2.1' }), question(3, { source: 'Supplementary Questions' })];
}

/** Write certifications into a temp dir: [{meta, bank, files: {name: text}}]. Returns the dir. */
export function writeTree(certs) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'certs-'));
  for (const c of certs) {
    const d = path.join(dir, c.meta.slug);
    fs.mkdirSync(d, { recursive: true });
    fs.writeFileSync(path.join(d, 'certification.yaml'), JSON.stringify(c.meta));
    if (c.bank) fs.writeFileSync(path.join(d, 'questions.json'), JSON.stringify(c.bank));
    for (const [name, text] of Object.entries(c.files || {})) fs.writeFileSync(path.join(d, name), text);
  }
  return dir;
}
