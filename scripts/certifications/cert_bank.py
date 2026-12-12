#!/usr/bin/env python3
"""Check and convert a certification question set (markdown -> questions.json).

Usage (Python 3 stdlib only; run with -I):
  python3 -I cert_bank.py check   <cert-dir> [--exam N] [--supp N] [--strict]
  python3 -I cert_bank.py convert <cert-dir> --out <questions.json> [--exam N] [--supp N]
  python3 -I cert_bank.py stats   <bank.json> [<bank.json> ...]
  python3 -I cert_bank.py export  <bank.json> <cert-dir> [--title "<Cert name> (<CODE>)"]

<cert-dir> is a certification folder (certifications/<slug>/ in the Atmos repository) with
practice-exam-NN.md and supplementary-questions.md in the authoring format. The program, the
folder layout and the bank schema are defined in docs/prd/atmos-certifications.md; the question
format and the quality targets are in the maintainers' authoring guide.

Tests: python3 -I -m unittest discover -s scripts/certifications -p 'test_*.py' -v

check    parses every file, reports format errors, counts, multi-select share, the
         answer-length cue and the correct-letter distribution. Exit code 1 on any error;
         with --strict also when a quality target is missed.
convert  runs the same checks and writes the JSON only when there are no errors. It never
         reorders options: the JSON is an exact copy of the markdown, so the markdown stays
         the source of truth and can be re-converted at any time (for a NEW bank only).
stats    measures an existing JSON bank (length cue + letter balance), e.g. a shipped one.
export   writes the canonical markdown files of <cert-dir> FROM a shipped JSON bank (one file
         per `source`: practice-exam-NN.md, supplementary-questions.md, <name>-questions.md).
         Used after a fix to a SHIPPED bank (the fix flow), where the JSON is the truth:
         it keeps each file's preamble (the text before the first question), rewrites the
         questions in the canonical format, regenerates the Answer Key, and then re-parses the
         result and fails if it does not round-trip to the same questions.

Objective tags (PRD docs/prd/atmos-certifications.md, section 2.3): the line right after each
question heading carries

  <!-- objective: 2.3 -->                  or
  <!-- objective: 2.3 fixture: q0017 -->

convert writes them as "domain" (2), "objective" ("2.3") and "fixture" ("q0017"); export writes
them back. Other HTML comment lines in the question part (for example <!-- VERIFY: reason -->)
are never copied into the question text; VERIFY markers are listed by check.

When <cert-dir> has a certification.yaml (PRD section 2.2), check and convert also:
  - require an objective tag on every question, defined in certification.yaml (ERROR);
  - require a fixture tag to name the question's own id (q + 4-digit id) and an existing
    fixtures/<fixture>/ folder; when fixtures/<fixture>/verify.yaml has "question: N", N must be
    the id (ERROR);
  - take --exam and --supp from exam.questions and exam.supplementary when not given;
  - with status: draft, report a file whose question count differs as TARGET instead of ERROR,
    so that partly written exams can be checked and converted for preview builds;
  - report as TARGET (fails with --strict): a practice exam whose count for a domain is more than
    one question away from the domain weight, and objectives no practice exam covers (once all
    exam.practice_exams files exist).
certification.yaml is read with a small line-based reader for the PRD 2.2 shape (stdlib only).
"""
import json
import os
import re
import sys
from collections import Counter

LET = 'ABCDEFGH'
WORDS = {'two': 2, 'three': 3, 'four': 4, '2': 2, '3': 3, '4': 4}

# Quality targets: answer-length cue plus letter balance (authoring guide, section 6).
T_LONGEST_MAX = 40.0      # % of single-answer Qs where the correct option is strictly the longest
T_LONGEST_MIN = 15.0      # below this, "never the longest" becomes a cue too
T_STRONG_MAX = 10.0       # % of single-answer Qs where correct >= 1.5x every wrong option
T_MULTI_KLONG_MAX = 25.0  # % of multi-select Qs where the correct set = the k longest options
T_SHORTEST_MAX = 40.0     # % where the correct option is strictly the shortest
T_LETTER_MIN, T_LETTER_MAX = 15.0, 35.0  # each of A-D among 4-option single-answer Qs

QHEAD = re.compile(r'^#{2,4}\s*Question\s+(\d+)\s*$', re.M)
OPT = re.compile(r'^-\s+(\*\*)?([a-h])\)\s?(.*)$')
MARK = re.compile(r'\s*(<-|←)\s*$')
SELECT = re.compile(r'\s*\*?\(\s*(?:Select|Choose)\s+(TWO|THREE|FOUR|two|three|four|2|3|4)\s*\)\*?')
BANNED = {
    '—': 'em dash', '–': 'en dash', '―': 'horizontal bar', '−': 'minus sign',
    '·': 'middot', '…': 'ellipsis', '‘': 'smart quote', '’': 'smart quote',
    '“': 'smart quote', '”': 'smart quote', ' ': 'no-break space',
    '→': 'arrow', '←': 'arrow', '⇒': 'arrow',
}
TAG = re.compile(r'^\s*<!--\s*objective:\s*(\d+)\.(\d+)(?:\s+fixture:\s*(q\d{4}))?\s*-->\s*$')
COMMENT = re.compile(r'^\s*<!--.*-->\s*$')
LETTER_REF = re.compile(r'\b(?:[Oo]ptions?|[Aa]nswers?|[Cc]hoices?)\s+\(?[A-H]\b|\(\s*[A-H]\s*\)')


def read_text(path):
    with open(path, encoding='utf-8') as fh:
        return fh.read()


def read_json(path):
    with open(path, encoding='utf-8') as fh:
        return json.load(fh)


def files_of(cert_dir):
    names = sorted(f for f in os.listdir(cert_dir) if re.fullmatch(r'practice-exam-\d{2}\.md', f))
    if os.path.exists(os.path.join(cert_dir, 'supplementary-questions.md')):
        names.append('supplementary-questions.md')
    names += sorted(f for f in os.listdir(cert_dir)
                    if re.fullmatch(r'[a-z0-9-]+-questions\.md', f) and f != 'supplementary-questions.md')
    return names


def source_name(fname):
    m = re.fullmatch(r'practice-exam-(\d{2})\.md', fname)
    if m:
        return f'Practice Exam {m.group(1)}'
    return 'Supplementary Questions' if fname == 'supplementary-questions.md' else fname


def file_for_source(src):
    """Map a JSON `source` value (both shipped conventions) to its markdown file name."""
    m = re.fullmatch(r'(?:Practice Exam|practice-exam-)\s*0?(\d+)(?:\.md)?', src.strip())
    if m:
        return f'practice-exam-{int(m.group(1)):02d}.md'
    if src.strip().lower() in ('supplementary questions', 'supplementary-questions.md'):
        return 'supplementary-questions.md'
    base = re.sub(r'[^a-z0-9]+', '-', src.strip().lower().removesuffix('.md')).strip('-')
    return base + ('.md' if base.endswith('-questions') else '-questions.md')


SELECT_WORD = {2: 'TWO', 3: 'THREE', 4: 'FOUR'}


def render_question(n, q):
    """One question in the canonical markdown format."""
    stem = SELECT.sub('', q['question']).rstrip()  # some shipped stems still carry the marker
    k = len(q['correctAnswers'])
    if q.get('multiSelect') and k in SELECT_WORD:
        stem += f' (Select {SELECT_WORD[k]})'
    out = [f'### Question {n}']
    if q.get('objective'):
        out.append(f'<!-- objective: {q["objective"]}' + (f' fixture: {q["fixture"]}' if q.get('fixture') else '') + ' -->')
    out += ['', stem, '']
    for i, o in enumerate(q['options']):
        letter = LET[i].lower()
        body = re.sub(r'^[A-H]\.\s?', '', o)
        lines = body.split('\n')
        correct = LET[i] in q['correctAnswers']
        if len(lines) == 1 and not body.startswith('```'):
            out.append(f'- **{letter}) {body}** <-' if correct else f'- {letter}) {body}')
        else:
            first = lines[0] if not body.startswith('```') else ''
            if correct:
                out.append(f'- **{letter})** <-')
                out.extend(lines)
            else:
                out.append(f'- {letter}) {first}'.rstrip())
                out.extend(lines[1:] if first else lines)
    out.append('')
    out.extend(('> ' + l) if l else '>' for l in f'**Explanation:** {q["explanation"].strip()}'.split('\n'))
    out += ['', '---', '']
    return '\n'.join(out)


def export(bank_path, cert_dir, title):
    bank = read_json(bank_path)
    groups = {}
    for q in bank:
        groups.setdefault(file_for_source(q.get('source', 'Supplementary Questions')), []).append(q)
    os.makedirs(cert_dir, exist_ok=True)
    problems, data_notes = [], []
    for fname, qs in groups.items():
        path = os.path.join(cert_dir, fname)
        preamble = ''
        if os.path.exists(path):
            text = read_text(path)
            m = QHEAD.search(text)
            preamble = text[:m.start()] if m else ''
        if not preamble.strip():
            label = source_name(fname).replace('-questions.md', '').replace('-', ' ').title() \
                if fname.endswith('-questions.md') and fname != 'supplementary-questions.md' else source_name(fname)
            preamble = (f'# {title or "Practice questions"} - {label}\n\n'
                        '> **Instructions:** Choose the best answer for each question. Questions marked '
                        '(Select TWO) require two answers. Correct answers are in **bold** and marked with <-.\n\n---\n\n')
        body = ''.join(render_question(i + 1, q) for i, q in enumerate(qs))
        key = '## Answer Key\n\n| Question | Answer |\n|---|---|\n' + ''.join(
            f'| {i + 1} | {", ".join(q["correctAnswers"])} |\n' for i, q in enumerate(qs))
        with open(path, 'w', encoding='utf-8') as fh:
            fh.write(preamble.rstrip() + '\n\n' + body + '\n' + key)
        # round-trip: re-parse the file and compare with the JSON
        text = read_text(path)
        heads = list(QHEAD.finditer(text))
        errs, warns = [], []
        for j, h in enumerate(heads):
            end = heads[j + 1].start() if j + 1 < len(heads) else len(text)
            p = parse_block(int(h.group(1)), text[h.end():end], f'{fname} Q{h.group(1)}', errs, warns)
            src = qs[j] if j < len(qs) else None
            if not p or not src:
                continue
            norm = {
                'question': lambda v: SELECT.sub('', v).strip(),
                'options': lambda v: [re.sub(r'^([A-H])\.\s*', r'\1. ', o).strip().rstrip('.') for o in v],
                'correctAnswers': sorted,
            }
            for fld in ('question', 'options', 'correctAnswers', 'multiSelect', 'explanation'):
                f_ = norm.get(fld, lambda v: v)
                if f_(p[fld]) != f_(src[fld]):
                    problems.append(f'{fname} Q{j + 1} (id {src["id"]}): {fld} does not round-trip')
            for fld in ('objective', 'fixture'):
                if p.get(fld) != src.get(fld):
                    problems.append(f'{fname} Q{j + 1} (id {src["id"]}): {fld} does not round-trip')
            # shipped-data quirks worth fixing in the JSON (reported, not fatal)
            if SELECT.search(src['question']):
                data_notes.append(f'id {src["id"]}: stem still contains the (Select N) marker')
            for o in src['options']:
                if re.search(r'[^.]\.$', o.strip()) and '```' not in o:
                    data_notes.append(f'id {src["id"]}: option ends with a period: {o[:50]!r}')
        if len(heads) != len(qs):
            problems.append(f'{fname}: wrote {len(qs)} questions, parsed {len(heads)}')
        problems += [e for e in errs if 'leftover **' not in e]
        data_notes += [f'{e} (markdown bold inside the JSON option text)' for e in errs if 'leftover **' in e]
        print(f'wrote {path}: {len(qs)} questions')
    for d_ in data_notes[:15]:
        print('DATA ', d_)
    if len(data_notes) > 15:
        print(f'DATA  ... {len(data_notes) - 15} more ({len(data_notes)} shipped-data quirks in total)')
    for p_ in problems[:40]:
        print('ERROR', p_)
    print('RESULT', 'FAIL' if problems else 'OK (round-trip exact)')
    return 1 if problems else 0


def parse_answer_key(text):
    """Return {number: set(letters)} from the '## Answer Key' tables, if present."""
    key = {}
    m = re.search(r'^##\s*Answer Key\s*$', text, re.M)
    if not m:
        return key
    for row in text[m.end():].splitlines():
        cells = [c.strip() for c in row.strip().strip('|').split('|')]
        for i in range(0, len(cells) - 1, 2):
            if cells[i].isdigit() and re.fullmatch(r'[A-Ha-h](\s*,\s*[A-Ha-h])*', cells[i + 1] or ''):
                key[int(cells[i])] = {x.strip().upper() for x in cells[i + 1].split(',')}
    return key


def parse_block(num, block, where, errors, warnings):
    """Parse one '### Question N' block. Returns a dict or None."""
    block = re.split(r'^---\s*$|^##\s', block, maxsplit=1, flags=re.M)[0]
    lines = block.split('\n')
    q_lines, opts, expl_lines = [], [], []
    state = 'q'
    in_fence = False
    objective = fixture = None
    verify = []
    for line in lines:
        if line.strip().startswith('```'):
            in_fence = not in_fence
        if state == 'q' and not in_fence and COMMENT.match(line):
            tag = TAG.match(line)
            if tag:
                if objective:
                    errors.append(f'{where}: more than one objective tag')
                objective, fixture = f'{tag.group(1)}.{tag.group(2)}', tag.group(3)
            elif re.search(r'objective|fixture', line, re.I):
                errors.append(f'{where}: malformed objective tag {line.strip()!r} '
                              '(write <!-- objective: X.Y --> or <!-- objective: X.Y fixture: q0017 -->)')
            elif re.search(r'VERIFY', line):
                verify.append(re.sub(r'^\s*<!--\s*|\s*-->\s*$', '', line))
            continue
        if state in ('q', 'opt') and not in_fence and OPT.match(line):
            state = 'opt'
            opts.append([line])
            continue
        if not in_fence and re.match(r'^>\s*\*\*Explanation', line):
            state = 'expl'
        if state == 'q':
            q_lines.append(line)
        elif state == 'opt':
            if not in_fence and line.strip() == '' and opts and not opts[-1][-1].strip().startswith('```') \
                    and len(opts[-1]) == 1:
                continue
            opts[-1].append(line)
        else:
            expl_lines.append(line)

    question = '\n'.join(q_lines).strip()
    if not question:
        errors.append(f'{where}: empty question text')
    n_select = None
    m = SELECT.search(question)
    if m:
        n_select = WORDS[m.group(1).lower()]
        question = SELECT.sub('', question).strip()

    options, correct = [], []
    for i, ol in enumerate(opts):
        first = OPT.match(ol[0])
        bold, letter, rest = bool(first.group(1)), first.group(2).upper(), first.group(3).rstrip()
        # The bold and the marker live on the option's first line ("**b) text** <-", or "**b)** <-"
        # followed by a code fence for a code option).
        inner = re.search(r'\s*(<-|←)\s*\*\*$', rest)
        if bold and inner:  # legacy "**b) text <-**": marker inside the bold
            warnings.append(f'{where} option {letter}: marker inside the bold; write **b) text** <-')
            rest = rest[:inner.start()] + '** <-'
        marked = bool(MARK.search(rest))
        rest = MARK.sub('', rest).rstrip()
        if bold:
            if not rest.endswith('**'):
                errors.append(f'{where} option {letter}: bold opened but not closed before the marker')
            rest = rest[:-2] if rest.endswith('**') else rest
        body = '\n'.join([rest] + ol[1:]).strip()
        if not marked and MARK.search(body):  # marker at the very end of a multi-line option
            marked = True
            body = MARK.sub('', body).rstrip()
        if marked != bold:
            errors.append(f'{where} option {letter}: a correct option needs BOTH bold and the <- marker')
        if letter != LET[i]:
            errors.append(f'{where}: option letters out of order (got {letter}, expected {LET[i]})')
        body = body.strip()
        if '**' in body or '<-' in body or '←' in body:
            errors.append(f'{where} option {letter}: leftover ** or arrow in the option text (answer leak)')
        if re.search(r'[^.]\.$', body) and '```' not in body:
            warnings.append(f'{where} option {letter}: trailing period (removed on convert)')
            body = body[:-1]
        if not body:
            errors.append(f'{where} option {letter}: empty option')
        options.append(f'{letter}. {body}')
        if marked:
            correct.append(letter)

    expl = '\n'.join(re.sub(r'^>\s?', '', l) for l in expl_lines).strip()
    expl = re.sub(r'^\*\*Explanation:?\*\*:?\s*', '', expl).strip()
    if not expl:
        errors.append(f'{where}: missing explanation (> **Explanation:** ...)')
    elif LETTER_REF.search(expl):
        warnings.append(f'{where}: explanation cites option letters; name the option content instead')

    if len(options) < 4:
        errors.append(f'{where}: {len(options)} options (need 4, or 5 for Select TWO / 6 for Select THREE)')
    if not correct:
        errors.append(f'{where}: no correct option marked')
    multi = n_select is not None
    if multi and len(correct) != n_select:
        errors.append(f'{where}: says Select {n_select} but marks {len(correct)} correct options')
    if not multi and len(correct) > 1:
        errors.append(f'{where}: {len(correct)} correct options but no "(Select TWO)" in the question')
    if multi and len(options) < len(correct) + 3:
        warnings.append(f'{where}: Select {n_select} with only {len(options)} options (use {n_select + 3})')
    for text in [question, expl] + options:
        for ch, name in BANNED.items():
            if ch in text:
                errors.append(f'{where}: non-ASCII punctuation ({name})')
                break
    return dict(num=num, question=question, options=options, correctAnswers=correct,
                multiSelect=multi, explanation=expl, objective=objective, fixture=fixture,
                domain=int(objective.split('.')[0]) if objective else None, verify=verify)


def question_id(fname, num, exam_n, n_exams):
    """The permanent bank id: question n of practice exam K is (K - 1) * N + n, and supplementary question n is
    n_exams * N + n (guide section 5.4). Computed from the file, so a partly written set keeps its final ids."""
    m = re.fullmatch(r'practice-exam-(\d{2})\.md', fname)
    if m:
        return (int(m.group(1)) - 1) * exam_n + num
    return n_exams * exam_n + num


def load_set(cert_dir, exam_n, supp_n, draft=False, n_exams=4):
    errors, warnings, misses, out = [], [], [], []
    names = files_of(cert_dir)
    if not names:
        errors.append(f'{cert_dir}: no practice-exam-NN.md / supplementary-questions.md files')
    seen = {}
    for fname in names:
        text = read_text(os.path.join(cert_dir, fname))
        parts = QHEAD.split(text)
        key = parse_answer_key(text)
        qs = []
        for i in range(1, len(parts), 2):
            num = int(parts[i])
            where = f'{fname} Q{num}'
            q = parse_block(num, parts[i + 1], where, errors, warnings)
            if q:
                qs.append(q)
                if key and num in key and key[num] != set(q['correctAnswers']):
                    errors.append(f'{where}: answer key says {sorted(key[num])}, marked {q["correctAnswers"]}')
                norm = re.sub(r'\W+', ' ', q['question'].lower()).strip()
                if norm in seen:
                    errors.append(f'{where}: duplicate of {seen[norm]}')
                seen[norm] = where
        nums = [q['num'] for q in qs]
        if nums != list(range(1, len(nums) + 1)):
            errors.append(f'{fname}: question numbers are not 1..{len(nums)} in order')
        if key and len(key) != len(qs):
            warnings.append(f'{fname}: answer key has {len(key)} rows, file has {len(qs)} questions')
        want = supp_n if fname.startswith('supplementary') else exam_n
        if want and len(qs) != want:
            # A draft may hold partly written files: the count is a TARGET (fails with --strict) until it is final.
            (misses if draft else errors).append(f'{fname}: {len(qs)} questions, expected {want}')
        for q in qs:
            q['source'] = source_name(fname)
            q['file'] = fname
        out.extend(qs)
    for fname in names:
        m = re.fullmatch(r'practice-exam-(\d{2})\.md', fname)
        if m and exam_n and not 1 <= int(m.group(1)) <= n_exams:
            errors.append(f'{fname}: the certification has {n_exams} practice exams (exam.practice_exams)')
    ids = {}
    for i, q in enumerate(out):
        # Without an exam size (no certification.yaml and no --exam), ids run 1..N in file order.
        q['id'] = question_id(q['file'], q['num'], exam_n, n_exams) if exam_n else i + 1
        where = f'{q["file"]} Q{q["num"]}'
        if q['id'] in ids:
            errors.append(f'{where}: id {q["id"]} is also {ids[q["id"]]}')
        ids[q['id']] = where
    return out, errors, warnings, misses


def read_meta(cert_dir):
    """Read the parts of certification.yaml that check needs. Returns (meta or None, errors)."""
    path = os.path.join(cert_dir, 'certification.yaml')
    if not os.path.exists(path):
        return None, []
    errors = []
    meta = dict(slug=None, status=None, exam={}, domains={}, objectives={})
    section = None
    dom = None
    for raw in read_text(path).splitlines():
        line = re.sub(r'\s+#.*$', '', raw.rstrip())
        if not line.strip() or line.lstrip().startswith('#'):
            continue
        top = re.match(r'^([a-z_]+):\s*(.*)$', line)
        if top:
            section = top.group(1)
            if section in ('slug', 'status'):
                meta[section] = top.group(2).strip().strip('"\'')
            continue
        if section == 'exam':
            m = re.match(r'^\s+(questions|supplementary|practice_exams):\s*(\d+)\s*$', line)
            if m:
                meta['exam'][m.group(1)] = int(m.group(2))
        elif section == 'domains':
            m = re.match(r'^\s*-\s+id:\s*["\']?([0-9.]+)["\']?\s*$', line)
            if m and re.fullmatch(r'\d+', m.group(1)):
                dom = int(m.group(1))
                if dom in meta['domains']:
                    errors.append(f'certification.yaml: domain {dom} defined twice')
                meta['domains'][dom] = None
            elif m and re.fullmatch(r'\d+\.\d+', m.group(1)):
                oid = m.group(1)
                if dom is None or oid.split('.')[0] != str(dom):
                    errors.append(f'certification.yaml: objective {oid} is not under domain {oid.split(".")[0]}')
                if oid in meta['objectives']:
                    errors.append(f'certification.yaml: objective {oid} defined twice')
                meta['objectives'][oid] = dom
            elif m:
                errors.append(f'certification.yaml: unexpected id {m.group(1)!r} under domains')
            w = re.match(r'^\s+weight:\s*(\d+)\s*$', line)
            if w and dom is not None:
                meta['domains'][dom] = int(w.group(1))
    if not meta['domains']:
        errors.append('certification.yaml: no domains found')
    for d, w in meta['domains'].items():
        if w is None:
            errors.append(f'certification.yaml: domain {d} has no weight')
        if not any(v == d for v in meta['objectives'].values()):
            errors.append(f'certification.yaml: domain {d} has no objectives')
    total = sum(w for w in meta['domains'].values() if w)
    if meta['domains'] and total != 100:
        errors.append(f'certification.yaml: domain weights add up to {total}, not 100')
    folder = os.path.basename(os.path.normpath(cert_dir))
    if meta['slug'] and meta['slug'] != folder:
        errors.append(f'certification.yaml: slug {meta["slug"]!r} does not match the folder name {folder!r}')
    return meta, errors


def tag_checks(qs, meta, cert_dir):
    """Objective and fixture checks. Returns (errors, warnings, misses, notes)."""
    errors, warnings, misses, notes = [], [], [], []
    untagged = [q for q in qs if not q['objective']]
    if meta is None:
        if qs and untagged:
            warnings.append(f'{len(untagged)} of {len(qs)} questions have no objective tag '
                            '(required once the folder has a certification.yaml)')
    for q in qs:
        where = f'{q["file"]} Q{q["num"]} (id {q["id"]})'
        if meta is not None and not q['objective']:
            errors.append(f'{where}: missing objective tag (<!-- objective: X.Y --> after the heading)')
        if meta is not None and q['objective'] and q['objective'] not in meta['objectives']:
            errors.append(f'{where}: objective {q["objective"]} is not defined in certification.yaml')
        if q['fixture']:
            want = f'q{q["id"]:04d}'
            if q['fixture'] != want:
                errors.append(f'{where}: fixture {q["fixture"]} does not match the question id (use {want})')
            fdir = os.path.join(cert_dir, 'fixtures', q['fixture'])
            if not os.path.isdir(fdir):
                errors.append(f'{where}: fixture folder fixtures/{q["fixture"]}/ does not exist')
            else:
                vpath = os.path.join(fdir, 'verify.yaml')
                if not os.path.exists(vpath):
                    errors.append(f'{where}: fixtures/{q["fixture"]}/verify.yaml does not exist')
                else:
                    m = re.search(r'^question:\s*(\d+)\s*$', read_text(vpath), re.M)
                    if m and int(m.group(1)) != q['id']:
                        errors.append(f'{where}: fixtures/{q["fixture"]}/verify.yaml says question {m.group(1)}')
        for v in q['verify']:
            notes.append(f'{where}: {v}')
    if meta is None:
        return errors, warnings, misses, notes
    exams = sorted({q['file'] for q in qs if q['file'].startswith('practice-exam-')})
    for f in exams:
        fq = [q for q in qs if q['file'] == f]
        counts = Counter(q['domain'] for q in fq if q['domain'] is not None)
        for d, w in sorted(meta['domains'].items()):
            if w is None:
                continue
            want = w * len(fq) / 100.0
            if abs(counts.get(d, 0) - want) > 1:
                misses.append(f'{f}: domain {d} has {counts.get(d, 0)} questions; weight {w}% of {len(fq)} = {want:.1f}')
    n_exams = meta['exam'].get('practice_exams', 4)
    if len(exams) >= n_exams:
        covered = {q['objective'] for q in qs if q['file'].startswith('practice-exam-') and q['objective']}
        missing = sorted(set(meta['objectives']) - covered, key=lambda o: [int(x) for x in o.split('.')])
        if missing:
            misses.append(f'objectives no practice exam covers: {", ".join(missing)}')
    return errors, warnings, misses, notes


def domain_line(qs):
    counts = Counter(q.get('domain') for q in qs if q.get('domain') is not None)
    return ', '.join(f'D{d}={n}' for d, n in sorted(counts.items())) if counts else ''


def strip_prefix(o):
    return re.sub(r'^\s*[A-J][.)]\s*', '', o).strip()


def measure(questions):
    single = longest = strong = shortest = 0
    multi = klong = 0
    letters = Counter()
    four = 0
    for q in questions:
        lens = [len(strip_prefix(o)) for o in q['options']]
        idx = [LET.index(c) for c in q['correctAnswers'] if c in LET and LET.index(c) < len(lens)]
        if not idx:
            continue
        if q.get('multiSelect') or len(idx) > 1:
            multi += 1
            k = len(idx)
            top = sorted(range(len(lens)), key=lambda i: -lens[i])[:k]
            klong += set(top) == set(idx) and sorted(lens, reverse=True)[k - 1] > (sorted(lens, reverse=True)[k:] or [-1])[0]
            continue
        c = idx[0]
        wrong = [l for i, l in enumerate(lens) if i != c]
        single += 1
        longest += lens[c] == max(lens) and lens.count(max(lens)) == 1
        shortest += lens[c] == min(lens) and lens.count(min(lens)) == 1
        strong += bool(wrong) and lens[c] >= 1.5 * max(wrong)
        if len(lens) == 4:
            four += 1
            letters[LET[c]] += 1
    pct = lambda a, b: round(100.0 * a / b, 1) if b else 0.0
    return dict(single=single, longest=pct(longest, single), strong=pct(strong, single),
                shortest=pct(shortest, single), multi=multi, multi_share=pct(multi, len(questions)),
                multi_klongest=pct(klong, multi),
                letters={l: pct(letters[l], four) for l in 'ABCD'})


def target_misses(m):
    miss = []
    if m['single']:
        if m['longest'] > T_LONGEST_MAX:
            miss.append(f"correct is the longest in {m['longest']}% (target {T_LONGEST_MIN:.0f}-{T_LONGEST_MAX:.0f}%)")
        if m['longest'] < T_LONGEST_MIN:
            miss.append(f"correct is the longest in only {m['longest']}% ('never the longest' is a cue too)")
        if m['strong'] > T_STRONG_MAX:
            miss.append(f"correct >= 1.5x every wrong option in {m['strong']}% (max {T_STRONG_MAX:.0f}%)")
        if m['shortest'] > T_SHORTEST_MAX:
            miss.append(f"correct is the shortest in {m['shortest']}% (max {T_SHORTEST_MAX:.0f}%)")
        for l, v in m['letters'].items():
            if not T_LETTER_MIN <= v <= T_LETTER_MAX:
                miss.append(f'correct letter {l} in {v}% of 4-option questions (target {T_LETTER_MIN:.0f}-{T_LETTER_MAX:.0f}%)')
    if m['multi'] and m['multi_klongest'] > T_MULTI_KLONG_MAX:
        miss.append(f"multi-select: correct set = the k longest in {m['multi_klongest']}% (max {T_MULTI_KLONG_MAX:.0f}%)")
    return miss


def report(m):
    print(f"single-answer: {m['single']}  correct-is-longest {m['longest']}%  "
          f"strong(>=1.5x) {m['strong']}%  correct-is-shortest {m['shortest']}%")
    print(f"multi-select: {m['multi']} ({m['multi_share']}%)  correct set = k longest {m['multi_klongest']}%")
    print(f"correct letter (4-option single): {m['letters']}")


def main(argv):
    if any(a in ('-h', '--help') for a in argv[1:]):
        print(__doc__)
        return 0
    if len(argv) < 3 or argv[1] not in ('check', 'convert', 'stats', 'export'):
        print(__doc__)
        return 2
    if not argv[2].endswith('.json') and not os.path.isdir(argv[2]):
        print(f'{argv[2]}: not a certification folder')
        return 2
    cmd = argv[1]
    opt = lambda name: argv[argv.index(name) + 1] if name in argv else None
    if cmd == 'export':
        if len(argv) < 4:
            print('export needs <bank.json> <cert-dir>')
            return 2
        return export(argv[2], argv[3], opt('--title'))
    if cmd == 'stats':
        for path in [a for a in argv[2:] if a.endswith('.json')]:
            print(f'== {path}')
            bank = read_json(path)
            m = measure(bank)
            report(m)
            if domain_line(bank):
                print(f'domains: {domain_line(bank)}')
            for x in target_misses(m):
                print('  target missed:', x)
        return 0
    cert_dir = argv[2]
    meta, meta_errors = read_meta(cert_dir)
    exam_n = int(opt('--exam')) if opt('--exam') else (meta or {}).get('exam', {}).get('questions')
    supp_n = int(opt('--supp')) if opt('--supp') else (meta or {}).get('exam', {}).get('supplementary')
    draft = (meta or {}).get('status') == 'draft'
    n_exams = (meta or {}).get('exam', {}).get('practice_exams') or 4
    qs, errors, warnings, count_misses = load_set(cert_dir, exam_n, supp_n, draft, n_exams)
    t_errors, t_warnings, t_misses, verify_notes = tag_checks(qs, meta, cert_dir)
    errors = meta_errors + errors + t_errors
    warnings += t_warnings
    by_file = Counter(q['file'] for q in qs)
    print(f'{cert_dir}: {len(qs)} questions ' + ', '.join(f'{f}={n}' for f, n in by_file.items()))
    for f in by_file:
        fq = [q for q in qs if q['file'] == f]
        ms = sum(1 for q in fq if q['multiSelect'])
        dl = domain_line(fq)
        print(f'  {f}: multi-select {ms}' + (f'  domains {dl}' if dl else ''))
    if meta is not None:
        print(f'certification.yaml: {len(meta["domains"])} domains, {len(meta["objectives"])} objectives, '
              f'exam {exam_n}, supplementary {supp_n}')
    m = measure(qs)
    report(m)
    misses = target_misses(m) + t_misses + count_misses
    for v in verify_notes:
        print('VERIFY', v)
    for w in warnings[:60]:
        print('WARN ', w)
    if len(warnings) > 60:
        print(f'WARN  ... {len(warnings) - 60} more warnings')
    for x in misses:
        print('TARGET', x)
    for e in errors:
        print('ERROR', e)
    failed = bool(errors) or ('--strict' in argv and bool(misses))
    if cmd == 'convert':
        if errors:
            print('Not written: fix the errors first.')
            return 1
        out = opt('--out')
        if not out:
            print('convert needs --out <questions.json>')
            return 2
        data = []
        for q in qs:
            item = dict(id=q['id'], question=q['question'], options=q['options'], correctAnswers=q['correctAnswers'],
                        multiSelect=q['multiSelect'], explanation=q['explanation'], source=q['source'])
            if q['objective']:
                item.update(domain=q['domain'], objective=q['objective'])
            if q['fixture']:
                item['fixture'] = q['fixture']
            data.append(item)
        with open(out, 'w', encoding='utf-8') as fh:
            json.dump(data, fh, indent=2, ensure_ascii=False)
            fh.write('\n')
        print(f'Wrote {len(data)} questions to {out}' + ('  (quality targets missed, see TARGET lines)' if misses else ''))
    print('RESULT', 'FAIL' if failed else 'OK')
    return 1 if failed else 0


if __name__ == '__main__':
    sys.exit(main(sys.argv))
