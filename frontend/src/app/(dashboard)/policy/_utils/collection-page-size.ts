// Keep grant budget bookmarks aligned with the original policy pages.
export const POLICY_PAGE_SIZE = 500;

export const ASSIGNMENTS_PER_PAGE = 50;

export function assignmentPagination(total: number, limit = ASSIGNMENTS_PER_PAGE) {
  if (total <= limit) return undefined;
  return {
    pageSizeOptions: [...new Set([25, limit, 100])].sort((a, b) => a - b),
    defaultPageSize: limit,
  };
}
