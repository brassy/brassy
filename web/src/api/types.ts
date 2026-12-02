import type { components } from './schema';

type S = components['schemas'];

export type AlbumSummary = S['AlbumSummary'];
export type Album = S['Album'];
export type AlbumFolder = S['AlbumFolder'];
export type Track = S['Track'];
export type ArtistSummary = S['ArtistSummary'];
export type Artist = S['Artist'];
export type Genre = S['Genre'];
export type Folder = S['Folder'];
export type SearchResult = S['SearchResult'];
export type Play = S['Play'];
export type Stats = S['Stats'];
export type Device = S['Device'];
export type Session = S['Session'];
export type QueuePage = S['QueuePage'];
export type PlaylistSummary = S['PlaylistSummary'];
export type Playlist = S['Playlist'];
export type ScanStatus = S['ScanStatus'];
export type Settings = S['Settings'];
export type Root = S['Root'];
export type ReplayGain = S['ReplayGain'];
export type SystemInfo = S['SystemInfo'];
export type User = S['User'];
export type AuthStatus = S['AuthStatus'];
export type Credential = S['Credential'];
export type LoginSession = S['LoginSession'];
export type Page<T> = { items: T[]; total: number; next: string | null };

/** What a star or rating applies to. */
export type StarKind = 'track' | 'album' | 'artist';

export type QueueMode = 'replace' | 'append' | 'next';
export type QueueSource =
  | { trackIds: number[] }
  | { albumId: number }
  | { artistId: number }
  | { playlistId: number }
  | { folder: string };
