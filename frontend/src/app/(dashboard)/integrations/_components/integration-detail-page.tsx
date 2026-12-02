'use client';

/**
 * @tier 3: integrations-scoped. One integration: the account it connects, a
 * fault if it has one, the way to the triggers and agents that use it, and
 * the people who have linked an account. Read-only.
 */

import { useState } from 'react';
import { useRouter } from 'next/navigation';
import { Alert, EmptyState, Heading, Icon, Stack, Text } from '@runkora/hades';
import { ACCOUNT_KIND, triggersHref } from '../_types';
import type { Integration } from '../_types';
import { faultVariant } from './integration-bits';
import { IntegrationPeopleTab } from './integration-people-tab';
import { ProviderLogo } from './provider-logo';

interface IntegrationDetailPageProps {
  name: string;
  integration: Integration | null;
  error: string | null;
}

const plural = (n: number, noun: string) => `${n.toLocaleString()} ${noun}${n === 1 ? '' : 's'}`;

/** A link in the header's meta line: the line's own colour, underlined only under the pointer or the keyboard. */
function MetaLink({ href, children }: { href: string; children: string }) {
  const router = useRouter();
  const navigate = (to: string) => router.push(to);
  const [active, setActive] = useState(false);
  return (
    <Stack
      role="link"
      tabIndex={0}
      onClick={() => navigate(href)}
      onKeyDown={(event: React.KeyboardEvent) => {
        if (event.key === 'Enter') navigate(href);
      }}
      onMouseEnter={() => setActive(true)}
      onMouseLeave={() => setActive(false)}
      onFocus={() => setActive(true)}
      onBlur={() => setActive(false)}
      style={{
        cursor: 'pointer',
        textDecoration: active ? 'underline' : 'none',
        textDecorationColor: 'var(--color-subtle)',
        textUnderlineOffset: '3px',
      }}
    >
      <Text as="span" size="supporting" color={active ? 'foreground' : 'muted'} tabular>
        {children}
      </Text>
    </Stack>
  );
}

export function IntegrationDetailPage({ name, integration, error }: IntegrationDetailPageProps) {
  if (error !== null || integration === null) {
    return (
      <EmptyState
        icon="triangle-alert"
        title={error !== null ? 'Could not load integration' : 'Integration not found'}
        description={error ?? `No integration named ${name} is declared for this tenant.`}
      />
    );
  }

  const { fault } = integration;

  return (
    <Stack gap="comfortable">
      {/* The provider is the mark and the kind line, so the title is the account alone. The id is the breadcrumb. */}
      <Stack direction="horizontal" align="center" gap="cozy" minWidth="none">
        <ProviderLogo provider={integration.provider} size="lg" />
        <Stack gap="tight" minWidth="none">
          <Heading variant="title">{integration.account}</Heading>
          {/* Each fact has its own mark and the gap between them does the separating. */}
          <Stack direction="horizontal" align="center" gap="comfortable" wrap>
            <Text as="span" size="supporting" color="subtle">
              {ACCOUNT_KIND[integration.provider]}
            </Text>
            <Stack direction="horizontal" align="center" gap="tight">
              <Icon name="zap" size="xs" color="subtle" label="" />
              <MetaLink href={triggersHref(integration.name)}>
                {plural(integration.triggers, 'trigger')}
              </MetaLink>
            </Stack>
            <Stack direction="horizontal" align="center" gap="tight">
              <Icon name="bot" size="xs" color="subtle" label="" />
              <MetaLink href="/agents">{plural(integration.agents, 'agent')}</MetaLink>
            </Stack>
          </Stack>
        </Stack>
      </Stack>

      {fault !== undefined && <Alert variant={faultVariant(fault)}>{fault.message}</Alert>}

      <IntegrationPeopleTab integration={integration} />
    </Stack>
  );
}
