import { useQuery } from '@tanstack/vue-query';
import { computed, type MaybeRefOrGetter, toValue } from 'vue';
import { api } from '@/api/client';
import type { MatchQuery, MatchResult } from '@/api/types';

/** The most items POST /library/match takes at once. */
const maxBatch = 50;

type Pending = {
  item: MatchQuery;
  resolve: (r: MatchResult) => void;
  reject: (e: unknown) => void;
};
let pending: Pending[] = [];

/** Sends the lookups made in one tick together, so a grid of cards asks once per 50. */
function flush() {
  const batch = pending;
  pending = [];
  for (let i = 0; i < batch.length; i += maxBatch) {
    const part = batch.slice(i, i + maxBatch);
    api.matchLibrary(part.map((p) => p.item)).then(
      ({ results }) => part.forEach((p, j) => p.resolve(results[j] ?? {})),
      (e) => part.forEach((p) => p.reject(e)),
    );
  }
}

function lookup(item: MatchQuery): Promise<MatchResult> {
  return new Promise((resolve, reject) => {
    if (!pending.length) queueMicrotask(flush);
    pending.push({ item, resolve, reject });
  });
}

/**
 * The local artist, and album, that a Spotify artist and album name: empty until known, and when
 * the library holds neither. Refetched when the library changes, as its key is not a spotify- one.
 */
export function useLibraryMatch(item: MaybeRefOrGetter<MatchQuery | null>) {
  const q = useQuery({
    queryKey: computed(() => {
      const it = toValue(item);
      return ['library-match', it?.artist ?? '', it?.album ?? ''];
    }),
    queryFn: () => lookup(toValue(item)!),
    enabled: computed(() => !!toValue(item)?.artist),
    staleTime: 10 * 60_000,
  });
  return computed<MatchResult>(() => (toValue(item)?.artist ? (q.data.value ?? {}) : {}));
}
