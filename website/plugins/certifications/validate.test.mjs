import assert from 'node:assert/strict';
import test from 'node:test';
import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';
import { bank, meta, question } from './testdata.mjs';

const require = createRequire(import.meta.url);
const { REQUIRED_CERT_FIELDS, REQUIRED_EXAM_FIELDS, REQUIRED_QUESTION_FIELDS, validateBank, validateCertification } = require('./validate.js');
const here = path.dirname(fileURLToPath(import.meta.url));
const schemaDir = path.resolve(here, '..', '..', '..', 'certifications', 'schema');
const readSchema = (name) => JSON.parse(fs.readFileSync(path.join(schemaDir, name), 'utf8'));

test('required fields match the JSON schemas', () => {
  const cert = readSchema('certification.schema.json');
  const questions = readSchema('questions.schema.json');
  assert.deepEqual([...cert.required].sort(), [...REQUIRED_CERT_FIELDS].sort());
  assert.deepEqual([...cert.properties.exam.required].sort(), [...REQUIRED_EXAM_FIELDS].sort());
  assert.deepEqual([...questions.items.required].sort(), [...REQUIRED_QUESTION_FIELDS].sort());
});

test('a valid certification and bank have no errors', () => {
  assert.deepEqual(validateCertification(meta(), 'sample-cert'), []);
  const fixtures = new Set(['q0001']);
  const b = bank();
  b[0].fixture = 'q0001';
  const r = validateBank(b, meta(), 'sample-cert', { fixtureExists: (n) => fixtures.has(n) });
  assert.deepEqual(r, { errors: [], warnings: [] });
});

test('certification metadata errors', () => {
  const errs = (m, folder = 'sample-cert') => validateCertification(m, folder).join('\n');
  assert.match(errs(meta(), 'other-folder'), /must be lowercase-kebab and equal the folder name/);
  assert.match(errs(meta({ code: 'smp1' })), /code "smp1" must look like ACA-001/);
  assert.match(errs(meta({ level: 'expert' })), /level must be one of/);
  assert.match(errs(meta({ edition: 202612 })), /edition must be a quoted string/);
  assert.match(errs(meta({ summary: '' })), /missing summary/);
  assert.match(errs(meta({ status: 'retired' })), /needs successor/);
  const d = meta().domains;
  assert.match(errs(meta({ domains: [{ ...d[0], weight: 50 }, d[1]] })), /add up to 90, not 100/);
  assert.match(errs(meta({ domains: [{ ...d[0], objectives: [{ id: '2.1', text: 'x' }] }, d[1]] })), /must start with its domain id 1/);
  assert.match(errs(meta({ domains: [{ ...d[0], objectives: [{ id: '1.1', text: 'x', docs: ['stacks'] }] }, d[1]] })), /must be a site route/);
  assert.deepEqual(validateCertification([], 'x'), ['x/certification.yaml: not a YAML mapping']);
});

test('question errors', () => {
  const errs = (q, m = meta()) => validateBank([q], m, 'sample-cert', { fixtureExists: () => false }).errors.join('\n');
  assert.match(errs(question(1, { options: ['A. a', 'B. b', 'C. c'] })), /needs 4 to 6 options/);
  assert.match(errs(question(1, { options: ['A. a', 'B. b', 'C. c', 'X. d'] })), /option 4 must start with "D. "/);
  assert.match(errs(question(1, { correctAnswers: ['B', 'C'] })), /multiSelect is false but there are 2/);
  assert.match(errs(question(1, { correctAnswers: ['B', 'C'], multiSelect: true })), /2 correct answer\(s\) need 5 options/);
  assert.match(errs(question(1, { correctAnswers: ['E'] })), /correct answer "E" has no option/);
  assert.match(errs(question(1, { objective: '9.9' })), /objective 9.9 is not defined/);
  assert.match(errs(question(1, { domain: 2 })), /domain 2 does not match objective 1.1/);
  assert.match(errs(question(1, { fixture: 'q0001' })), /fixtures\/q0001\/ does not exist/);
  assert.match(errs(question(1, { fixture: 'q1' })), /must look like q0017/);
  assert.match(errs(question(1, { explanation: 'Because — two.' })), /em dash/);
  assert.match(errs(question(1, { source: 'Exam 1' })), /is not "Practice Exam NN"/);
  const { explanation, ...missing } = question(1);
  assert.match(errs(missing), /missing explanation/);
});

test('bank-level rules: duplicate ids, published ids, counts', () => {
  const r = validateBank([question(1), question(1)], meta(), 'sample-cert', { publishedIds: [1, 7] });
  assert.match(r.errors.join('\n'), /id 1 is used twice/);
  assert.match(r.errors.join('\n'), /published id 7 is missing/);
  const short = validateBank([question(1)], meta(), 'sample-cert');
  assert.match(short.errors.join('\n'), /Practice Exam 01 has 1 questions, expected 2/);
});

test('drafts only warn on counts; ids must fall in their source range', () => {
  const draft = meta({ status: 'draft' });
  const r = validateBank([question(1)], draft, 'sample-cert');
  assert.deepEqual(r.errors, []);
  assert.match(r.warnings.join('\n'), /expected 2/);
  // Exam size 2, 1 practice exam: Practice Exam 01 is 1..2, supplementary starts at 3.
  assert.match(validateBank([question(3)], draft, 'sample-cert').errors.join('\n'), /id 3 is outside the range of Practice Exam 01 \(1..2\)/);
  assert.deepEqual(validateBank([question(3, { source: 'Supplementary Questions' })], draft, 'sample-cert').errors, []);
  assert.match(validateBank([question(1, { source: 'Supplementary Questions' })], draft, 'sample-cert').errors.join('\n'), /outside the range of Supplementary Questions/);
});
