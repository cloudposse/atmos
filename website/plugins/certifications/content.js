/**
 * Reads certifications/<slug>/ folders into the data the certification pages need.
 * Pure Node (fs + yaml), so it is unit-tested without Docusaurus. See docs/prd/atmos-certifications.md, section 3.2.
 */
const fs = require('fs');
const path = require('path');
const YAML = require('yaml');
const { validateBank, validateCertification } = require('./validate');

/** Whether draft certifications are shown: always in development, and in builds that opt in (PR previews). */
function showDrafts(env = process.env) {
  return env.ATMOS_SHOW_DRAFT_CERTIFICATIONS === 'true' || env.NODE_ENV !== 'production';
}

/** Read a file if it exists. */
function readOptional(file) {
  return fs.existsSync(file) ? fs.readFileSync(file, 'utf8') : null;
}

/** Remove the leading "# Title" line of a markdown page: the page renders its own title. */
function stripTitle(markdown) {
  if (!markdown) return '';
  return markdown.replace(/^\s*#\s+[^\n]*\n+/, '');
}

/** The source label of practice exam k, as cert_bank.py writes it. */
function examSource(k) {
  return `Practice Exam ${String(k).padStart(2, '0')}`;
}

/**
 * Load and validate every certification under sourceDir.
 * Returns {certifications, errors, warnings}. Every certification is validated, including drafts that are
 * not shown, so that a broken draft still fails the build.
 */
function loadCertifications(sourceDir, { includeDrafts = showDrafts() } = {}) {
  const errors = [];
  const warnings = [];
  const certifications = [];
  if (!fs.existsSync(sourceDir)) return { certifications, errors, warnings };

  const folders = fs.readdirSync(sourceDir, { withFileTypes: true })
    .filter((e) => e.isDirectory() && fs.existsSync(path.join(sourceDir, e.name, 'certification.yaml')))
    .map((e) => e.name)
    .sort();

  for (const folder of folders) {
    const dir = path.join(sourceDir, folder);
    let meta;
    try {
      meta = YAML.parse(fs.readFileSync(path.join(dir, 'certification.yaml'), 'utf8'));
    } catch (err) {
      errors.push(`${folder}/certification.yaml: ${err.message}`);
      continue;
    }
    const metaErrors = validateCertification(meta, folder);
    errors.push(...metaErrors);
    if (metaErrors.length) continue;

    const bankText = readOptional(path.join(dir, 'questions.json'));
    let bank = [];
    if (bankText === null) {
      if (meta.status !== 'draft') errors.push(`${folder}: questions.json is missing`);
    } else {
      try {
        bank = JSON.parse(bankText);
      } catch (err) {
        errors.push(`${folder}/questions.json: ${err.message}`);
        continue;
      }
      const publishedText = readOptional(path.join(dir, 'published-ids.json'));
      const result = validateBank(bank, meta, folder, {
        fixtureExists: (name) => fs.existsSync(path.join(dir, 'fixtures', name)),
        publishedIds: publishedText ? JSON.parse(publishedText) : [],
      });
      errors.push(...result.errors);
      warnings.push(...result.warnings);
    }

    if (meta.status === 'draft' && !includeDrafts) continue;
    certifications.push({
      meta,
      bank,
      studyNotes: stripTitle(readOptional(path.join(dir, 'study-notes.md'))),
      resources: stripTitle(readOptional(path.join(dir, 'resources.md'))),
    });
  }
  certifications.sort((a, b) => a.meta.order - b.meta.order || a.meta.slug.localeCompare(b.meta.slug));
  return { certifications, errors, warnings };
}

/** The practice exams that have questions, as [{number, source, count}]. */
function practiceExams(meta, bank) {
  const exams = [];
  for (let k = 1; k <= meta.exam.practice_exams; k += 1) {
    const source = examSource(k);
    const count = bank.filter((q) => q.source === source).length;
    if (count > 0) exams.push({ number: k, source, count });
  }
  return exams;
}

/** The card data of a certification: facts only, never questions. */
function summarize({ meta, bank }, routeBasePath) {
  return {
    slug: meta.slug,
    name: meta.name,
    code: meta.code,
    level: meta.level,
    wave: meta.wave,
    status: meta.status,
    order: meta.order,
    summary: meta.summary,
    atmosVersion: meta.atmos_version,
    edition: meta.edition,
    factsDate: meta.facts_date,
    exam: {
      questions: meta.exam.questions,
      minutes: meta.exam.minutes,
      passMark: meta.exam.pass_mark,
      practiceExams: meta.exam.practice_exams,
      supplementary: meta.exam.supplementary,
    },
    domains: meta.domains.map((d) => ({ id: d.id, name: d.name, weight: d.weight })),
    questionCount: bank.length,
    path: `${routeBasePath}/${meta.slug}`,
  };
}

/** The exam guide data of a certification (summary plus objectives and the rest of the facts). */
function guideData(cert, routeBasePath) {
  const { meta, bank } = cert;
  return {
    ...summarize(cert, routeBasePath),
    prerequisites: meta.prerequisites || [],
    recommended: meta.recommended || [],
    successor: meta.successor || null,
    domains: meta.domains.map((d) => ({
      id: d.id,
      name: d.name,
      weight: d.weight,
      objectives: d.objectives.map((o) => ({ id: String(o.id), text: o.text, docs: o.docs || [] })),
    })),
    practiceExams: practiceExams(meta, bank),
    hasStudyNotes: Boolean(cert.studyNotes),
    hasResources: Boolean(cert.resources),
  };
}

/**
 * Internal links (markdown links to "/..." routes) in a bank's questions, options and explanations, as
 * [{id, route}]. Questions render only in the browser, so the build's own link checker never sees them; the plugin
 * checks these against the built routes in postBuild instead.
 */
function bankLinks(bank) {
  const links = [];
  const pattern = /\]\((\/[^)\s#?]*)[^)]*\)/g;
  for (const q of bank) {
    const texts = [q.question, q.explanation, ...(Array.isArray(q.options) ? q.options : [])];
    for (const text of texts) {
      if (typeof text !== 'string') continue;
      for (const match of text.matchAll(pattern)) links.push({ id: q.id, route: match[1] });
    }
  }
  return links;
}

/** The bank links whose route is not built. Trailing slashes are ignored. */
function brokenBankLinks(links, routesPaths) {
  const norm = (r) => (r.length > 1 ? r.replace(/\/+$/, '') : r);
  const built = new Set(routesPaths.map(norm));
  return links.filter((l) => !built.has(norm(l.route)));
}

module.exports = {
  bankLinks,
  brokenBankLinks,
  examSource,
  guideData,
  loadCertifications,
  practiceExams,
  showDrafts,
  stripTitle,
  summarize,
};
