import {
  Disc3,
  Folder,
  Heart,
  History,
  House,
  Library,
  ListMusic,
  Search,
  Tags,
  Users,
} from '@lucide/vue';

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
] as const;

export const mobileNavItems = [
  { name: 'home', label: 'Home', icon: House },
  { name: 'albums', label: 'Albums', icon: Disc3 },
  { name: 'artists', label: 'Artists', icon: Users },
  { name: 'search', label: 'Search', icon: Search },
  { name: 'folders', label: 'Folders', icon: Folder },
] as const;
