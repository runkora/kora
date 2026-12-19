'use client';

import Link from 'next/link';
import { usePathname } from 'next/navigation';
import { Badge, Button, Icon, Show, Stack, Text } from '@runkora/hades';
import { APP_ROUTES } from '@runkora/lib/routing';
import { SETTINGS_GROUPS, inSettings } from '../_utils';
import { ThemeToggle } from './theme-toggle';
import { useSidebarState } from './sidebar-state';

/**
 * Per-section header content: `title` renders on the left of the top bar.
 * Sections not listed fall back to a plain "Dashboard" title.
 */
interface SectionHeader {
  title: string;
  /** Where the section title leads from one of its detail pages. */
  href?: string;
}

const SECTIONS: Record<string, SectionHeader> = {
  runs: { title: 'Runs' },
  agents: { title: 'Agents' },
  'model-gateway': { title: 'Model Gateway' },
  // A server's detail page sits under the Integrations page's MCP servers tab.
  'mcp-gateway': { title: 'MCP servers', href: APP_ROUTES.integrations.tab('mcp-servers') },
  integrations: { title: 'Integrations', href: APP_ROUTES.integrations.list },
  chat: { title: 'Chat' },
  skills: { title: 'Skills' },
};

export function DashboardHeader() {
  const pathname = usePathname();
  const { toggle, isOpen } = useSidebarState();

  const segments = pathname.split('/').filter(Boolean);
  const section = segments[0] ?? '';
  // A section with no SECTIONS entry falls back to a plain title; header.title is not optional-chained.
  const settings = inSettings(pathname);
  const header: SectionHeader = settings
    ? { title: 'Settings' }
    : (SECTIONS[section] ?? { title: 'Dashboard' });
  const detailLabel = settings
    ? SETTINGS_GROUPS.flatMap((group) => group.items).find((item) => item.href === pathname)?.label
    : segments[segments.length - 1];
  const isDetail = settings ? Boolean(detailLabel) : segments.length > 1;

  return (
    <Stack
      direction="horizontal"
      align="center"
      justify="between"
      height="full"
      grow
      paddingInline="comfortable"
    >
      <Stack direction="horizontal" align="center" gap="snug">
        {/* Hamburger — only visible on mobile (hidden at md+) */}
        <Show below="md">
          <Button
            variant="ghost"
            size="icon"
            aria-label={isOpen ? 'Close navigation' : 'Open navigation'}
            aria-expanded={isOpen}
            onClick={toggle}
          >
            <Icon name="menu" />
          </Button>
        </Show>

        {isDetail && header ? (
          // Detail: breadcrumb trail (section › item).
          <Stack direction="horizontal" align="center" style={{ gap: 10 }}>
            {settings ? (
              <Show above="sm">
                <Stack direction="horizontal" align="center" gap="snug">
                  <Text as="span" size="caption" color="subtle">
                    Settings
                  </Text>
                  <Icon name="chevron-right" size="xs" color="subtle" />
                </Stack>
              </Show>
            ) : (
              <>
                <Text asChild={!!header.href} as="span" size="caption" color="subtle">
                  {header.href ? <Link href={header.href}>{header.title}</Link> : header.title}
                </Text>
                <Icon name="chevron-right" size="xs" color="subtle" />
              </>
            )}
            <Text
              as="span"
              mono
              style={{
                fontSize: 12,
                fontWeight: 600,
                color: 'var(--color-foreground)',
              }}
            >
              {detailLabel}
            </Text>
          </Stack>
        ) : header ? (
          // Section root: title.
          <Stack direction="horizontal" align="center" style={{ gap: 8 }}>
            <Text as="span" style={{ fontSize: 13, fontWeight: 600 }}>
              {header.title}
            </Text>
          </Stack>
        ) : (
          <Text as="span" style={{ fontSize: 13, fontWeight: 600 }}>
            Dashboard
          </Text>
        )}
      </Stack>

      <Stack direction="horizontal" align="center" gap="snug">
        <Badge variant="outline" size="sm">
          {process.env.NEXT_PUBLIC_KORA_VERSION ?? 'dev'}
        </Badge>
        <ThemeToggle />
      </Stack>
    </Stack>
  );
}
