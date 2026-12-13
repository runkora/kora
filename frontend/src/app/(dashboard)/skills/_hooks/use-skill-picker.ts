'use client';

import { useCallback, useEffect, useState } from 'react';
import type { SkillSummary } from '@runkora/shared/api';
import { fetchSkills } from '../_services/skills-api';
import { toSearch, type SkillsOverview, type SkillsLoadError } from '../_types';
import { SEARCH_DEBOUNCE_MS } from './use-skills';

interface SkillPickerState {
  /** Every page loaded so far for the current search, in title order. */
  skills: SkillSummary[];
  total: number;
  loading: boolean;
  loadingMore: boolean;
  error: SkillsLoadError | null;
  failures: SkillsOverview['failures'];
  query: string;
  setQuery(text: string): void;
  loadMore(): void;
  retry(): void;
}

/** The catalog across every Marketplace, searched on the server and loaded a page at a time. */
export function useSkillPicker(): SkillPickerState {
  const [query, setQuery] = useState('');
  const [search, setSearch] = useState('');
  const [skills, setSkills] = useState<SkillSummary[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [error, setError] = useState<SkillsLoadError | null>(null);
  const [failures, setFailures] = useState<SkillsOverview['failures']>([]);
  const [attempt, setAttempt] = useState(0);
  // The request on screen; it loads until its answer lands.
  const request = `${search}\n${page}\n${attempt}`;
  const [answered, setAnswered] = useState<string | null>(null);
  const loading = answered !== request;

  useEffect(() => {
    const next = toSearch(query);
    if (next === search) return;
    const timer = setTimeout(() => {
      setSearch(next);
      setPage(1);
    }, SEARCH_DEBOUNCE_MS);
    return () => clearTimeout(timer);
  }, [query, search]);

  // Page 1 replaces the list; a later page adds to it. A newer request aborts the one in flight.
  useEffect(() => {
    const controller = new AbortController();
    void fetchSkills({ marketplace: '', favourites: false, search, page }, controller.signal).then(
      (result) => {
        if (controller.signal.aborted) return;
        setAnswered(request);
        setError(result.error);
        if (result.error) return;
        setFailures(result.data.failures ?? []);
        setTotal(result.data.total);
        setSkills((prev) => (page === 1 ? result.data.skills : [...prev, ...result.data.skills]));
      },
    );
    return () => controller.abort();
  }, [request, search, page]);

  const loadMore = useCallback(() => {
    if (!loading && skills.length < total) setPage((p) => p + 1);
  }, [loading, skills.length, total]);

  // A recovered Marketplace can change the order of every page.
  const retry = useCallback(() => {
    setPage(1);
    setAttempt((n) => n + 1);
  }, []);

  return {
    skills,
    total,
    loading: loading && page === 1,
    loadingMore: loading && page > 1,
    error,
    failures,
    query,
    setQuery,
    loadMore,
    retry,
  };
}
