// The Integrations page. The connections and MCP servers are read here, under the caller's
// session, so either tab opens with its rows. The integrations list loads in the browser.

import { getSession, isSessionValid } from '@runkora/server/session';
import { fetchConnections } from '../connections/_services/connections-server';
import { fetchMcpServers } from '../mcp-gateway/_services/mcp-server';
import { IntegrationsTabs, type IntegrationsTabsProps } from './_components/integrations-tabs';

export default async function IntegrationsRoute() {
  const session = await getSession();
  if (!isSessionValid(session)) {
    const error = 'Not authenticated';
    return (
      <IntegrationsTabs
        connections={{ rows: [], error, usedByError: null }}
        mcpServers={{ servers: [], error }}
      />
    );
  }

  const [connections, servers] = await Promise.all([
    fetchConnections(session.accessToken, session.tenantId),
    fetchMcpServers(session.accessToken),
  ]);
  const props: IntegrationsTabsProps = {
    connections: connections.ok
      ? { rows: connections.rows, error: null, usedByError: connections.usedByError }
      : { rows: [], error: connections.message, usedByError: null },
    mcpServers: servers.ok
      ? { servers: servers.servers, error: null }
      : { servers: [], error: servers.message },
  };
  return <IntegrationsTabs {...props} />;
}
