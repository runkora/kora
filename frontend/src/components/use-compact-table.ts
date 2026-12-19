'use client';

/** @tier 2 — Choose stacked cells from the space inside a page or wizard, including the sidebar gutter. */
import { useEffect, useRef, useState } from 'react';

export function useCompactTable(minWidth: number) {
  const ref = useRef<HTMLDivElement>(null);
  const [compact, setCompact] = useState(false);
  useEffect(() => {
    const container = ref.current;
    if (!container || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(([entry]) => {
      if (entry) setCompact(entry.contentRect.width < minWidth);
    });
    observer.observe(container);
    return () => observer.disconnect();
  }, [minWidth]);
  return { ref, compact };
}
