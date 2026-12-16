// The dashboard and its API route use the same query parameters. The agents
// service validates the selector and applies run visibility before aggregation.
export const skillUsageFields = [
  'bundle',
  'marketplace',
  'path',
  'period',
  'page',
  'q',
  'sort',
  'dir',
  'agent',
  'skill',
  'in_bundle',
  'calls',
] as const;

type SkillUsageQuery = Partial<
  Record<(typeof skillUsageFields)[number], string | readonly string[]>
>;

export function skillUsageParams(query: SkillUsageQuery): URLSearchParams {
  const params = new URLSearchParams();
  for (const field of skillUsageFields) {
    const value = query[field];
    if (!value) continue;
    if (typeof value === 'string') params.set(field, value);
    else for (const item of value) params.append(field, item);
  }
  return params;
}
