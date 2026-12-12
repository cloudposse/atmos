/** Study notes and resources pages: the certification header plus the page markdown. */
import React from 'react';
import Layout from '@theme/Layout';
import CertHeader from './CertHeader';
import RichText from './RichText';
import type { CertificationGuide, PageData } from './types';
import styles from './styles.module.css';

export default function MarkdownPage({ certData: cert, pageData }: { certData: CertificationGuide; pageData: PageData }): JSX.Element {
  return (
    <Layout title={`${pageData.title} - ${cert.name}`} description={`${pageData.title} for the ${cert.name} (${cert.code}) certification.`}>
      <main className={`container ${styles.page}`}>
        <CertHeader cert={cert} section={pageData.page} title={`${cert.name}: ${pageData.title}`} />
        <RichText className={styles.markdown}>{pageData.markdown}</RichText>
      </main>
    </Layout>
  );
}
