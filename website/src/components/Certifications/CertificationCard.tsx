/** A certification card on the landing page: name, code, level, status, size and time. */
import React from 'react';
import Link from '@docusaurus/Link';
import { StatusBadge } from './CertHeader';
import type { CertificationSummary } from './types';
import styles from './styles.module.css';

export default function CertificationCard({ cert }: { cert: CertificationSummary }): JSX.Element {
  return (
    <Link to={cert.path} className={styles.card}>
      <div className={styles.cardTop}>
        <span className={styles.code}>{cert.code}</span>
        <StatusBadge status={cert.status} />
      </div>
      <h3 className={styles.cardTitle}>{cert.name}</h3>
      <p className={styles.cardSummary}>{cert.summary}</p>
      <dl className={styles.cardFacts}>
        <div><dt>Questions</dt><dd>{cert.exam.questions}</dd></div>
        <div><dt>Time</dt><dd>{cert.exam.minutes} min</dd></div>
        <div><dt>Pass mark</dt><dd>{cert.exam.passMark} / 1000</dd></div>
      </dl>
    </Link>
  );
}
