'use client';

/**
 * @tier 3 — integrations-scoped. The Integrations page: the integrations, connections and MCP
 * servers lists as tabs.
 */

import { useState } from 'react';
import { useSearchParams } from 'next/navigation';
import { Heading, Stack, Tabs, TabsContent, TabsList, TabsTrigger, Text } from '@runkora/hades';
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

export interface IntegrationsTabsProps {
  connections: { rows: ConnectionRow[]; error: string | null; usedByError: string | null };
  mcpServers: { servers: McpServer[]; error: string | null };
}

function isTab(value: string | null): value is IntegrationsTab {
  return INTEGRATIONS_TABS.some((tab) => tab === value);
}

export function IntegrationsTabs({ connections, mcpServers }: IntegrationsTabsProps) {
  const { scopes, loaded } = usePermissions();
  const urlTab = useSearchParams().get(INTEGRATIONS_TAB_PARAM) ?? 'integrations';
  const [chosen, setChosen] = useState(urlTab);
  // A link to another tab of this page moves the selection; the page's own writes do not.
  const [seenUrlTab, setSeenUrlTab] = useState(urlTab);
  if (urlTab !== seenUrlTab) {
    setSeenUrlTab(urlTab);
    setChosen(urlTab);
  }

  // A tab whose list the reader cannot read is not shown. Before the session loads, all are.
  const visible = INTEGRATIONS_TABS.filter((tab) => {
    const scope = TABS[tab].scope;
    return !loaded || !scope || hasScopeCovering(scopes, scope);
  });
  const selected =
    isTab(chosen) && visible.includes(chosen) ? chosen : (visible[0] ?? 'mcp-servers');

  const select = (value: string) => {
    if (!isTab(value)) return;
    setChosen(value);
    // Replace keeps tab changes out of the history and skips a server render of the page.
    const href = APP_ROUTES.integrations.tab(value, new URLSearchParams(window.location.search));
    window.history.replaceState(null, '', href);
  };

  return (
    <Stack gap="comfortable">
      <Stack gap="tight">
        <Heading variant="title">Integrations</Heading>
        <Text size="supporting" color="muted">
          Events, credentials and tools from the systems your agents use.
        </Text>
      </Stack>
      <Tabs value={selected} onValueChange={select}>
        <TabsList>
          {visible.map((tab) => (
            <TabsTrigger key={tab} value={tab}>
              {TABS[tab].label}
            </TabsTrigger>
          ))}
        </TabsList>
        <TabsContent value="integrations">
          <IntegrationsPage />
        </TabsContent>
        <TabsContent value="connections">
          <ConnectionsPage
            rows={connections.rows}
            error={connections.error}
            usedByError={connections.usedByError}
          />
        </TabsContent>
        <TabsContent value="mcp-servers">
          <McpServersPage servers={mcpServers.servers} error={mcpServers.error} />
        </TabsContent>
      </Tabs>
    </Stack>
  );
}
