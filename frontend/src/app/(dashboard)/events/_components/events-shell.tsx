'use client';

/** @tier 3 — events-scoped. Client boundary: holds the filters and runs the live feed. */

import { useEffect, useState } from 'react';
import { APP_ROUTES } from '@runkora/lib/routing';
import type { EventFilters } from '../_types';
import { useEventFeed } from '../_hooks/use-event-feed';
import { fetchEventTypes } from '../_services/events-api';
import type { InitialEvents } from '../_hooks/use-event-feed';
import { EventsPage } from './events-page';

/** How long the search box waits for typing to stop before it asks the server. */
const SEARCH_DEBOUNCE_MS = 300;

interface EventsShellProps {
  initial: InitialEvents;
  initialFilters: EventFilters;
  traceUrlTemplate: string;
}

export function EventsShell({ initial, initialFilters, traceUrlTemplate }: EventsShellProps) {
  // The catalog loads after the page renders. Until then the filter offers the types the feed has shown.
  const [eventTypes, setEventTypes] = useState<string[]>([]);
  useEffect(() => {
    void fetchEventTypes().then(setEventTypes);
  }, []);
  const [filters, setFilters] = useState(initialFilters);
  const { query, exactSubject } = filters;
  const [settled, setSettled] = useState({ query, exactSubject });
  useEffect(() => {
    // An emptied box settles at once, so text typed right after it is not overtaken by the old query.
    const wait = query === '' ? 0 : SEARCH_DEBOUNCE_MS;
    const timer = setTimeout(() => setSettled({ query, exactSubject }), wait);
    return () => clearTimeout(timer);
  }, [query, exactSubject]);
  // Clearing the search resumes live at once, without the debounce.
  const feed = useEventFeed(query === '' ? filters : { ...filters, ...settled }, initial);

  return (
    <EventsPage
      feed={feed}
      filters={filters}
      onFiltersChange={(next) => {
        // A refresh after leaving a linked search must not restore that search.
        if (initial.key && window.location.search)
          window.history.replaceState(null, '', APP_ROUTES.events);
        setFilters(next);
      }}
      eventTypes={eventTypes}
      traceUrlTemplate={traceUrlTemplate}
    />
  );
}
