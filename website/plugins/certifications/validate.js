/**
 * Structural validation of a certification: certification.yaml and questions.json.
 *
 * Runs inside the plugin's loadContent, so the website build fails on a malformed bank.
 * It checks structure only. Quality targets (answer-length cue, letter spread) belong to
 * scripts/certifications/cert_bank.py check --strict. See docs/prd/atmos-certifications.md, section 4.1.
 */

const LEVELS = ['associate', 'professional', 'specialty'];
const STATUSES = ['draft', 'beta', 'live', 'retired'];
const LETTERS = 'ABCDEF';
const SLUG = /^[a-z0-9]+(-[a-z0-9]+)*$/;
const CODE = /^[A-Z]+(-[A-Z0-9]+)*-[0-9]{3}$/;
const SOURCE = /^(Practice Exam [0-9]{2}|Supplementary Questions)$/;

// Required keys, kept in step with certifications/schema/*.schema.json (validate.test.mjs compares them).
const REQUIRED_CERT_FIELDS = [
  'slug', 'name', 'code', 'level', 'wave', 'status', 'order', 'summary',
  'atmos_version', 'edition', 'facts_date', 'exam', 'domains',
];
const REQUIRED_EXAM_FIELDS = ['questions', 'minutes', 'pass_mark', 'practice_exams', 'supplementary'];
const REQUIRED_QUESTION_FIELDS = [
  'id', 'question', 'options', 'correctAnswers', 'multiSelect', 'explanation', 'source', 'domain', 'objective',
];

// Characters the authoring rules ban from every bank (ASCII punctuation only).
const BANNED = {
  '—': 'em dash', '–': 'en dash', '―': 'horizontal bar', '−': 'minus sign',
  '·': 'middot', '…': 'ellipsis', '‘': 'curly quote', '’': 'curly quote',
  '“': 'curly quote', '”': 'curly quote', ' ': 'no-break space',
  '→': 'arrow', '←': 'arrow', '⇒': 'arrow',
};

const isInt = (v) => Number.isInteger(v);
const isText = (v) => typeof v === 'string' && v.trim() !== '';

/** Validate certification.yaml (already parsed). Returns a list of error strings. */
function validateCertification(meta, folder) {
  const errors = [];
  const where = `${folder}/certification.yaml`;
  if (!meta || typeof meta !== 'object' || Array.isArray(meta)) {
    return [`${where}: not a YAML mapping`];
  }
  for (const key of REQUIRED_CERT_FIELDS) {
    if (meta[key] === undefined || meta[key] === null || meta[key] === '') errors.push(`${where}: missing ${key}`);
  }
  if (meta.slug !== undefined && (!SLUG.test(String(meta.slug)) || meta.slug !== folder)) {
    errors.push(`${where}: slug ${JSON.stringify(meta.slug)} must be lowercase-kebab and equal the folder name ${JSON.stringify(folder)}`);
  }
  if (meta.code !== undefined && !CODE.test(String(meta.code))) errors.push(`${where}: code ${JSON.stringify(meta.code)} must look like ACA-001`);
  if (meta.level !== undefined && !LEVELS.includes(meta.level)) errors.push(`${where}: level must be one of ${LEVELS.join(', ')}`);
  if (meta.status !== undefined && !STATUSES.includes(meta.status)) errors.push(`${where}: status must be one of ${STATUSES.join(', ')}`);
  for (const key of ['wave', 'order']) {
    if (meta[key] !== undefined && !isInt(meta[key])) errors.push(`${where}: ${key} must be an integer`);
  }
  for (const key of ['edition', 'facts_date']) {
    if (meta[key] !== undefined && typeof meta[key] !== 'string') errors.push(`${where}: ${key} must be a quoted string`);
  }
  if (meta.status === 'retired' && !('successor' in meta)) errors.push(`${where}: a retired certification needs successor (a slug or null)`);
  errors.push(...validateExam(meta.exam, where));
  errors.push(...validateDomains(meta.domains, where));
  return errors;
}

function validateExam(exam, where) {
  if (!exam || typeof exam !== 'object') return [];
  const errors = [];
  for (const key of REQUIRED_EXAM_FIELDS) {
    if (!isInt(exam[key])) errors.push(`${where}: exam.${key} must be an integer`);
  }
  if (isInt(exam.pass_mark) && (exam.pass_mark < 1 || exam.pass_mark > 1000)) errors.push(`${where}: exam.pass_mark must be 1-1000`);
  return errors;
}

function validateDomains(domains, where) {
  if (domains === undefined) return [];
  if (!Array.isArray(domains) || domains.length === 0) return [`${where}: domains must be a non-empty list`];
  const errors = [];
  const ids = new Set();
  const objectiveIds = new Set();
  let total = 0;
  for (const d of domains) {
    if (!isInt(d.id) || ids.has(d.id)) errors.push(`${where}: domain id ${JSON.stringify(d.id)} must be a unique integer`);
    ids.add(d.id);
    if (!isText(d.name)) errors.push(`${where}: domain ${d.id} needs a name`);
    if (!isInt(d.weight) || d.weight < 1) errors.push(`${where}: domain ${d.id} needs an integer weight`);
    else total += d.weight;
    if (!Array.isArray(d.objectives) || d.objectives.length === 0) {
      errors.push(`${where}: domain ${d.id} needs objectives`);
      continue;
    }
    for (const o of d.objectives) {
      const id = String(o.id);
      if (!new RegExp(`^${d.id}\\.[0-9]+$`).test(id)) errors.push(`${where}: objective ${id} must start with its domain id ${d.id}`);
      if (objectiveIds.has(id)) errors.push(`${where}: objective ${id} is defined twice`);
      objectiveIds.add(id);
      if (!isText(o.text)) errors.push(`${where}: objective ${id} needs text`);
      for (const route of o.docs || []) {
        if (typeof route !== 'string' || !route.startsWith('/')) errors.push(`${where}: objective ${id} docs entry ${JSON.stringify(route)} must be a site route starting with /`);
      }
    }
  }
  if (total !== 100) errors.push(`${where}: domain weights add up to ${total}, not 100`);
  return errors;
}

/**
 * Validate a question bank against its certification.
 * options.fixtureExists(name) reports whether fixtures/<name>/ exists.
 * options.publishedIds lists ids that were published and must never disappear.
 * Returns {errors, warnings}.
 */
function validateBank(questions, meta, folder, options = {}) {
  const errors = [];
  const warnings = [];
  const where = `${folder}/questions.json`;
  if (!Array.isArray(questions)) return { errors: [`${where}: must be a JSON array`], warnings };

  const objectives = new Map();
  for (const d of meta.domains || []) for (const o of d.objectives || []) objectives.set(String(o.id), d.id);
  const draft = meta.status === 'draft';

  const ids = new Set();
  questions.forEach((q, i) => {
    errors.push(...validateQuestion(q, i, where, objectives, options));
    if (isInt(q.id)) {
      if (ids.has(q.id)) errors.push(`${where}: id ${q.id} is used twice`);
      ids.add(q.id);
    }
  });

  // Ids come from the source: question n of practice exam K is (K - 1) * N + n; supplementary question n is
  // practice_exams * N + n (scripts/certifications/cert_bank.py question_id).
  const exam = meta.exam || {};
  if (isInt(exam.questions) && isInt(exam.practice_exams)) {
    for (const q of questions) {
      if (!isInt(q.id) || typeof q.source !== 'string') continue;
      const m = /^Practice Exam ([0-9]{2})$/.exec(q.source);
      const low = m ? (Number(m[1]) - 1) * exam.questions : exam.practice_exams * exam.questions;
      const high = m ? Number(m[1]) * exam.questions : Infinity;
      if (q.id <= low || q.id > high) errors.push(`${where}: id ${q.id} is outside the range of ${q.source} (${low + 1}..${high === Infinity ? '' : high})`);
    }
  }
  for (const id of options.publishedIds || []) {
    if (!ids.has(id)) errors.push(`${where}: published id ${id} is missing (published ids are never deleted)`);
  }

  const counts = countBySource(questions);
  for (const [source, n] of counts) {
    const want = source === 'Supplementary Questions' ? exam.supplementary : exam.questions;
    if (isInt(want) && n !== want) {
      (draft ? warnings : errors).push(`${where}: ${source} has ${n} questions, expected ${want}`);
    }
  }
  if (!draft) {
    for (let k = 1; k <= (exam.practice_exams || 0); k += 1) {
      const source = `Practice Exam ${String(k).padStart(2, '0')}`;
      if (!counts.has(source)) errors.push(`${where}: ${source} has no questions`);
    }
  }
  return { errors, warnings };
}

function validateQuestion(q, i, where, objectives, options) {
  const at = `${where} [${i}] (id ${q && q.id})`;
  if (!q || typeof q !== 'object') return [`${at}: not an object`];
  const errors = [];
  for (const key of REQUIRED_QUESTION_FIELDS) {
    if (q[key] === undefined) errors.push(`${at}: missing ${key}`);
  }
  if (!isInt(q.id) || q.id < 1) errors.push(`${at}: id must be a positive integer`);
  if (!isText(q.question)) errors.push(`${at}: empty question`);
  if (!isText(q.explanation)) errors.push(`${at}: empty explanation`);
  if (q.source !== undefined && !SOURCE.test(q.source)) errors.push(`${at}: source ${JSON.stringify(q.source)} is not "Practice Exam NN" or "Supplementary Questions"`);
  errors.push(...validateOptions(q, at));
  if (q.objective !== undefined) {
    const domain = objectives.get(String(q.objective));
    if (domain === undefined) errors.push(`${at}: objective ${q.objective} is not defined in certification.yaml`);
    else if (q.domain !== domain) errors.push(`${at}: domain ${q.domain} does not match objective ${q.objective}`);
  }
  if (q.fixture !== undefined) {
    if (!/^q[0-9]{4}$/.test(q.fixture)) errors.push(`${at}: fixture ${JSON.stringify(q.fixture)} must look like q0017`);
    else if (options.fixtureExists && !options.fixtureExists(q.fixture)) errors.push(`${at}: fixtures/${q.fixture}/ does not exist`);
  }
  for (const text of [q.question, q.explanation, ...(Array.isArray(q.options) ? q.options : [])]) {
    const bad = typeof text === 'string' && Object.keys(BANNED).find((ch) => text.includes(ch));
    if (bad) {
      errors.push(`${at}: non-ASCII punctuation (${BANNED[bad]})`);
      break;
    }
  }
  return errors;
}

function validateOptions(q, at) {
  const errors = [];
  if (!Array.isArray(q.options) || q.options.length < 4 || q.options.length > 6) {
    return [`${at}: needs 4 to 6 options`];
  }
  q.options.forEach((o, j) => {
    if (typeof o !== 'string' || !o.startsWith(`${LETTERS[j]}. `)) errors.push(`${at}: option ${j + 1} must start with "${LETTERS[j]}. "`);
  });
  const answers = Array.isArray(q.correctAnswers) ? q.correctAnswers : [];
  if (answers.length === 0) errors.push(`${at}: needs at least one correct answer`);
  if (new Set(answers).size !== answers.length) errors.push(`${at}: correctAnswers has duplicates`);
  for (const letter of answers) {
    const index = LETTERS.indexOf(letter);
    if (index < 0 || index >= q.options.length) errors.push(`${at}: correct answer ${JSON.stringify(letter)} has no option`);
  }
  if (typeof q.multiSelect === 'boolean' && q.multiSelect !== (answers.length > 1)) {
    errors.push(`${at}: multiSelect is ${q.multiSelect} but there are ${answers.length} correct answers`);
  }
  const wantOptions = { 1: 4, 2: 5, 3: 6 }[answers.length];
  if (wantOptions && q.options.length !== wantOptions) {
    errors.push(`${at}: ${answers.length} correct answer(s) need ${wantOptions} options, found ${q.options.length}`);
  }
  return errors;
}

function countBySource(questions) {
  const counts = new Map();
  for (const q of questions) counts.set(q.source, (counts.get(q.source) || 0) + 1);
  return counts;
}

module.exports = {
  BANNED,
  REQUIRED_CERT_FIELDS,
  REQUIRED_EXAM_FIELDS,
  REQUIRED_QUESTION_FIELDS,
  validateBank,
  validateCertification,
};
