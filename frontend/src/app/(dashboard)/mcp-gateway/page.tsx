// The MCP servers list is a tab of the Integrations page. Old links land on that tab.

import { redirect } from 'next/navigation';
import { APP_ROUTES } from '@runkora/lib/routing';

export default async function McpServersRedirect({
  searchParams,
}: {
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  redirect(APP_ROUTES.integrations.tab('mcp-servers', await searchParams));
}
