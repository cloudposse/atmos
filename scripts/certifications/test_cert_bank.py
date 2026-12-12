"""Tests for cert_bank.py (stdlib unittest).

Run: python3 -I -m unittest discover -s scripts/certifications -p 'test_*.py' -v
"""
import contextlib
import io
import json
import os
import tempfile
import unittest

import cert_bank

YAML = """slug: {slug}   # must match the folder name
name: Demo
code: DEMO-001
status: {status}
exam:
  questions: {exam}
  minutes: 10
  pass_mark: 700
  practice_exams: 1
  supplementary: 1
domains:
  - id: 1
    name: Stacks
    weight: {w1}
    objectives:
      - id: "1.1"
        text: Predict the merged value.
        docs: [/stacks]
  - id: 2
    name: CLI
    weight: {w2}
    objectives:
      - id: "2.1"
        text: Pick the command.
      - id: "2.2"
        text: Pick the flag.
"""

Q_MERGE = """### Question {n}
{tag}
{extra}
Which value does the stack get{suffix}?

- a) The imported value
- **b) The value set in the stack itself** <-
- c) An error about the duplicate key
- d) The first value that was defined

> **Explanation:** The stack is merged after its imports, so its own value wins. Imported values do not win,
> duplicates are merged rather than rejected, and a later value overrides an earlier one.

---
"""

Q_MULTI = """### Question {n}
{tag}

Which TWO commands print the merged configuration{suffix}? (Select TWO)

- **a) `atmos describe component`** <-
- b) `atmos vendor pull`
- **c) `atmos describe stacks`** <-
- d) `atmos list workflows`
- e) `atmos validate component`

> **Explanation:** Both describe commands print merged configuration. Vendoring downloads sources, listing
> workflows reads workflow files, and validating checks a component without printing it.

---
"""

Q_FLAG = """### Question {n}
{tag}

Which flag selects the stack?

- a) `--component`
- b) `--file`
- c) `--query`
- **d) `-s`** <-

> **Explanation:** The stack flag is `-s`. The other flags select a component, a file and a query.

---
"""


def run(*argv):
    """Run cert_bank.main and return (exit code, stdout)."""
    out = io.StringIO()
    with contextlib.redirect_stdout(out):
        code = cert_bank.main(['cert_bank.py', *argv])
    return code, out.getvalue()


class CertBankTest(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.root = self._tmp.name

    def tearDown(self):
        self._tmp.cleanup()

    def make(self, slug='demo', exam_qs=None, supp=None, yaml=True, w1=50, w2=50, fixtures=(), yaml_slug=None,
             status='beta', exam_size=None):
        """Create a certification folder. exam_qs and supp are lists of rendered question blocks."""
        d = os.path.join(self.root, slug)
        os.makedirs(d)
        if exam_qs is None:
            exam_qs = [Q_MERGE.format(n=1, tag='<!-- objective: 1.1 fixture: q0001 -->',
                                      extra='<!-- VERIFY: re-check the merge order -->', suffix=''),
                       Q_MULTI.format(n=2, tag='<!-- objective: 2.1 -->', suffix='')]
        if supp is None:
            supp = [Q_FLAG.format(n=1, tag='<!-- objective: 2.2 -->')]
        if yaml:
            with open(os.path.join(d, 'certification.yaml'), 'w', encoding='utf-8') as fh:
                fh.write(YAML.format(slug=yaml_slug or slug, exam=exam_size or len(exam_qs), w1=w1, w2=w2, status=status))
        with open(os.path.join(d, 'practice-exam-01.md'), 'w', encoding='utf-8') as fh:
            fh.write('# Demo - Practice Exam 1\n\n---\n\n' + ''.join(exam_qs))
        with open(os.path.join(d, 'supplementary-questions.md'), 'w', encoding='utf-8') as fh:
            fh.write('# Demo - Supplementary\n\n' + ''.join(supp))
        for name, question in fixtures:
            fdir = os.path.join(d, 'fixtures', name)
            os.makedirs(fdir)
            with open(os.path.join(fdir, 'verify.yaml'), 'w', encoding='utf-8') as fh:
                fh.write(f'question: {question}\nchecks: []\n')
        return d

    def test_convert_writes_tags_and_strips_comments(self):
        d = self.make(fixtures=[('q0001', 1)])
        out = os.path.join(self.root, 'questions.json')
        code, text = run('convert', d, '--out', out)
        self.assertEqual(code, 0, text)
        bank = json.load(open(out, encoding='utf-8'))
        self.assertEqual([q['id'] for q in bank], [1, 2, 3])
        self.assertEqual((bank[0]['domain'], bank[0]['objective'], bank[0]['fixture']), (1, '1.1', 'q0001'))
        self.assertEqual((bank[1]['domain'], bank[1]['objective']), (2, '2.1'))
        self.assertNotIn('fixture', bank[1])
        self.assertEqual((bank[2]['domain'], bank[2]['objective'], bank[2]['source']),
                         (2, '2.2', 'Supplementary Questions'))
        self.assertEqual(bank[0]['question'], 'Which value does the stack get?')
        self.assertNotIn('<!--', bank[0]['question'])
        self.assertIn('VERIFY practice-exam-01.md Q1 (id 1): VERIFY: re-check the merge order', text)

    def test_export_round_trips_tags(self):
        d = self.make(fixtures=[('q0001', 1)])
        out = os.path.join(self.root, 'questions.json')
        self.assertEqual(run('convert', d, '--out', out)[0], 0)
        dest = os.path.join(self.root, 'exported')
        code, text = run('export', out, dest, '--title', 'Demo (DEMO-001)')
        self.assertEqual(code, 0, text)
        self.assertIn('RESULT OK (round-trip exact)', text)
        exam = open(os.path.join(dest, 'practice-exam-01.md'), encoding='utf-8').read()
        self.assertIn('### Question 1\n<!-- objective: 1.1 fixture: q0001 -->\n', exam)
        self.assertIn('### Question 2\n<!-- objective: 2.1 -->\n', exam)

    def test_fixture_errors(self):
        exam = [Q_MERGE.format(n=1, tag='<!-- objective: 1.1 fixture: q0002 -->', extra='', suffix=''),
                Q_MULTI.format(n=2, tag='<!-- objective: 2.1 fixture: q0002 -->', suffix='')]
        d = self.make(exam_qs=exam, fixtures=[('q0002', 7)])
        code, text = run('check', d)
        self.assertEqual(code, 1)
        self.assertIn('Q1 (id 1): fixture q0002 does not match the question id (use q0001)', text)
        self.assertIn('Q2 (id 2): fixtures/q0002/verify.yaml says question 7', text)

    def test_missing_fixture_folder(self):
        d = self.make()  # Q1 names fixture q0001, but no fixtures/ folder exists.
        code, text = run('check', d)
        self.assertEqual(code, 1)
        self.assertIn('fixture folder fixtures/q0001/ does not exist', text)

    def test_tag_errors_with_certification_yaml(self):
        exam = [Q_MERGE.format(n=1, tag='', extra='', suffix=''),
                Q_MULTI.format(n=2, tag='<!-- objective: 9.9 -->', suffix='')]
        supp = [Q_FLAG.format(n=1, tag='<!-- objective 2.2 -->')]
        d = self.make(exam_qs=exam, supp=supp)
        code, text = run('check', d)
        self.assertEqual(code, 1)
        self.assertIn('Q1 (id 1): missing objective tag', text)
        self.assertIn('Q2 (id 2): objective 9.9 is not defined in certification.yaml', text)
        self.assertIn('supplementary-questions.md Q1: malformed objective tag', text)

    def test_untagged_without_yaml_only_warns(self):
        exam = [Q_MERGE.format(n=1, tag='', extra='', suffix=''),
                Q_MULTI.format(n=2, tag='', suffix='')]
        supp = [Q_FLAG.format(n=1, tag='')]
        d = self.make(exam_qs=exam, supp=supp, yaml=False)
        code, text = run('check', d, '--exam', '2', '--supp', '1')
        self.assertEqual(code, 0, text)
        self.assertIn('WARN  3 of 3 questions have no objective tag', text)

    def test_yaml_errors(self):
        d = self.make(slug='demo', yaml_slug='other', w1=40, w2=40, fixtures=[('q0001', 1)])
        code, text = run('check', d)
        self.assertEqual(code, 1)
        self.assertIn('certification.yaml: domain weights add up to 80, not 100', text)
        self.assertIn("certification.yaml: slug 'other' does not match the folder name 'demo'", text)

    def test_counts_default_from_yaml(self):
        d = self.make(fixtures=[('q0001', 1)])
        with open(os.path.join(d, 'certification.yaml'), encoding='utf-8') as fh:
            meta = fh.read()
        with open(os.path.join(d, 'certification.yaml'), 'w', encoding='utf-8') as fh:
            fh.write(meta.replace('questions: 2', 'questions: 3'))
        code, text = run('check', d)
        self.assertEqual(code, 1)
        self.assertIn('practice-exam-01.md: 2 questions, expected 3', text)

    def test_draft_allows_partial_counts_until_strict(self):
        d = self.make(status='draft', exam_size=60, fixtures=[('q0001', 1)])
        code, text = run('check', d)
        self.assertEqual(code, 0, text)
        self.assertIn('TARGET practice-exam-01.md: 2 questions, expected 60', text)
        out = os.path.join(self.root, 'questions.json')
        self.assertEqual(run('convert', d, '--out', out)[0], 0)
        self.assertEqual(len(json.load(open(out, encoding='utf-8'))), 3)
        self.assertEqual(run('check', d, '--strict')[0], 1)

    def test_domain_weights_and_coverage_fail_only_with_strict(self):
        exam = [Q_MERGE.format(n=1, tag='<!-- objective: 1.1 -->', extra='', suffix=''),
                Q_MERGE.format(n=2, tag='<!-- objective: 1.1 -->', extra='', suffix=' after the override'),
                Q_MERGE.format(n=3, tag='<!-- objective: 1.1 -->', extra='', suffix=' in production'),
                Q_MERGE.format(n=4, tag='<!-- objective: 1.1 -->', extra='', suffix=' in staging')]
        d = self.make(exam_qs=exam)
        code, text = run('check', d)
        self.assertEqual(code, 0, text)
        self.assertIn('TARGET practice-exam-01.md: domain 2 has 0 questions; weight 50% of 4 = 2.0', text)
        self.assertIn('TARGET objectives no practice exam covers: 2.1, 2.2', text)
        code, _ = run('check', d, '--strict')
        self.assertEqual(code, 1)

    def test_ids_follow_the_exam_number_when_files_are_missing(self):
        # Only practice exam 02 exists: its question 1 is still id exam_size + 1, so its fixture keeps its final name.
        d = self.make(exam_qs=[Q_MERGE.format(n=1, tag='<!-- objective: 1.1 fixture: q0003 -->', extra='', suffix=''),
                               Q_MULTI.format(n=2, tag='<!-- objective: 2.1 -->', suffix='')],
                      fixtures=[('q0003', 3)], status='draft')
        os.rename(os.path.join(d, 'practice-exam-01.md'), os.path.join(d, 'practice-exam-02.md'))
        code, text = run('check', d)
        self.assertEqual(code, 1, text)
        self.assertIn('practice-exam-02.md: the certification has 1 practice exams', text)
        yml = os.path.join(d, 'certification.yaml')
        with open(yml, encoding='utf-8') as fh:
            meta = fh.read().replace('practice_exams: 1', 'practice_exams: 2')
        with open(yml, 'w', encoding='utf-8') as fh:
            fh.write(meta)
        code, text = run('check', d)
        self.assertEqual(code, 0, text)
        out = os.path.join(self.root, 'bank.json')
        self.assertEqual(run('convert', d, '--out', out)[0], 0)
        ids = [q['id'] for q in json.load(open(out, encoding='utf-8'))]
        self.assertEqual(ids, [3, 4, 5])  # exam 02 questions 1-2 (2 + n), then supplementary question 1 (2 exams of 2 -> 4 + 1)

    def test_help_and_missing_folder(self):
        code, text = run('check', '--help')
        self.assertEqual(code, 0)
        self.assertIn('Usage', text)
        code, text = run('check', os.path.join(self.root, 'nope'))
        self.assertEqual(code, 2)
        self.assertIn('not a certification folder', text)


if __name__ == '__main__':
    unittest.main()
