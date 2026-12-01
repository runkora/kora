// The Integrations page. The connections and MCP servers are read here, under the caller's
// session, and stream into their tabs. The integrations list loads in the browser.

import { getSession, isSessionValid } from '@runkora/server/session';
import { fetchConnections } from '../connections/_services/connections-server';
import { fetchMcpServers } from '../mcp-gateway/_services/mcp-server';
import {
  IntegrationsTabs,
  type ConnectionsData,
  type McpServersData,
} from './_components/integrations-tabs';

async function readConnections(token: string, tenantId: string): Promise<ConnectionsData> {
  const result = await fetchConnections(token, tenantId);
  return result.ok
    ? { rows: result.rows, error: null, usedByError: result.usedByError }
    : { rows: [], error: result.message, usedByError: null };
}

async function readMcpServers(token: string): Promise<McpServersData> {
  const result = await fetchMcpServers(token);
  return result.ok
    ? { servers: result.servers, error: null }
    : { servers: [], error: result.message };
}

export default async function IntegrationsRoute() {
  const session = await getSession();
  if (!isSessionValid(session)) {
    const error = 'Not authenticated';
    return (
      <IntegrationsTabs
        connections={Promise.resolve({ rows: [], error, usedByError: null })}
        mcpServers={Promise.resolve({ servers: [], error })}
      />
    );
  }
  return (
    <IntegrationsTabs
      connections={readConnections(session.accessToken, session.tenantId)}
      mcpServers={readMcpServers(session.accessToken)}
    />
  );
}
