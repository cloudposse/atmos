/** The /certifications landing page, grouped by level. */
import React from 'react';
import Layout from '@theme/Layout';
import CertificationCard from './CertificationCard';
import type { LandingData } from './types';
import styles from './styles.module.css';

const LEVELS: Array<[string, string]> = [
  ['associate', 'Associate'],
  ['professional', 'Professional'],
  ['specialty', 'Specialty'],
];

const DESCRIPTION = 'Atmos certifications: exam guides, study notes and practice exams that check what you know about Atmos, with every answer verified against the Atmos documentation.';

export default function LandingPage({ landingData }: { landingData: LandingData }): JSX.Element {
  const { certifications } = landingData;
  return (
    <Layout title="Certifications" description={DESCRIPTION}>
      <main className={`container ${styles.page}`}>
        <h1 className={styles.title}>Atmos Certifications</h1>
        <p className={styles.lead}>
          Each certification has an exam guide that lists what it covers, study notes, links to the docs, and practice
          exams with the same size, time and pass mark as the real exam. Practice runs in your browser: your answers and
          scores stay on your device.
        </p>
        {LEVELS.map(([level, label]) => {
          const certs = certifications.filter((c) => c.level === level);
          if (certs.length === 0) return null;
          return (
            <section key={level} className={styles.levelSection}>
              <h2>{label}</h2>
              <div className={styles.cardGrid}>
                {certs.map((cert) => <CertificationCard key={cert.slug} cert={cert} />)}
              </div>
            </section>
          );
        })}
      </main>
    </Layout>
  );
}
