import {
  AudioLines,
  CircleUser,
  Disc3,
  Folder,
  Heart,
  History,
  House,
  Library,
  ListMusic,
  MonitorSpeaker,
  Search,
  Settings,
  Tags,
  UserCog,
  Users,
} from '@lucide/vue';
import { desktopPlayerId } from '@/lib/desktop';
import { spotifyOnly, spotifyOnlyRoutes } from '@/lib/spotifyOnly';

/** Shown only in the desktop app (see inThisApp). */
const spotify = { name: 'spotify', label: 'Spotify', icon: AudioLines, desktop: true } as const;

export const navItems = [
  { name: 'home', label: 'Home', icon: House },
  { name: 'albums', label: 'Albums', icon: Disc3 },
  { name: 'artists', label: 'Artists', icon: Users },
  { name: 'genres', label: 'Genres', icon: Tags },
  { name: 'folders', label: 'Folders', icon: Folder },
  { name: 'playlists', label: 'Playlists', icon: Library },
  { name: 'favourites', label: 'Favourites', icon: Heart },
  { name: 'history', label: 'History', icon: History },
  { name: 'queue', label: 'Queue', icon: ListMusic },
  spotify,
] as const;

/** The phone bottom bar; everything else is under More (mobileMoreItems). */
export const mobileNavItems = [
  { name: 'home', label: 'Home', icon: House },
  { name: 'albums', label: 'Albums', icon: Disc3 },
  { name: 'artists', label: 'Artists', icon: Users },
  { name: 'search', label: 'Search', icon: Search },
] as const;

export const mobileMoreItems = [
  { name: 'genres', label: 'Genres', icon: Tags },
  { name: 'folders', label: 'Folders', icon: Folder },
  { name: 'playlists', label: 'Playlists', icon: Library },
  { name: 'favourites', label: 'Favourites', icon: Heart },
  { name: 'history', label: 'History', icon: History },
  { name: 'queue', label: 'Queue', icon: ListMusic },
  { name: 'devices', label: 'Devices', icon: MonitorSpeaker },
  spotify,
  { name: 'settings', label: 'Settings', icon: Settings },
] as const;

/**
 * The entries to show: those marked desktop only inside the desktop app, and only those that work
 * without a server in Spotify-only mode.
 */
export function inThisApp<T extends { name: string }>(items: readonly T[]): readonly T[] {
  if (spotifyOnly.value) return items.filter((i) => spotifyOnlyRoutes.includes(i.name));
  return desktopPlayerId() ? items : items.filter((i) => !('desktop' in i && i.desktop));
}

/** Shown only when logins are on; Users only to admins. */
export const accountItems = [
  { name: 'account', label: 'Account', icon: CircleUser, admin: false },
  { name: 'users', label: 'Users', icon: UserCog, admin: true },
] as const;

/** Routes under More, including detail pages, so More shows as current there. */
export const mobileMoreRoutes: readonly string[] = [
  ...mobileMoreItems.map((i) => i.name),
  ...accountItems.map((i) => i.name),
  'genre',
  'playlist',
  'now-playing',
];
