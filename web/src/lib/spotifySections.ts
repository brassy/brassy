import { Disc3, Heart, House, Library, Podcast, Users } from '@lucide/vue';
import type { RouteLocationRaw } from 'vue-router';

/**
 * The sections of the Spotify page, in the order the sidebar and the tab strip list them. Each is
 * /spotify/<section>; Home, whose section is empty, is /spotify.
 */
export const spotifySections = [
  { section: '', label: 'Home', icon: House },
  { section: 'playlists', label: 'Playlists', icon: Library },
  { section: 'liked', label: 'Liked Songs', icon: Heart },
  { section: 'albums', label: 'Albums', icon: Disc3 },
  { section: 'artists', label: 'Artists', icon: Users },
  { section: 'podcasts', label: 'Podcasts', icon: Podcast },
] as const;

export type SpotifySection = (typeof spotifySections)[number]['section'];

/** The section a route's section param names: Home for a missing, empty or unknown one. */
export function spotifySection(param: unknown): SpotifySection {
  return spotifySections.find((s) => s.section && s.section === param)?.section ?? '';
}

/** Where a section's link goes. */
export function spotifySectionRoute(section: SpotifySection): RouteLocationRaw {
  return section ? { name: 'spotify', params: { section } } : { name: 'spotify' };
}
