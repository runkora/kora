'use client';

/**
 * @tier 3: integrations-scoped. The dashboard chrome for the proposed
 * Integrations stories: the shipped navigation with an Integrations entry and
 * a top bar that names the section. No shipped navigation file changes.
 */

import Link from 'next/link';
import {
  Anchor,
  Icon,
  NavItem,
  Navigation,
  PageLayout,
  Stack,
  Text,
  TooltipProvider,
} from '@runkora/hades';
import type { IconName } from '@runkora/hades';
import {
  PageGutter,
  PermissionsProvider,
  SidebarBrandHeader,
  SidebarStateProvider,
  SidebarUserFooter,
} from '../../_components';
import { PreferencesProvider } from '../../_preferences/preferences-context';
import { PREFERENCE_DEFAULTS } from '../../_preferences/preferences.schema';
import { NAV_GROUPS } from '../../_utils';

export const INTEGRATIONS_PATH = '/integrations';
const INTEGRATIONS_ENTRY = {
  label: 'Integrations',
  href: INTEGRATIONS_PATH,
  icon: 'webhook' as IconName,
};

/** The shipped navigation with Integrations after Connections. */
const NAV = NAV_GROUPS.map((group) => ({
  label: group.label,
  items: group.items.flatMap((item) =>
    item.label === 'Connections'
      ? [{ label: item.label, href: item.href as string, icon: item.icon }, INTEGRATIONS_ENTRY]
      : [{ label: item.label, href: item.href as string, icon: item.icon }],
  ),
}));

function Sidebar() {
  return (
    <Navigation aria-label="Main">
      <Stack gap="comfortable" paddingInline="cozy" paddingBlock="relaxed">
        {NAV.map(({ label, items }) => (
          <Stack key={label} gap="none">
            <Stack paddingTop="none" paddingInline="cozy" paddingBottom="tight">
              <Text size="caption" color="subtle" weight="emphasis" transform="uppercase">
                {label}
              </Text>
            </Stack>
            {items.map((item) => (
              <NavItem
                key={`${label}/${item.label}`}
                state={item.href === INTEGRATIONS_PATH ? 'active' : 'default'}
                aria-current={item.href === INTEGRATIONS_PATH ? 'page' : undefined}
                icon={<Icon name={item.icon} />}
                asChild
              >
                <Link href={item.href}>{item.label}</Link>
              </NavItem>
            ))}
          </Stack>
        ))}
      </Stack>
    </Navigation>
  );
}

/** The top bar: the section, and on an integration's page a trail back to the list. */
function TopBar({ integration }: { integration: string | undefined }) {
  return (
    <Stack
      direction="horizontal"
      align="center"
      gap="snug"
      height="full"
      grow
      paddingInline="comfortable"
    >
      {integration === undefined ? (
        <Text as="span" size="supporting" weight="strong">
          Integrations
        </Text>
      ) : (
        <>
          <Text as="span" size="supporting">
            <Anchor asChild>
              <Link href={INTEGRATIONS_PATH}>Integrations</Link>
            </Anchor>
          </Text>
          <Icon name="chevron-right" size="xs" color="subtle" />
          <Text as="span" mono size="supporting" weight="strong">
            {integration}
          </Text>
        </>
      )}
    </Stack>
  );
}

export function IntegrationsShell({
  location,
  children,
}: {
  /** The address shown: `/integrations` or `/integrations/<name>`. */
  location: string;
  children: React.ReactNode;
}) {
  const integration = location.split('/').filter(Boolean)[1];
  return (
    <TooltipProvider>
      <PermissionsProvider>
        <SidebarStateProvider>
          <PreferencesProvider initialPreferences={PREFERENCE_DEFAULTS}>
            <PageLayout
              sidebarHeader={<SidebarBrandHeader />}
              sidebar={<Sidebar />}
              sidebarFooter={<SidebarUserFooter />}
              header={<TopBar integration={integration} />}
            >
              <PageGutter>{children}</PageGutter>
            </PageLayout>
          </PreferencesProvider>
        </SidebarStateProvider>
      </PermissionsProvider>
    </TooltipProvider>
  );
}
