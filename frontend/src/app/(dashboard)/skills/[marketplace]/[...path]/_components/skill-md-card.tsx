'use client';

/** @tier 3 — skills/[marketplace]/[...path]-scoped. SKILL.md as the agent Instructions card: Rendered and Raw, copy,
 * and a clamp with Expand. */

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
import { CODE_LINE_HEIGHT, InstructionsMarkdown } from '@runkora/components';
import { formatBytes } from '../../../_components/skill-format';
import { SKILL_MD } from '../../../_hooks/use-skill-files';

type MarkdownView = 'rendered' | 'raw';

/** The SKILL.md body without the frontmatter and first heading the header already shows. */
export function bodyWithoutTitle(content: string): string {
  const frontmatter = /^---\r?\n[\s\S]*?\r?\n---\r?\n?/.exec(content);
  const body = frontmatter ? content.slice(frontmatter[0].length).trimStart() : content;
  return body.replace(/^# .+\r?\n/, '').trimStart();
}

/** The agent Instructions card's fade over a clamped body. */
const FADE = 'linear-gradient(to bottom, black calc(100% - 4rem), transparent)';

export function SkillMdCard({ content }: { content: string }) {
  const [view, setView] = useState<MarkdownView>('rendered');
  const [expanded, setExpanded] = useState(false);
  const [overflows, setOverflows] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const lines = content.replace(/\n$/, '').split('\n').length;
  const bytes = new TextEncoder().encode(content).length;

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
    <Stack asChild grow>
      <Card column>
        <CardHeader
          compact
          title={SKILL_MD}
          description={`${formatBytes(bytes)}, ${lines} lines`}
          divider
          action={
            <Stack direction="horizontal" align="center" gap="snug">
              <SegmentedControl
                aria-label="SKILL.md view"
                value={view}
                onChange={(v) => setView(v as MarkdownView)}
                options={[
                  { value: 'rendered', label: 'Rendered' },
                  { value: 'raw', label: 'Raw' },
                ]}
              />
              <CopyButton value={content} label="Copy SKILL.md" />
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
                <InstructionsMarkdown content={bodyWithoutTitle(content)} />
              ) : (
                <Text
                  mono
                  size="caption"
                  color="muted"
                  preserveWhitespace
                  style={{ lineHeight: CODE_LINE_HEIGHT }}
                >
                  {content}
                </Text>
              )}
            </Stack>
            {(overflows || expanded) && (
              <Button
                variant="ghost"
                size="sm"
                aria-expanded={expanded}
                onClick={() => setExpanded((o) => !o)}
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
