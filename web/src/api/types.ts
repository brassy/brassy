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

/** The desktop app's Spotify settings (GET /desktop/spotify/settings). The API key is never sent. */
export type SpotifySettings = {
  soloist: {
    mode: 'off' | 'launch' | 'connect';
    path: string;
    hasApiKey: boolean;
    deviceName: string;
    addr: string;
    launchSupported: boolean;
  };
  account: { clientId: string };
};

/** The body of PUT /desktop/spotify/settings. An apiKey left out keeps the saved key. */
export type SpotifySettingsUpdate = {
  soloist?: {
    mode: SpotifySettings['soloist']['mode'];
    path: string;
    apiKey?: string;
    deviceName: string;
    addr: string;
  };
  account?: { clientId: string };
};

/** The account part of GET /desktop/spotify/state. */
export type SpotifyAccountState = {
  configured: boolean;
  connected: boolean;
  user: string;
  error: string;
  redirectUri: string;
};
