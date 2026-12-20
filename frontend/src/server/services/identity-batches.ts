import 'server-only';

// Directory names, profiles and token attribution share the identity service's
// 100-ID request limit. Keep at most four lookups in flight per collection.
export const IDENTITY_BATCH_SIZE = 100;
const LOOKUPS_IN_FLIGHT = 4;

export async function* identityBatches<T>(
  ids: string[],
  lookup: (encodedIds: string) => Promise<T>,
) {
  const unique = [...new Set(ids.filter(Boolean))];
  for (let start = 0; start < unique.length;) {
    const requests: Promise<T>[] = [];
    for (
      let i = 0;
      i < LOOKUPS_IN_FLIGHT && start < unique.length;
      i++, start += IDENTITY_BATCH_SIZE
    ) {
      requests.push(
        lookup(encodeURIComponent(unique.slice(start, start + IDENTITY_BATCH_SIZE).join(','))),
      );
    }
    yield* await Promise.all(requests);
  }
}
