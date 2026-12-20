import { computed } from 'vue';
import { useRoute } from 'vue-router';
import type { SearchScope } from '@/lib/searchScope';
import { desktopPlayerId } from '@/lib/desktop';
import { spotifyOnly } from '@/lib/spotifyOnly';
import { useSpotifyStore } from '@/stores/spotify';

/**
 * Whether the search covers Spotify, and the scope the search page's URL asks for (`in`). Spotify
 * is searched only in the desktop app with a connected account; elsewhere the search is the
 * library's alone, and `in` is ignored. In Spotify-only mode the search is Spotify's alone.
 */
export function useSearchScope() {
  const route = useRoute();
  const spotify = useSpotifyStore();
  const desktop = !!desktopPlayerId();
  const spotifyOn = computed(() => desktop && !!spotify.account?.connected);
  const scope = computed<SearchScope>(() => {
    const v = route.query.in;
    if (spotifyOnly.value) return 'spotify';
    if (!spotifyOn.value || route.name !== 'search') return 'all';
    return v === 'spotify' || v === 'library' ? v : 'all';
  });
  return { spotifyOn, scope };
}

/** The search page's query for a term and scope: `in` only when it is not All. */
export function searchQuery(term: string, scope: SearchScope) {
  const query: Record<string, string> = {};
  if (term) query.q = term;
  if (scope !== 'all') query.in = scope;
  return query;
}
