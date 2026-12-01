// The connections list is a tab of the Integrations page. Old links land on that tab.

import { redirect } from 'next/navigation';
import { APP_ROUTES } from '@runkora/lib/routing';

export default async function ConnectionsRedirect({
  searchParams,
}: {
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  redirect(APP_ROUTES.integrations.tab('connections', await searchParams));
}
