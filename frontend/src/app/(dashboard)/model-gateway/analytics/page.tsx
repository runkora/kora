// RSC — fetches initial tenant-wide analytics data and model list server-side.
// Requires platform:analytics:read scope; the policy enforces this at the API layer.

import { getSession, isSessionValid } from '@runkora/server/session';
import { fetchAnalyticsFromGateway } from '../_services/analytics-server';
import { fetchModelsFromGateway } from '../_services/models-server';
import { isAnalyticsTab } from '../_types';
import { getPreferences } from '../../_preferences/preferences-server';
import { toDays } from '../../_preferences/period';
import { AnalyticsShell } from './_components/analytics-shell';

export default async function AnalyticsPage({
  searchParams,
}: {
  searchParams: Promise<{ tab?: string }>;
}) {
  const { tab } = await searchParams;
  // "principals" (the per-principal drill-down's back link) and "started-by" are the
  // deep-link targets; anything else falls back to the default Overview tab.
  const initialTab = isAnalyticsTab(tab) ? tab : 'overview';

  const session = await getSession();

  if (!isSessionValid(session)) {
    return (
      <AnalyticsShell
        initialData={null}
        initialError="Session expired. Please sign in again."
        models={[]}
        initialTab={initialTab}
      />
    );
  }

  // Only the analytics query depends on preferences (the default period), so
  // the models fetch starts immediately rather than waiting behind it.
  const modelsPromise = fetchModelsFromGateway(session.accessToken);
  const preferences = await getPreferences(session.accessToken);
  const days = toDays(preferences.analytics.defaultPeriod);

  const [analyticsResult, modelsResult] = await Promise.all([
    fetchAnalyticsFromGateway(session.accessToken, {
      days,
      granularity: 'daily',
    }),
    modelsPromise,
  ]);

  return (
    <AnalyticsShell
      initialData={analyticsResult.ok ? analyticsResult.data : null}
      initialError={analyticsResult.ok ? null : analyticsResult.message}
      models={modelsResult.ok ? modelsResult.models : []}
      initialTab={initialTab}
    />
  );
}
