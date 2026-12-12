/** The exam guide of a certification: facts, domains and objectives with docs links, practice exams and progress. */
import React from 'react';
import Layout from '@theme/Layout';
import Link from '@docusaurus/Link';
import CertHeader from './CertHeader';
import AttemptHistory from './AttemptHistory';
import type { CertificationGuide } from './types';
import styles from './styles.module.css';

export default function GuidePage({ certData: cert }: { certData: CertificationGuide }): JSX.Element {
  const scaled = cert.practiceExams.some((e) => e.count !== cert.exam.questions);
  return (
    <Layout title={`${cert.name} (${cert.code})`} description={cert.summary}>
      <main className={`container ${styles.page}`}>
        <CertHeader cert={cert} section="guide" />
        <p className={styles.lead}>{cert.summary}</p>

        <h2>Exam facts</h2>
        <dl className={styles.facts}>
          <div><dt>Code</dt><dd>{cert.code}</dd></div>
          <div><dt>Questions</dt><dd>{cert.exam.questions}, single answer and multi-select</dd></div>
          <div><dt>Time</dt><dd>{cert.exam.minutes} minutes</dd></div>
          <div><dt>Pass mark</dt><dd>{cert.exam.passMark} out of 1000</dd></div>
          <div><dt>Atmos version</dt><dd>{cert.atmosVersion} (edition {cert.edition})</dd></div>
          <div><dt>Facts checked</dt><dd>{cert.factsDate}</dd></div>
        </dl>
        <p className={styles.muted}>
          The score is the share of correct answers, out of 1000. A multi-select question counts only when exactly the
          right options are selected.
        </p>

        {(cert.prerequisites.length > 0 || cert.recommended.length > 0) && (
          <>
            <h2>Before you start</h2>
            <ul>
              {cert.prerequisites.map((p) => <li key={p}>{p}</li>)}
              {cert.recommended.map((r) => <li key={r}>Recommended: {r}</li>)}
            </ul>
          </>
        )}

        <h2>Domains and objectives</h2>
        {cert.domains.map((d) => (
          <section key={d.id} className={styles.domain}>
            <h3>{d.id}. {d.name} <span className={styles.weight}>{d.weight}%</span></h3>
            <ul className={styles.objectives}>
              {(d.objectives || []).map((o) => (
                <li key={o.id}>
                  <span className={styles.objectiveId}>{o.id}</span> {o.text}
                  {o.docs.length > 0 && (
                    <span className={styles.docLinks}>
                      {o.docs.map((doc) => <Link key={doc} to={doc}>{doc}</Link>)}
                    </span>
                  )}
                </li>
              ))}
            </ul>
          </section>
        ))}

        {cert.practiceExams.length > 0 && (
          <>
            <h2>Practice</h2>
            <p>
              <Link to={`${cert.path}/practice`}>Practice mode</Link> shows one question at a time, with the explanation
              right after you answer. Filter by domain or by exam.
            </p>
            <ul>
              {cert.practiceExams.map((e) => (
                <li key={e.number}>
                  <Link to={`${cert.path}/exam/${e.number}`}>Practice exam {e.number}</Link> ({e.count} questions, timed)
                </li>
              ))}
            </ul>
            {scaled && (
              <p className={styles.muted}>
                Exams with fewer questions than the real exam get a proportional share of the time.
              </p>
            )}
          </>
        )}

        <AttemptHistory cert={cert} />
      </main>
    </Layout>
  );
}
