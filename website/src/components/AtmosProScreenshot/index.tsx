import React, { useEffect, useRef, useState } from 'react';

import { FiArrowLeft, FiArrowRight, FiRotateCw, FiSliders } from 'react-icons/fi';

import styles from './styles.module.css';

// Views served by the Atmos Pro embed service under https://atmos-pro.com/embed/screenshots/.
// Each view renders a fixture page with sample data, so it never exposes a real workspace.
export type AtmosProScreenshotView = 'approvals' | 'board' | 'pr-comment' | 'repos' | 'stacks';

const VIEW_DIMENSIONS: Record<AtmosProScreenshotView, { width: number; height: number }> = {
  approvals: { width: 1280, height: 720 },
  board: { width: 1280, height: 720 },
  'pr-comment': { width: 1024, height: 980 },
  repos: { width: 1280, height: 720 },
  stacks: { width: 1280, height: 720 },
};

const EMBED_ORIGIN = 'https://atmos-pro.com';
const EMBED_BASE_URL = `${EMBED_ORIGIN}/embed/screenshots`;

// The embed posts this message to its parent once the view has rendered. An iframe's load
// event also fires for error pages, so only this message reveals the live view.
const EMBED_READY_MESSAGE = 'atmos-pro:embed-ready';

// The live HTML embed only allows these parent pages (its Content-Security-Policy
// `frame-ancestors`): the docs site, its PR preview deployments, and local
// development. Elsewhere the iframe would render blank, so the static PNG stays.
const DOCS_PREVIEW_DOMAIN = '.atmos-docs.ue2.dev.plat.cloudposse.org';

function canEmbedLive({ protocol, hostname }: Location): boolean {
  if (protocol === 'http:') {
    return hostname === 'localhost';
  }
  if (protocol !== 'https:') {
    return false;
  }
  if (hostname === 'atmos.tools' || hostname.endsWith('.atmos.tools')) {
    return true;
  }
  // A CSP wildcard covers exactly one subdomain label, such as pr-123.
  return hostname.endsWith(DOCS_PREVIEW_DOMAIN) && !hostname.slice(0, -DOCS_PREVIEW_DOMAIN.length).includes('.');
}

export interface AtmosProScreenshotProps {
  view: AtmosProScreenshotView;
  alt: string;
  caption?: React.ReactNode;
  href?: string;
  // Crop to this aspect ratio (width / height), keeping the top edge.
  // Use it for views whose fixture leaves empty space at the bottom.
  cropAspectRatio?: number;
}

/**
 * Renders an Atmos Pro product view inside a compact browser frame. The page always renders the static PNG; on hosts the live embed allows,
 * an interactive iframe of the same view loads over it and fades in only after the
 * embed reports that it rendered.
 */
export default function AtmosProScreenshot({
  view,
  alt,
  caption,
  href = EMBED_ORIGIN,
  cropAspectRatio,
}: AtmosProScreenshotProps): JSX.Element {
  const { width, height } = VIEW_DIMENSIONS[view];
  const [live, setLive] = useState(false);
  const [liveReady, setLiveReady] = useState(false);
  const frameRef = useRef<HTMLIFrameElement>(null);

  useEffect(() => {
    setLive(canEmbedLive(window.location));
  }, []);

  useEffect(() => {
    if (!live) {
      return undefined;
    }
    const onMessage = (event: MessageEvent) => {
      if (
        event.origin === EMBED_ORIGIN &&
        event.source === frameRef.current?.contentWindow &&
        event.data?.type === EMBED_READY_MESSAGE
      ) {
        setLiveReady(true);
      }
    };
    window.addEventListener('message', onMessage);
    return () => window.removeEventListener('message', onMessage);
  }, [live]);

  return (
    <figure className={styles.figure}>
      <div className={styles.frame}>
        <div className={styles.toolbar}>
          <span className={styles.navigation} aria-hidden="true">
            <FiArrowLeft />
            <FiArrowRight />
            <FiRotateCw />
          </span>
          {view === 'pr-comment' ? (
            <span className={styles.address}>
              <FiSliders aria-hidden="true" />
              github.com
            </span>
          ) : (
            <a className={styles.address} href={href} target="_blank" rel="noopener noreferrer">
              <FiSliders aria-hidden="true" />
              atmos-pro.com
            </a>
          )}
        </div>
        <div
          className={styles.shot}
          style={cropAspectRatio ? { aspectRatio: String(cropAspectRatio) } : undefined}
        >
          <img
            src={`${EMBED_BASE_URL}/${view}.png`}
            alt={alt}
            width={width}
            height={height}
            loading="lazy"
            decoding="async"
            aria-hidden={liveReady || undefined}
          />
          {live && (
            <iframe
              ref={frameRef}
              src={`${EMBED_BASE_URL}/${view}?theme=dark`}
              title={alt}
              loading="lazy"
              className={styles.live}
              style={{
                aspectRatio: `${width} / ${height}`,
                opacity: liveReady ? 1 : 0,
                visibility: liveReady ? 'visible' : 'hidden',
              }}
            />
          )}
        </div>
      </div>
      {caption && <figcaption className={styles.caption}>{caption}</figcaption>}
    </figure>
  );
}
