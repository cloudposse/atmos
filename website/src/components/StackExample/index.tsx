import React from 'react';
import { useStorageSlot } from '@docusaurus/theme-common';
import CodeBlock from '@theme/CodeBlock';
import CopyButton from '@theme/CodeBlock/Buttons/CopyButton';
import { FiChevronDown } from 'react-icons/fi';
import styles from './styles.module.css';

export default function StackExample({ yaml, hcl, title }: { yaml: string; hcl: string; title?: string }) {
  // Reuse the preference saved by the original Docusaurus format tabs.
  const [saved, preference] = useStorageSlot('docusaurus.tab.atmos-stack-format');
  const format = saved === 'hcl' ? 'hcl' : 'yaml';
  const filename = format === 'hcl' ? title?.replace(/\.ya?ml$/i, '.atmos.hcl') : title;
  const header = (
    <div className={styles.header}>
      {filename && <span className={styles.filename} title={filename}>{filename}</span>}
      <span className={styles.picker}>
        <select aria-label="Stack example format" value={format} onChange={event => preference.set(event.target.value)}>
          <option value="yaml">YAML</option>
          <option value="hcl">HCL</option>
        </select>
        <FiChevronDown aria-hidden="true" />
      </span>
      <CopyButton className={styles.copy} />
    </div>
  );
  return <CodeBlock className="stack-example" language={format} title={header}>{format === 'hcl' ? hcl : yaml}</CodeBlock>;
}
