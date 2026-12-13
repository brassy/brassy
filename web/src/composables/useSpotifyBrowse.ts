import { computed, inject, readonly, ref } from 'vue';
import { routerKey } from 'vue-router';
import type {
  SpotifyAlbumSummary,
  SpotifyArtistSummary,
  SpotifyBrowseTarget,
  SpotifyShowSummary,
  SpotifyTrack,
} from '@/api/types';
import { useSpotifySearch } from '@/composables/useSpotifySearch';

// The albums and artists opened on the Spotify page, the last shown; Back pops one. Shared so that
// a name in a search result, the queue or the now-playing track opens the same page.
const opened = ref<SpotifyBrowseTarget[]>([]);
// Whether the player bar opened what plays: only then does the page show it, otherwise it shows the
// home, as Spotify keeps reporting the last track and context after a pause.
const showPlaying = ref(false);
// Whether the player bar's link, which goes to /spotify, is leaving a section, or the home again,
// to show what plays: that navigation must not clear what it asked to show.
let toPlaying = false;

export function useSpotifyBrowse() {
  const current = computed(() => opened.value.at(-1));
  // A name outside the Spotify page, such as the player bar's, shows what it opens there.
  const router = inject(routerKey, null);
  const search = useSpotifySearch();
  const open = (t: SpotifyBrowseTarget) => {
    const at = router?.currentRoute.value;
    // Opened from another page, such as the Home or the queue, it starts a fresh stack: Back shows
    // the Spotify home, not a page or the playing track left open earlier (both outlive the page).
    if (at && at.name !== 'spotify') {
      opened.value = [];
      showPlaying.value = false;
    }
    // Opened from the search page, Back past the last opened page returns there; a fresh open from
    // anywhere else forgets an old search, so its Back stays on the Spotify page.
    if (at?.name === 'search') search.setFrom(at.fullPath);
    else if (!opened.value.length) search.setFrom(null);
    opened.value.push(t);
    search.show();
    if (router && at?.name !== 'spotify') void router.push({ name: 'spotify' });
  };
  return {
    current,
    open,
    /**
     * Steps back one opened page. Past the last, the page shows its home, section or what plays
     * again, or goes back to the search the first was opened from.
     */
    back: () => {
      opened.value.pop();
      if (opened.value.length) return;
      search.close();
      const from = search.from.value;
      search.setFrom(null);
      if (from && router) void router.push(from);
    },
    clear: () => (opened.value = []),
    showPlaying: readonly(showPlaying),
    /** The player bar's track: closes the search and shows what plays. */
    openPlaying: () => {
      search.close();
      showPlaying.value = true;
      const at = router?.currentRoute.value;
      toPlaying = at?.name === 'spotify';
    },
    /** Whether the navigation that just ended is the player bar's; asking ends it. */
    takeToPlaying: () => {
      const was = toPlaying;
      toPlaying = false;
      return was;
    },
    /** Nothing opened, and what plays is not shown until the player bar is clicked again. */
    reset: () => {
      opened.value = [];
      showPlaying.value = false;
    },
    openAlbum: (a: SpotifyAlbumSummary) =>
      open({
        type: 'album',
        uri: a.uri,
        name: a.name,
        coverUrl: a.coverUrl,
        artists: a.artists ?? [],
        artistUris: a.artistUris ?? [],
      }),
    /** Opens a playlist or Liked Songs, whose tracks come from the same route as an album's. */
    openContext: (uri: string, type: 'playlist' | 'collection', name: string, coverUrl: string) =>
      open({ type, uri, name, coverUrl }),
    /** Opens a saved show, whose episodes come from the same route as an album's tracks. */
    openShow: (s: SpotifyShowSummary) =>
      open({ type: 'show', uri: s.uri, name: s.name, coverUrl: s.coverUrl }),
    openArtist: (a: SpotifyArtistSummary) =>
      open({ type: 'artist', uri: a.uri, name: a.name, coverUrl: a.coverUrl }),
    /** Opens the album a track is on; false when Spotify gave the track no album. */
    openTrackAlbum: (t: SpotifyTrack) => {
      if (!t.albumUri) return false;
      open({
        type: 'album',
        uri: t.albumUri,
        name: t.album,
        coverUrl: t.coverUrl,
        artists: t.artists ?? [],
        artistUris: t.artistUris ?? [],
      });
      return true;
    },
    openArtistByUri: (uri: string, name: string) =>
      open({ type: 'artist', uri, name, coverUrl: '' }),
  };
}
