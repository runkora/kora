import 'server-only';
import { hasScopeCovering } from '@runkora/lib/permissions';
import { loadIntegrationDirectory } from '../../integrations/_services/integrations-server';
import { fetchEffectiveScopes } from './policy-server';

// Vocabulary entries describe a tenant. Only the viewer's effective permissions allow a directory lookup.
export async function permissionDirectory(
  token: string,
  options: string[],
  viewerScopes?: string[],
) {
  if (!options.some((s) => /^(connection|mcp):/.test(s))) return;
  if (!viewerScopes) {
    const viewer = await fetchEffectiveScopes(token).catch(() => undefined);
    if (!viewer?.ok) return;
    viewerScopes = viewer.data.scopes;
  }
  if (!hasScopeCovering(viewerScopes, 'platform:integrations:read')) return;
  const directory = await loadIntegrationDirectory(token).catch(() => undefined);
  return directory?.map(({ name, provider, display_name, connection, mcp_server }) => ({
    name,
    provider,
    display_name,
    connection,
    mcp_server,
  }));
}
