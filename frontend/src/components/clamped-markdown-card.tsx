'use client';

/** @tier 2 — kora-domain-aware: renders kora instructions markdown. Used by: agents (Instructions), skills (SKILL.md). */

import { useEffect, useRef, useState } from 'react';
import {
  Button,
  Card,
  CardContent,
  CardHeader,
  CopyButton,
  SegmentedControl,
  Stack,
  Text,
} from '@runkora/hades';
import { CODE_LINE_HEIGHT, InstructionsMarkdown } from './instructions-markdown';

type MarkdownView = 'rendered' | 'raw';

const FADE = 'linear-gradient(to bottom, black calc(100% - 4rem), transparent)';

export interface ClampedMarkdownCardProps {
  title: string;
  description?: string;
  /** The text Raw shows and Copy copies. */
  content: string;
  /** What Rendered shows, when it differs from `content`, such as a body without its frontmatter. */
  rendered?: string;
  /** Names the copy button and, capitalised, the view control, such as "instructions". */
  label: string;
  /** More header actions after Copy, such as Edit. */
  actions?: React.ReactNode;
  /** Grows to fill the column's remaining height. */
  fill?: boolean;
}

/** Markdown in a card with Rendered and Raw views, Copy, and a fading clamp that Expand opens. */
export function ClampedMarkdownCard({
  title,
  description,
  content,
  rendered = content,
  label,
  actions,
  fill,
}: ClampedMarkdownCardProps) {
  const [view, setView] = useState<MarkdownView>('rendered');
  const [expanded, setExpanded] = useState(false);
  const [overflows, setOverflows] = useState(false);
  const box = useRef<HTMLDivElement>(null);

  // The clamp only offers Expand when the text is taller than the clamp, at any width.
  useEffect(() => {
    const el = box.current;
    if (!el || expanded) return;
    const measure = () => setOverflows(el.scrollHeight > el.clientHeight + 1);
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [content, view, expanded]);

  const clamped = overflows && !expanded;
  return (
    <Stack asChild grow={fill}>
      <Card column>
        <CardHeader
          compact
          title={title}
          description={description}
          divider
          action={
            <Stack direction="horizontal" align="center" gap="snug">
              <SegmentedControl
                aria-label={`${label.charAt(0).toUpperCase()}${label.slice(1)} view`}
                value={view}
                onChange={(v) => setView(v === 'raw' ? 'raw' : 'rendered')}
                options={[
                  { value: 'rendered', label: 'Rendered' },
                  { value: 'raw', label: 'Raw' },
                ]}
              />
              <CopyButton value={content} label={`Copy ${label}`} />
              {actions}
            </Stack>
          }
        />
        <CardContent padded>
          <Stack gap="snug" align="start">
            <Stack
              ref={box}
              align="stretch"
              overflow="hidden"
              maxHeight={expanded ? undefined : 'scroll-lg'}
              style={clamped ? { maskImage: FADE, WebkitMaskImage: FADE } : undefined}
            >
              {view === 'rendered' ? (
                <InstructionsMarkdown content={rendered} />
              ) : (
                <RawMarkdown content={content} />
              )}
            </Stack>
            {(overflows || expanded) && (
              <Button
                variant="ghost"
                size="sm"
                aria-expanded={expanded}
                onClick={() => setExpanded((open) => !open)}
              >
                {expanded ? 'Collapse' : 'Expand'}
              </Button>
            )}
          </Stack>
        </CardContent>
      </Card>
    </Stack>
  );
}

/** Markdown as written, in the code line height. */
export function RawMarkdown({ content }: { content: string }) {
  return (
    <Text
      mono
      size="caption"
      color="muted"
      preserveWhitespace
      style={{ lineHeight: CODE_LINE_HEIGHT }}
    >
      {content}
    </Text>
  );
}
