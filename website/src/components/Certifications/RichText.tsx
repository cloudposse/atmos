/**
 * Renders question, option, explanation and page markdown: GitHub-flavored markdown, code blocks through the theme's
 * CodeBlock, links through Docusaurus Link (so internal links are checked by the build when the page renders on the
 * server). Raw HTML is not rendered (react-markdown escapes it by default).
 */
import React from 'react';
import Markdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import Link from '@docusaurus/Link';
import CodeBlock from '@theme/CodeBlock';

interface RichTextProps {
  children: string;
  /** Render a single paragraph without the wrapping <p> (options). */
  inline?: boolean;
  className?: string;
}

export default function RichText({ children, inline = false, className }: RichTextProps): JSX.Element {
  return (
    <div className={className}>
      <Markdown
        remarkPlugins={[remarkGfm]}
        components={{
          p({ children: content }) {
            return inline ? <>{content}</> : <p>{content}</p>;
          },
          a({ href, children: content }) {
            if (!href) return <>{content}</>;
            return /^https?:\/\//.test(href) ? <Link href={href}>{content}</Link> : <Link to={href}>{content}</Link>;
          },
          pre({ children: content }) {
            const child = React.Children.toArray(content)[0] as React.ReactElement<{ className?: string; children?: React.ReactNode }> | undefined;
            const match = /language-([\w-]+)/.exec(child?.props?.className || '');
            const code = String(child?.props?.children ?? '').replace(/\n$/, '');
            return <CodeBlock language={match ? match[1] : 'text'}>{code}</CodeBlock>;
          },
        }}
      >
        {children}
      </Markdown>
    </div>
  );
}
