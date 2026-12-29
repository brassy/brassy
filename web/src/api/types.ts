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
export type MatchQuery = S['MatchQuery'];
export type MatchResult = S['MatchResult'];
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
  /** "Made for you" comes from Spotify's private API (experimental). */
  privateHome: boolean;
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
  privateHome?: boolean;
};

/** The account part of GET /desktop/spotify/state. */
export type SpotifyAccountState = {
  configured: boolean;
  connected: boolean;
  user: string;
  /** The account's Spotify id, which a playlist it owns names as its owner; empty until fetched. */
  id?: string;
  error: string;
  redirectUri: string;
  /** The sign-in lacks a scope the app now asks for; Connect again to allow it. */
  reconnect: boolean;
};

/** What a Soloist reported (the desktop app's soloist.Snapshot). Volume is 0 to 100. */
export type SoloistSnapshot = {
  loggedIn: boolean;
  active: boolean;
  deviceName: string;
  playing: boolean;
  track: {
    uri: string;
    name: string;
    artists: string[] | null;
    album: string;
    coverUrl: string;
    durationMs: number;
    /** Where a queued track comes from: context, queue or autoplay. */
    source?: string;
  } | null;
  /** The album or playlist the playback plays from; name and coverUrl are empty without decorations. */
  context?: { uri: string; name: string; coverUrl: string } | null;
  positionMs: number;
  volume: number;
  shuffle: boolean;
  repeatContext: boolean;
  repeatTrack: boolean;
  /** The tracks queued after the current one, the next first; absent or null when none. */
  upcoming?: NonNullable<SoloistSnapshot['track']>[] | null;
  /** The tracks played before the current one, the latest first; absent or null when none. */
  previous?: NonNullable<SoloistSnapshot['track']>[] | null;
  /** The stream Soloist last opened, read from its log; absent or null when unknown. */
  format?: SoloistFormat | null;
};

/** A stream's format as Soloist logs it: codec such as "flac" or "vorbis", bitrate in bit/s. */
export type SoloistFormat = { codec: string; bitrate: number; sampleRate: number };

/** The Soloist part of GET /desktop/spotify/state. */
export type SoloistStatus = {
  mode: SpotifySettings['soloist']['mode'];
  state:
    | 'off'
    | 'not_installed'
    | 'unsupported'
    | 'starting'
    | 'unreachable'
    | 'not_paired'
    | 'ready'
    | 'playing'
    | 'expired'
    | 'error';
  message?: string;
  deviceName: string;
  /** A connect address that isn't this Mac. */
  remote: boolean;
  snapshot: SoloistSnapshot | null;
};

export type SpotifyRepeat = 'off' | 'context' | 'track';

/** What plays on the Spotify account; url opens it on open.spotify.com, when known. */
export type SpotifyTrack = {
  uri: string;
  name: string;
  artists: string[] | null;
  /** The artists' URIs, in the order of artists; absent for an episode. */
  artistUris?: string[] | null;
  album: string;
  /** The album's URI; empty when the item has no album. */
  albumUri?: string;
  coverUrl: string;
  durationMs: number;
  /** Whether Spotify marks it explicit; absent when unknown, as for the Soloist's queue. */
  explicit?: boolean;
  url: string;
  /** In an album or playlist, the URI it lists when Spotify plays another copy, under uri. */
  linkedFrom?: string;
};

/** An album a Spotify search found; year is empty when Spotify gives no release date. */
export type SpotifyAlbumSummary = {
  uri: string;
  name: string;
  artists: string[] | null;
  artistUris?: string[] | null;
  coverUrl: string;
  year: string;
  type: 'album' | 'single' | 'compilation';
  url: string;
};

/** Which of an artist's releases GET /desktop/spotify/artist-albums lists. */
export type SpotifyReleaseGroup = 'album' | 'single' | 'compilation' | 'appears_on';

/** An artist a Spotify search found. */
export type SpotifyArtistSummary = { uri: string; name: string; coverUrl: string; url: string };

/** A show (podcast) the account saved; Spotify gives no publisher since February 2026. */
export type SpotifyShowSummary = { uri: string; name: string; coverUrl: string; url: string };

/** A playlist in GET /desktop/spotify/playlists; spotifyOwned is true for one Spotify owns, such as a mix. */
export type SpotifyPlaylistSummary = {
  uri: string;
  name: string;
  coverUrl: string;
  owner: string;
  /** The owner's Spotify id, the account's (its state's account id) for a playlist it owns. */
  ownerId: string;
  spotifyOwned: boolean;
  collaborative: boolean;
  /** Tracks may be added: the account owns the playlist or it is collaborative. */
  writable: boolean;
  total: number;
  url: string;
};

/**
 * GET /desktop/spotify/made-for-you: the mixes from Spotify's private Home. unavailable says why
 * there are none, and is empty when items is what Spotify sent.
 */
export type SpotifyMadeForYou = {
  unavailable: '' | 'off' | 'signin' | 'refused' | 'failed';
  items: SpotifyPlaylistSummary[];
};

/** What only Spotify's private API gives of an artist; unavailable is as in SpotifyMadeForYou. */
export type SpotifyArtistPage = {
  unavailable: SpotifyMadeForYou['unavailable'];
  tracks: SpotifyTrack[];
  /** The artist's own playlists. */
  playlists: SpotifyPlaylistSummary[];
  /** Others' playlists with the artist's songs. */
  featuring: SpotifyPlaylistSummary[];
  related: SpotifyArtistSummary[];
};

/** The code to approve at Spotify for the private API (POST /desktop/spotify/private/signin). */
export type SpotifyPrivateSignIn = {
  userCode: string;
  verificationUri: string;
  /** The link with the code in it; empty when Spotify gives none. */
  verificationUriComplete: string;
  expiresAt: string;
};

/** GET /desktop/spotify/private/signin. */
export type SpotifyPrivateStatus = {
  /** How the last sign-in stands or ended; empty when there was none. */
  status: '' | 'pending' | 'approved' | 'expired' | 'denied' | 'failed';
  /** A sign-in is saved, maybe an earlier one than status tells of. */
  signedIn: boolean;
};

/** The playlist POST /desktop/spotify/playlists made. */
export type SpotifyPlaylistRef = { uri: string; name: string };

/**
 * What a track of GET /desktop/spotify/recent played from. name and coverUrl are empty when
 * Spotify gave none; artists and artistUris are an album's own, missing for other kinds.
 */
export type SpotifyRecentContext = {
  uri: string;
  type: 'album' | 'playlist' | 'artist' | 'collection';
  name: string;
  coverUrl: string;
  url: string;
  artists?: string[];
  artistUris?: string[];
};

/** The track last played from a context; context is null for a track played from none. */
export type SpotifyRecentEntry = {
  track: SpotifyTrack;
  playedAt: string;
  context: SpotifyRecentContext | null;
};

/**
 * GET /desktop/spotify/recent; unavailable is reconnect when the sign-in lacks a scope. before is
 * the ?before= of the next older page, empty or missing when Spotify has no older plays.
 */
export type SpotifyRecent = { unavailable: string; entries: SpotifyRecentEntry[]; before?: string };

/** GET /desktop/spotify/top-artists; unavailable is reconnect when the sign-in lacks a scope. */
export type SpotifyTopArtists = { unavailable: string; page: SpotifyPage<SpotifyArtistSummary> };

/**
 * GET /desktop/spotify/followed-artists; unavailable is reconnect when the sign-in lacks a scope.
 * The next page starts after nextCursor, which is empty on the last one.
 */
export type SpotifyFollowedArtists = {
  unavailable: string;
  page: {
    items: SpotifyArtistSummary[];
    total: number;
    hasMore: boolean;
    nextCursor: string;
  };
};

/**
 * One page of results of one type; hasMore says a later offset finds more, and next is the offset
 * the following page starts at.
 */
export type SpotifyPage<T> = { items: T[]; total: number; hasMore: boolean; next: number };

/** GET /desktop/spotify/search: a page of each type asked for, null for the others. */
export type SpotifySearchResult = {
  tracks: SpotifyPage<SpotifyTrack> | null;
  albums: SpotifyPage<SpotifyAlbumSummary> | null;
  artists: SpotifyPage<SpotifyArtistSummary> | null;
};

/**
 * What the Spotify page opens: the tracks of an album, playlist or Liked Songs (collection), the
 * episodes of a show, or an artist's albums.
 */
export type SpotifyBrowseTarget = {
  type: 'album' | 'artist' | 'playlist' | 'collection' | 'show';
  uri: string;
  name: string;
  coverUrl: string;
  /** An album's artists, for its header. */
  artists?: string[];
  artistUris?: string[];
};

/** A result type of GET /desktop/spotify/search. */
export type SpotifySearchType = 'track' | 'album' | 'artist';

/** GET /desktop/spotify/queue: the account's upcoming tracks, the next first. */
export type SpotifyQueue = { tracks: SpotifyTrack[] };

/** GET /desktop/spotify/library/contains: whether each URI asked is in the library, in order. */
export type SpotifyLibraryContains = { saved: boolean[] };

/**
 * GET /desktop/spotify/context: an album, playlist, artist, show (its episodes) or Liked Songs
 * (type collection), with up to 500 of its tracks in order (a show's episodes, newest first).
 * tracks is null when Spotify gives none: unavailable is reconnect when the sign-in lacks a scope,
 * restricted when Spotify refused the list or has none (an artist). total is the count Spotify
 * reports.
 */
export type SpotifyContext = {
  uri: string;
  type: 'album' | 'playlist' | 'artist' | 'collection' | 'show';
  name: string;
  owner: string;
  /** A playlist's owner's id; empty for the other types. */
  ownerId?: string;
  coverUrl: string;
  url: string;
  total: number;
  tracks: SpotifyTrack[] | null;
  unavailable: '' | 'reconnect' | 'restricted';
  /** An album's release date: YYYY, YYYY-MM or YYYY-MM-DD. */
  releaseDate?: string;
  /** An album's copyright statements: type C is the copyright, P the sound recording's. */
  copyrights?: { text: string; type: string }[];
  /** A playlist's version of its items, which an edit sends back. */
  snapshotId?: string;
  /** A playlist's description and visibility, which the edit form starts from. */
  description?: string;
  public?: boolean;
  collaborative?: boolean;
  /** Every item of a playlist is listed, none cut off or skipped. */
  complete?: boolean;
};

export type SpotifyPlayer = {
  /** restricted: the device takes no commands from the app. */
  device: {
    id: string;
    name: string;
    type: string;
    volume: number | null;
    restricted: boolean;
  } | null;
  playing: boolean;
  track: SpotifyTrack | null;
  /** What the track plays from; type is album, playlist, artist, collection, show or another value. */
  context?: { uri: string; type: string } | null;
  positionMs: number;
  shuffle: boolean;
  repeat: SpotifyRepeat;
};

/** A Spotify Connect device of the account; soloist marks the app's Soloist. */
export type SpotifyDevice = {
  id: string;
  name: string;
  type: string;
  active: boolean;
  volume: number | null;
  restricted: boolean;
  soloist: boolean;
};

/** GET /desktop/spotify/state. player is null when nothing plays or no account is connected. */
export type SpotifyState = {
  soloist: SoloistStatus;
  account: SpotifyAccountState;
  player: SpotifyPlayer | null;
  devices: SpotifyDevice[] | null;
};

/** An action of POST /desktop/spotify/player/{action} and its argument. */
export type SpotifyPlayerAction =
  | { action: 'pause' | 'next' | 'previous' }
  | {
      action: 'play';
      contextUri?: string;
      offsetUri?: string;
      /** Plays this track, then nextUris; never with contextUri or offsetUri. */
      trackUri?: string;
      /** Up to 99 tracks to play after trackUri. */
      nextUris?: string[];
      /** Starts this far into the track; needs contextUri or trackUri. */
      positionMs?: number;
      deviceId?: string;
    }
  | { action: 'seek'; positionMs: number }
  | { action: 'volume'; volume: number }
  | { action: 'shuffle'; enabled: boolean }
  | { action: 'repeat'; mode: SpotifyRepeat };

/** The body of POST /desktop/spotify/soloist: a Soloist command and its argument. */
export type SoloistCommand =
  | { command: 'play' | 'pause' | 'skip_next' | 'skip_prev' }
  | { command: 'seek'; positionMs: number }
  | { command: 'set_volume'; volume: number }
  | { command: 'set_shuffle' | 'set_repeat_context' | 'set_repeat_track'; enabled: boolean };
