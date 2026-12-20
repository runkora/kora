import { getSession, isSessionValid } from '@runkora/server/session';
import { fetchStats } from '../_services/policy-server';
import { OverviewTab } from '../_components/overview-tab';

export default async function PolicyOverviewPage() {
  const session = await getSession();
  if (!isSessionValid(session)) return <OverviewTab stats={null} />;
  const stats = await fetchStats(session.accessToken, session.tenantId);
  return <OverviewTab stats={stats.ok ? stats.data : null} />;
}
