/** The shared header of a certification's pages: breadcrumbs, title, status badge and section tabs. */
import React from 'react';
import Link from '@docusaurus/Link';
import { usePluginData } from '@docusaurus/useGlobalData';
import type { CertificationGuide } from './types';
import styles from './styles.module.css';

export type CertSection = 'guide' | 'study-notes' | 'resources' | 'practice' | 'exam';

export function StatusBadge({ status }: { status: string }): JSX.Element | null {
  if (status === 'live') return null;
  const label = { draft: 'Draft', beta: 'Beta', retired: 'Retired' }[status] || status;
  return <span className={`${styles.badge} ${styles[`badge_${status}`] || ''}`}>{label}</span>;
}

export default function CertHeader({ cert, section, title }: { cert: CertificationGuide; section: CertSection; title?: string }): JSX.Element {
  const { routeBasePath } = usePluginData('certifications') as { routeBasePath: string };
  const tabs: Array<[CertSection, string, string, boolean]> = [
    ['guide', 'Exam guide', cert.path, true],
    ['study-notes', 'Study notes', `${cert.path}/study-notes`, cert.hasStudyNotes],
    ['resources', 'Resources', `${cert.path}/resources`, cert.hasResources],
    ['practice', 'Practice', `${cert.path}/practice`, cert.questionCount > 0],
  ];
  return (
    <header className={styles.header}>
      <nav className={styles.breadcrumbs} aria-label="Breadcrumbs">
        <Link to={routeBasePath}>Certifications</Link>
        <span aria-hidden="true"> / </span>
        <span>{cert.code}</span>
      </nav>
      <h1 className={styles.title}>
        {title || cert.name} <StatusBadge status={cert.status} />
      </h1>
      <nav className={styles.tabs} aria-label={`${cert.name} sections`}>
        {tabs.filter(([, , , shown]) => shown).map(([id, label, to]) => (
          <Link key={id} to={to} className={`${styles.tab} ${section === id ? styles.tabActive : ''}`} aria-current={section === id ? 'page' : undefined}>
            {label}
          </Link>
        ))}
      </nav>
      {cert.status === 'draft' && (
        <p className={styles.notice} role="note">
          This certification is a draft. It is shown only in development and preview builds, and its questions are
          incomplete.
        </p>
      )}
      {cert.status === 'beta' && (
        <p className={styles.notice} role="note">
          This certification is in beta. Questions may change; report anything wrong through the link on each question.
        </p>
      )}
    </header>
  );
}
