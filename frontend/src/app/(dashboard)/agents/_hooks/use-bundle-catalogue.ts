'use client';

import { useEffect, useEffectEvent } from 'react';
import { fetchSkillBundles } from '../_services/agents-api';

/** The editor opens bundle management in another tab. Refresh the choices on return and keep the draft. */
export function useBundleCatalogue(
  onLoad: (result: Awaited<ReturnType<typeof fetchSkillBundles>>) => void,
) {
  const apply = useEffectEvent(onLoad);
  useEffect(() => {
    let latest = 0;
    const refresh = () => {
      const request = ++latest;
      void fetchSkillBundles().then((result) => {
        if (request === latest) apply(result);
      });
    };
    refresh();
    window.addEventListener('focus', refresh);
    return () => {
      latest++;
      window.removeEventListener('focus', refresh);
    };
  }, []);
}
