import React from 'react';
import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';
import CodeBlock from '@theme/CodeBlock';

export default function StackExample({ yaml, hcl }: { yaml: string; hcl: string }) {
  return (
    <Tabs groupId="atmos-stack-format">
      <TabItem value="yaml" label="YAML"><CodeBlock language="yaml">{yaml}</CodeBlock></TabItem>
      <TabItem value="hcl" label="HCL"><CodeBlock language="hcl">{hcl}</CodeBlock></TabItem>
    </Tabs>
  );
}
