'use client';

import { useCallback, useEffect, useRef, useState } from 'react';
import type { IntegrationMember } from '@runkora/shared/api';
import { fetchIntegrationMembers } from '../_services/integrations-api';
import { MEMBERS_PAGE_SIZE } from '../_types';
import type { LoadError, MembersQuery } from '../_types';

const SEARCH_DEBOUNCE_MS = 250;

type LinkFilter = MembersQuery['state'];

/** The members read so far for one search and filter. */
interface Loaded {
  key: string;
  members: IntegrationMember[];
  /** How many members match the search and the filter. */
  total: number;
  /** The last page read. */
  page: number;
  error: LoadError | null;
}

export interface IntegrationPeopleState {
  /** The members read so far. More load as the table pages past them. */
  members: IntegrationMember[];
  /** The tenant's linked members and all its members, from the read with no search and no filter. */
  counts: { linked: number; everyone: number } | null;
  /** The current search and filter are being read. */
  loading: boolean;
  loadingMore: boolean;
  hasMore: boolean;
  error: LoadError | null;
  search: string;
  setSearch(search: string): void;
  filter: LinkFilter;
  setFilter(filter: LinkFilter): void;
  loadMore(): void;
}

/** The People table's data, searched, filtered and paged by identity through the BFF. */
export function useIntegrationPeople(name: string): IntegrationPeopleState {
  const [search, setSearch] = useState('');
  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<LinkFilter>('');
  const [loaded, setLoaded] = useState<Loaded | null>(null);
  const [counts, setCounts] = useState<IntegrationPeopleState['counts']>(null);
  const [loadingMore, setLoadingMore] = useState(false);

  const key = `${name}\n${query}\n${filter}`;
  // Counts the views. A next page answers for the view it was asked in, and a
  // view left and opened again is a new one.
  const view = useRef(0);

  useEffect(() => {
    const timer = window.setTimeout(() => setQuery(search.trim()), SEARCH_DEBOUNCE_MS);
    return () => window.clearTimeout(timer);
  }, [search]);

  useEffect(() => {
    view.current += 1;
    const controller = new AbortController();
    void fetchIntegrationMembers(
      name,
      { search: query, state: filter, page: 1 },
      controller.signal,
    ).then((result) => {
      if (controller.signal.aborted) return;
      setLoadingMore(false);
      setLoaded({
        key,
        members: result.data?.members ?? [],
        total: result.data?.total ?? 0,
        page: 1,
        error: result.error,
      });
      if (result.data && query === '' && filter === '') {
        setCounts({ linked: result.data.linked, everyone: result.data.total });
      }
    });
    return () => controller.abort();
  }, [name, query, filter, key]);

  const ready = loaded !== null && loaded.key === key ? loaded : null;

  const loadMore = useCallback(() => {
    if (ready === null || loadingMore) return;
    setLoadingMore(true);
    const page = ready.page + 1;
    const asked = view.current;
    void fetchIntegrationMembers(name, { search: query, state: filter, page }).then((result) => {
      if (view.current !== asked) return;
      setLoadingMore(false);
      // A failed page keeps the rows already shown; the next button asks again.
      if (result.data === null) return;
      setLoaded({ ...ready, members: [...ready.members, ...result.data.members], page });
    });
  }, [ready, loadingMore, name, query, filter]);

  return {
    members: ready?.members ?? [],
    counts,
    loading: ready === null,
    loadingMore,
    hasMore: ready !== null && ready.page * MEMBERS_PAGE_SIZE < ready.total,
    error: ready?.error ?? null,
    search,
    setSearch,
    filter,
    setFilter,
    loadMore,
  };
}
