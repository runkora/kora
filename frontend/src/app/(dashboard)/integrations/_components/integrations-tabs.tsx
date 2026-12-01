'use client';

/**
 * @tier 3 — integrations-scoped. The Integrations page: the integrations, connections and MCP
 * servers lists as tabs.
 */

import { Suspense, use } from 'react';
import { useSearchParams } from 'next/navigation';
import {
  Heading,
  Skeleton,
  Stack,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Text,
} from '@runkora/hades';
import { useIntegrationSummaries } from '@runkora/components';
import type { IntegrationSummary } from '@runkora/components';
import { hasScopeCovering } from '@runkora/lib/permissions';
import {
  APP_ROUTES,
  INTEGRATIONS_TAB_PARAM,
  INTEGRATIONS_TABS,
  type IntegrationsTab,
} from '@runkora/lib/routing';
import type { McpServer } from '@runkora/shared/api';
import { usePermissions } from '../../_components/permissions-provider';
import { ConnectionsPage } from '../../connections/_components/connections-page';
import type { ConnectionRow } from '../../connections/_types';
import { McpServersPage } from '../../mcp-gateway/_components/mcp-servers-page';
import { IntegrationsPage } from './integrations-page';

const TABS: Record<IntegrationsTab, { label: string; scope?: string }> = {
  integrations: { label: 'Integrations', scope: 'platform:integrations:read' },
  connections: { label: 'Connections', scope: 'platform:connections:read' },
  'mcp-servers': { label: 'MCP servers' },
};

export interface ConnectionsData {
  rows: ConnectionRow[];
  error: string | null;
  usedByError: string | null;
}

export interface McpServersData {
  servers: McpServer[];
  error: string | null;
}

/** The server reads both lists without waiting on them, so the page renders at once. */
export interface IntegrationsTabsProps {
  connections: Promise<ConnectionsData>;
  mcpServers: Promise<McpServersData>;
}

function isTab(value: string | null): value is IntegrationsTab {
  return INTEGRATIONS_TABS.some((tab) => tab === value);
}

function ConnectionsTab({
  data,
  integrations,
}: {
  data: Promise<ConnectionsData>;
  integrations: ReadonlyMap<string, IntegrationSummary>;
}) {
  const { rows, error, usedByError } = use(data);
  return (
    <ConnectionsPage
      rows={rows}
      error={error}
      usedByError={usedByError}
      integrations={integrations}
    />
  );
}

function McpServersTab({
  data,
  integrations,
}: {
  data: Promise<McpServersData>;
  integrations: ReadonlyMap<string, IntegrationSummary>;
}) {
  const { servers, error } = use(data);
  return <McpServersPage servers={servers} error={error} integrations={integrations} />;
}

const LOADING = <Skeleton shape="block" width="full" size="xl" />;

export function IntegrationsTabs({ connections, mcpServers }: IntegrationsTabsProps) {
  const { scopes, loaded } = usePermissions();
  // Read on mount alongside the Integrations tab's own list, sharing its request.
  const integrations = useIntegrationSummaries();
  // The page's own tab writes reach useSearchParams through Next's history.replaceState patch.
  const urlTab = useSearchParams().get(INTEGRATIONS_TAB_PARAM) ?? 'integrations';

  // A tab whose list the reader cannot read is not shown. Until the session loads, none is:
  // a tab shown and then taken away would have read a list the reader may not see.
  const visible = INTEGRATIONS_TABS.filter((tab) => {
    const scope = TABS[tab].scope;
    return !scope || hasScopeCovering(scopes, scope);
  });
  // MCP servers needs no scope and is always visible.
  const selected = isTab(urlTab) && visible.includes(urlTab) ? urlTab : visible[0];

  const select = (value: string) => {
    if (!isTab(value)) return;
    // Replace keeps tab changes out of the history and skips a server render of the page.
    const href = APP_ROUTES.integrations.tab(value, new URLSearchParams(window.location.search));
    window.history.replaceState(null, '', href);
  };

  return (
    <Stack gap="comfortable">
      <Stack gap="tight">
        <Heading variant="title">Integrations</Heading>
        <Text size="supporting" color="muted">
          Events, credentials and tools from GitHub, Slack and the other systems your agents use.
        </Text>
      </Stack>
      {loaded ? (
        <Tabs value={selected} onValueChange={select}>
          <TabsList>
            {visible.map((tab) => (
              <TabsTrigger key={tab} value={tab}>
                {TABS[tab].label}
              </TabsTrigger>
            ))}
          </TabsList>
          {/* Every visible tab stays mounted and only the selected one shows, so a search
              or a selection on one tab survives a visit to another. */}
          {visible.map((tab) => (
            <TabsContent key={tab} value={tab} forceMount hidden={selected !== tab}>
              {tab === 'integrations' ? (
                <IntegrationsPage />
              ) : (
                <Suspense fallback={LOADING}>
                  {tab === 'connections' ? (
                    <ConnectionsTab data={connections} integrations={integrations} />
                  ) : (
                    <McpServersTab data={mcpServers} integrations={integrations} />
                  )}
                </Suspense>
              )}
            </TabsContent>
          ))}
        </Tabs>
      ) : (
        LOADING
      )}
    </Stack>
  );
}
