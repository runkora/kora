'use client';

/**
 * @tier 3 — integrations-scoped. One integration: the account it connects, a
 * fault if it has one, the way to its triggers, the agents that use it, its
 * connection and MCP server, and the people who have linked an account. Read-only.
 */

import Link from 'next/link';
import { Alert, EmptyState, Heading, Icon, Skeleton, Stack, Text } from '@runkora/hades';
import { ACCOUNT_KIND, ProviderLogo } from '@runkora/components';
import { loadErrorMessage } from '@runkora/lib/load-error';
import { APP_ROUTES, CONNECTION_PARAM } from '@runkora/lib/routing';
import { useLoad } from '../_hooks/use-load';
import { fetchIntegration } from '../_services/integrations-api';
import { faultVariant } from '../_types';
import { IntegrationPeopleTab } from './integration-people-tab';

const plural = (n: number, noun: string) => `${n.toLocaleString()} ${noun}${n === 1 ? '' : 's'}`;

/** A link in the header's meta line: the line's own colour, underlined only under the pointer or the keyboard. */
function MetaLink({ href, children }: { href: string; children: string }) {
  return (
    <Link
      href={href}
      className="rounded-sm text-sm leading-normal tabular-nums text-muted decoration-subtle underline-offset-[3px] hover:text-foreground hover:underline focus-visible:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
    >
      {children}
    </Link>
  );
}

export function IntegrationDetailPage({ name }: { name: string }) {
  const load = useLoad(name, fetchIntegration);

  if (load.status === 'loading') {
    return (
      <Stack gap="comfortable">
        <Stack direction="horizontal" align="center" gap="cozy">
          <Skeleton shape="circle" size="lg" />
          <Stack gap="tight" grow>
            <Skeleton shape="line" width="quarter" size="lg" />
            <Skeleton shape="line" width="third" size="xs" />
          </Stack>
        </Stack>
        <Skeleton shape="block" width="full" size="xl" />
      </Stack>
    );
  }

  if (load.status === 'error') {
    const notFound = load.error.status === 404;
    return (
      <EmptyState
        icon="triangle-alert"
        title={notFound ? 'Integration not found' : `Could not load ${name}`}
        description={
          notFound
            ? `${name} is not an integration in this workspace.`
            : load.error.status === 401 || load.error.status === 403
              ? loadErrorMessage(load.error.status, name)
              : 'Try again.'
        }
      />
    );
  }

  const integration = load.data;
  const { fault } = integration;

  return (
    <Stack gap="comfortable">
      {/* The provider is the mark and the kind line, so the title is the account alone. The id is the breadcrumb. */}
      <Stack direction="horizontal" align="center" gap="cozy" minWidth="none">
        <ProviderLogo provider={integration.provider} size="lg" />
        <Stack gap="tight" minWidth="none">
          <Heading variant="title">{integration.display_name}</Heading>
          {/* Each fact has its own mark and the gap between them does the separating. */}
          <Stack direction="horizontal" align="center" gap="comfortable" wrap>
            <Text as="span" size="supporting" color="subtle">
              {ACCOUNT_KIND[integration.provider]}
            </Text>
            <Stack direction="horizontal" align="center" gap="tight">
              <Icon name="zap" size="xs" color="subtle" label="" />
              <MetaLink
                href={
                  integration.trigger_source
                    ? APP_ROUTES.triggersOnSource(integration.trigger_source)
                    : APP_ROUTES.triggers
                }
              >
                {plural(integration.triggers, 'trigger')}
              </MetaLink>
            </Stack>
            <Stack direction="horizontal" align="center" gap="tight">
              <Icon name="bot" size="xs" color="subtle" label="" />
              <MetaLink href={APP_ROUTES.agents.list}>
                {plural(integration.agents, 'agent')}
              </MetaLink>
            </Stack>
            {integration.connection && (
              <Stack direction="horizontal" align="center" gap="tight">
                <Icon name="key" size="xs" color="subtle" label="" />
                <MetaLink
                  href={APP_ROUTES.integrations.tab('connections', {
                    [CONNECTION_PARAM]: integration.connection,
                  })}
                >
                  {`Connection ${integration.connection}`}
                </MetaLink>
              </Stack>
            )}
            {integration.mcp_server && (
              <Stack direction="horizontal" align="center" gap="tight">
                <Icon name="server" size="xs" color="subtle" label="" />
                <MetaLink href={APP_ROUTES.mcpGateway.server(integration.mcp_server)}>
                  {`MCP server ${integration.mcp_server}`}
                </MetaLink>
              </Stack>
            )}
          </Stack>
        </Stack>
      </Stack>

      {fault !== undefined && <Alert variant={faultVariant(fault)}>{fault.message}</Alert>}

      {integration.account_linking.enabled && (
        <IntegrationPeopleTab name={integration.name} provider={integration.provider} />
      )}
    </Stack>
  );
}
