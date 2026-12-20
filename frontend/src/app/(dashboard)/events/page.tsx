// RSC: loads the newest page of events so the page renders with real data. The live stream
// opens in the browser.

import { getSession, isSessionValid } from '@runkora/server/session';
import { EVENT_PAGE_SIZE, eventFiltersFromLink, filterParams } from './_types';
import { loadEventPage } from './_services/events-server';
import { EventsShell } from './_components/events-shell';

export default async function EventsRoute({
  searchParams,
}: {
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  const session = await getSession();
  const initialFilters = eventFiltersFromLink(await searchParams);
  const key = filterParams(initialFilters).toString();
  const query = new URLSearchParams(key);
  query.set('limit', String(EVENT_PAGE_SIZE));
  const result = isSessionValid(session)
    ? await loadEventPage(session.accessToken, query)
    : ({ ok: false, status: 401, message: 'Session expired. Sign in again.' } as const);

  return (
    <EventsShell
      key={initialFilters.exactSubject ? `subject:${key}` : key}
      initialFilters={initialFilters}
      initial={{
        key,
        page: result.ok ? result.data : null,
        error: result.ok ? null : result.message,
      }}
      traceUrlTemplate={process.env.KORA_TRACE_URL_TEMPLATE ?? ''}
    />
  );
}
