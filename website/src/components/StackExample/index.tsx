import React from 'react';
import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';
import CodeBlock from '@theme/CodeBlock';

export default function StackExample({ yaml, hcl, title }: { yaml: string; hcl: string; title?: string }) {
  return (
    <Tabs groupId="atmos-stack-format">
      <TabItem value="yaml" label="YAML"><CodeBlock language="yaml" title={title}>{yaml}</CodeBlock></TabItem>
      <TabItem value="hcl" label="HCL"><CodeBlock language="hcl" title={title?.replace(/\.ya?ml$/i, '.atmos.hcl')}>{hcl}</CodeBlock></TabItem>
    </Tabs>
  );
}
