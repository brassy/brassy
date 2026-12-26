import type {
  Album,
  AlbumSummary,
  Artist,
  ArtistSummary,
  AuthStatus,
  Credential,
  Device,
  Folder,
  Genre,
  LoginSession,
  MatchQuery,
  MatchResult,
  Page,
  Playlist,
  Play,
  PlaylistSummary,
  QueueMode,
  QueuePage,
  QueueSource,
  ScanStatus,
  SearchResult,
  Session,
  StarKind,
  ReplayGain,
  Root,
  Settings,
  SpotifyAccountState,
  SpotifyAlbumSummary,
  SpotifyContext,
  SoloistCommand,
  SpotifyFollowedArtists,
  SpotifyMadeForYou,
  SpotifyPage,
  SpotifyPlaylistRef,
  SpotifyPlaylistSummary,
  SpotifyPrivateSignIn,
  SpotifyPrivateStatus,
  SpotifyRecent,
  SpotifyReleaseGroup,
  SpotifyArtistPage,
  SpotifyTrack,
  SpotifyPlayerAction,
  SpotifyLibraryContains,
  SpotifyQueue,
  SpotifySearchResult,
  SpotifySearchType,
  SpotifySettings,
  SpotifySettingsUpdate,
  SpotifyShowSummary,
  SpotifyState,
  SpotifyTopArtists,
  Stats,
  SystemInfo,
  Track,
  User,
} from './types';

const BASE = '/api/v1';

export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
  ) {
    super(message);
  }
}

type Params = Record<string, string | number | boolean | undefined | null>;

let onUnauthorized: (() => void) | null = null;

/**
 * Sets what happens when the API answers 401 outside /auth: the session ended or was never
 * there, so the app goes to the login page. /auth calls report their own 401s.
 */
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn;
}

/** Runs the unauthorized handler, for 401s seen outside request(), such as the event stream. */
export function reportUnauthorized() {
  onUnauthorized?.();
}

function query(params?: Params): string {
  if (!params) return '';
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== '') q.set(k, String(v));
  }
  const s = q.toString();
  return s ? `?${s}` : '';
}

async function request<T>(
  method: string,
  path: string,
  body?: unknown,
  params?: Params,
): Promise<T> {
  const res = await fetch(BASE + path + query(params), {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (res.status === 202 || res.status === 204) {
    const text = await res.text();
    return (text ? JSON.parse(text) : undefined) as T;
  }
  const data = await res.json().catch(() => undefined);
  if (res.status === 401 && !path.startsWith('/auth/')) reportUnauthorized();
  if (!res.ok) {
    const err = data?.error;
    throw new ApiError(res.status, err?.code ?? 'error', err?.message ?? res.statusText);
  }
  return data as T;
}

/**
 * Calls the desktop app's own routes. They answer errors as plain text, not the API's JSON
 * envelope, and a 401 here is never a Brassy session ending.
 */
async function desktopRequest<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch('/desktop/spotify' + path, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) {
    const text = (await res.text().catch(() => '')).trim();
    throw new ApiError(res.status, 'error', text || res.statusText);
  }
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

const enc = encodeURIComponent;

export const api = {
  stats: () => request<Stats>('GET', '/library/stats'),
  matchLibrary: (items: MatchQuery[]) =>
    request<{ results: MatchResult[] }>('POST', '/library/match', { items }),
  albums: (p: Params) => request<Page<AlbumSummary>>('GET', '/albums', undefined, p),
  album: (id: number) => request<Album>('GET', `/albums/${id}`),
  artists: (p: Params) => request<Page<ArtistSummary>>('GET', '/artists', undefined, p),
  artist: (id: number) => request<Artist>('GET', `/artists/${id}`),
  genres: () => request<Page<Genre>>('GET', '/genres'),
  genre: (id: number) => request<Genre>('GET', `/genres/${id}`),
  track: (id: number) => request<Track>('GET', `/tracks/${id}`),
  folder: (path: string) => request<Folder>('GET', '/folders', undefined, { path }),
  search: (q: string, limit = 20) =>
    request<SearchResult>('GET', '/search', undefined, { q, limit }),
  recentlyAdded: (limit = 20) =>
    request<{ items: AlbumSummary[] }>('GET', '/recent/added', undefined, { limit }),
  recentlyPlayed: (limit = 20) =>
    request<{ items: AlbumSummary[] }>('GET', '/recent/played', undefined, { limit }),
  randomAlbums: (limit = 20) =>
    request<{ items: AlbumSummary[] }>('GET', '/random/albums', undefined, { limit }),
  mostPlayedAlbums: (limit = 20) =>
    request<{ items: AlbumSummary[] }>('GET', '/most-played/albums', undefined, { limit }),
  mostPlayedTracks: (limit = 20) =>
    request<{ items: Track[] }>('GET', '/most-played/tracks', undefined, { limit }),
  history: (limit = 50, cursor?: string | null) =>
    request<Page<Play>>('GET', '/history', undefined, { limit, cursor }),
  starred: () => request<SearchResult>('GET', '/starred'),
  setStarred: (kind: StarKind, id: number, starred: boolean) =>
    request<void>(starred ? 'PUT' : 'DELETE', `/${kind}s/${id}/star`),
  setRating: (kind: StarKind, id: number, rating: number) =>
    request<void>('PUT', `/${kind}s/${id}/rating`, { rating }),

  devices: () => request<{ items: Device[] }>('GET', '/devices'),
  updateDevice: (
    id: string,
    patch: Partial<{ name: string; maxVolume: number; preferredDriver: string }>,
  ) => request<Device>('PATCH', `/devices/${enc(id)}`, patch),
  discover: () => request<void>('POST', '/devices/discover'),

  session: (id: string) => request<Session>('GET', `/sessions/${enc(id)}`),
  queue: (id: string, p?: Params) =>
    request<QueuePage>('GET', `/sessions/${enc(id)}/queue`, undefined, p),
  enqueue: (id: string, source: QueueSource, mode: QueueMode, play: boolean, startIndex?: number) =>
    request<Session>('POST', `/sessions/${enc(id)}/queue`, { ...source, mode, play, startIndex }),
  moveInQueue: (id: string, from: number, to: number) =>
    request<Session>('PATCH', `/sessions/${enc(id)}/queue`, { move: { from, to } }),
  removeFromQueue: (id: string, positions: number[]) =>
    request<Session>('PATCH', `/sessions/${enc(id)}/queue`, { remove: positions }),
  clearQueue: (id: string) => request<Session>('DELETE', `/sessions/${enc(id)}/queue`),
  play: (id: string, index?: number) =>
    request<Session>(
      'POST',
      `/sessions/${enc(id)}/play`,
      index === undefined ? undefined : { index },
    ),
  pause: (id: string) => request<Session>('POST', `/sessions/${enc(id)}/pause`),
  stop: (id: string) => request<Session>('POST', `/sessions/${enc(id)}/stop`),
  next: (id: string) => request<Session>('POST', `/sessions/${enc(id)}/next`),
  previous: (id: string) => request<Session>('POST', `/sessions/${enc(id)}/previous`),
  seek: (id: string, positionMs: number) =>
    request<Session>('POST', `/sessions/${enc(id)}/seek`, { positionMs: Math.round(positionMs) }),
  setVolume: (id: string, volume: number) =>
    request<Session>('PUT', `/sessions/${enc(id)}/volume`, { volume: Math.round(volume) }),
  setMuted: (id: string, muted: boolean) =>
    request<Session>('PUT', `/sessions/${enc(id)}/volume`, { muted }),
  setMode: (id: string, mode: { shuffle?: boolean; repeat?: 'off' | 'one' | 'all' }) =>
    request<Session>('PUT', `/sessions/${enc(id)}/mode`, mode),
  transfer: (id: string, toDeviceId: string) =>
    request<Session>('POST', `/sessions/${enc(id)}/transfer`, { toDeviceId }),

  playlists: () => request<{ items: PlaylistSummary[] }>('GET', '/playlists'),
  playlist: (id: number) => request<Playlist>('GET', `/playlists/${id}`),
  createPlaylist: (name: string, source?: QueueSource) =>
    request<Playlist>('POST', '/playlists', { name, ...source }),
  renamePlaylist: (id: number, name: string) =>
    request<Playlist>('PATCH', `/playlists/${id}`, { name }),
  deletePlaylist: (id: number) => request<void>('DELETE', `/playlists/${id}`),
  addToPlaylist: (id: number, source: QueueSource, position?: number) =>
    request<Playlist>('POST', `/playlists/${id}/items`, { ...source, position }),
  moveInPlaylist: (id: number, from: number, to: number) =>
    request<Playlist>('PATCH', `/playlists/${id}/items`, { move: { from, to } }),
  removeFromPlaylist: (id: number, positions: number[]) =>
    request<Playlist>('PATCH', `/playlists/${id}/items`, { remove: positions }),
  playlistExportUrl: (id: number) => `${BASE}/playlists/${id}/export.m3u8`,

  scanStatus: () => request<ScanStatus>('GET', '/scan'),
  startScan: (full = false) => request<ScanStatus>('POST', '/scan', { full }),
  settings: () => request<Settings>('GET', '/settings'),
  updateSettings: (musicDirs: string[]) => request<Settings>('PUT', '/settings', { musicDirs }),
  setReplayGain: (replayGain: ReplayGain) => request<Settings>('PUT', '/settings', { replayGain }),
  /** Sets the ListenBrainz user token; an empty one stops submitting plays. */
  setListenBrainzToken: (token: string) =>
    request<Settings>('PUT', '/settings', { listenBrainz: { token } }),
  setRootEnabled: (id: number, enabled: boolean) =>
    request<Root>('PATCH', `/roots/${id}`, { enabled }),
  system: () => request<SystemInfo>('GET', '/system'),

  authStatus: () => request<AuthStatus>('GET', '/auth/status'),
  login: (username: string, password: string) =>
    request<void>('POST', '/auth/login', { username, password }),
  setup: (code: string, username: string, password: string) =>
    request<User>('POST', '/auth/setup', { code, username, password }),
  logout: () => request<void>('POST', '/auth/logout'),
  changePassword: (current: string, next: string) =>
    request<void>('PUT', '/me/password', { current, new: next }),
  loginSessions: () => request<{ items: LoginSession[] }>('GET', '/me/sessions'),
  deleteLoginSession: (id: number) => request<void>('DELETE', `/me/sessions/${id}`),
  tokens: () => request<{ items: Credential[] }>('GET', '/me/tokens'),
  createToken: (name: string) => request<Credential>('POST', '/me/tokens', { name }),
  deleteToken: (id: number) => request<void>('DELETE', `/me/tokens/${id}`),
  appPasswords: () => request<{ items: Credential[] }>('GET', '/me/app-passwords'),
  createAppPassword: (name: string) => request<Credential>('POST', '/me/app-passwords', { name }),
  deleteAppPassword: (id: number) => request<void>('DELETE', `/me/app-passwords/${id}`),
  users: () => request<{ items: User[] }>('GET', '/users'),
  createUser: (username: string, password: string, admin: boolean) =>
    request<User>('POST', '/users', { username, password, admin }),
  updateUser: (id: number, patch: { username?: string; password?: string; admin?: boolean }) =>
    request<User>('PUT', `/users/${id}`, patch),
  deleteUser: (id: number) => request<void>('DELETE', `/users/${id}`),
  spotifySettings: () => desktopRequest<SpotifySettings>('GET', '/settings'),
  saveSpotifySettings: (update: SpotifySettingsUpdate) =>
    desktopRequest<SpotifySettings>('PUT', '/settings', update),
  spotifyAccount: () =>
    desktopRequest<{ account: SpotifyAccountState }>('GET', '/state').then((s) => s.account),
  spotifyAuthorize: () => desktopRequest<{ url: string }>('POST', '/authorize', {}),
  spotifyDisconnect: () => desktopRequest<void>('DELETE', '/account', {}),
  spotifyPrivateSignIn: () => desktopRequest<SpotifyPrivateSignIn>('POST', '/private/signin', {}),
  spotifyPrivateStatus: () => desktopRequest<SpotifyPrivateStatus>('GET', '/private/signin'),
  spotifyPrivateSignOut: () => desktopRequest<void>('DELETE', '/private/account', {}),
  spotifyState: (mode: 'page' | 'background' = 'page') =>
    desktopRequest<SpotifyState>(
      'GET',
      mode === 'background' ? '/state?mode=background' : '/state',
    ),
  spotifyPlayer: ({ action, ...args }: SpotifyPlayerAction) =>
    desktopRequest<void>('POST', `/player/${action}`, args),
  spotifyQueue: () => desktopRequest<SpotifyQueue>('GET', '/queue'),
  /** Adds a track or episode to the account's queue, on deviceId when given. */
  spotifyAddToQueue: (uri: string, deviceId?: string) =>
    desktopRequest<void>('POST', '/queue', deviceId ? { uri, deviceId } : { uri }),
  /** Saves tracks, albums, artists or playlists (1 to 40 URIs) to the account's library. */
  spotifyLibrarySave: (uris: string[]) => desktopRequest<void>('PUT', '/library', { uris }),
  spotifyLibraryRemove: (uris: string[]) => desktopRequest<void>('DELETE', '/library', { uris }),
  /** Whether each of 1 to 40 URIs is in the library, in the order asked. */
  spotifyLibraryContains: (uris: string[]) =>
    desktopRequest<SpotifyLibraryContains>('GET', `/library/contains?uris=${enc(uris.join(','))}`),
  /** A track with its artists' and album's URIs; id is the track's base62 id. */
  spotifyTrack: (id: string) => desktopRequest<SpotifyTrack>('GET', `/track?id=${enc(id)}`),
  spotifyContext: (uri: string) =>
    desktopRequest<SpotifyContext>('GET', `/context?uri=${enc(uri)}`),
  /** Searches Spotify: types defaults to all three, offset to 0. */
  spotifySearch: (q: string, types?: SpotifySearchType[], offset?: number) =>
    desktopRequest<SpotifySearchResult>(
      'GET',
      `/search?q=${enc(q)}` +
        (types?.length ? `&type=${types.join(',')}` : '') +
        (offset ? `&offset=${offset}` : ''),
    ),
  /** An artist's releases in group, 10 from offset (default 0); id is the artist's base62 id. */
  spotifyArtistAlbums: (id: string, group: SpotifyReleaseGroup, offset?: number) =>
    desktopRequest<SpotifyPage<SpotifyAlbumSummary>>(
      'GET',
      `/artist-albums?id=${enc(id)}&group=${group}` + (offset ? `&offset=${offset}` : ''),
    ),
  /**
   * What played last: the last track and the last of each context before it. before is the cursor
   * of the previous answer, for the plays older than it.
   */
  spotifyRecent: (before?: string) =>
    desktopRequest<SpotifyRecent>('GET', '/recent' + (before ? `?before=${enc(before)}` : '')),
  /** The account's playlists, 20 from offset (default 0). */
  spotifyPlaylists: (offset?: number) =>
    desktopRequest<SpotifyPage<SpotifyPlaylistSummary>>(
      'GET',
      '/playlists' + (offset ? `?offset=${offset}` : ''),
    ),
  /** The mixes Spotify made for the account, from its private Home. */
  spotifyMadeForYou: () => desktopRequest<SpotifyMadeForYou>('GET', '/made-for-you'),
  /** What Spotify's private API gives of the artist id (its base62 id). */
  spotifyArtistPage: (id: string) =>
    desktopRequest<SpotifyArtistPage>('GET', `/artist-page?id=${enc(id)}`),
  /** Makes an empty playlist of the account, private unless isPublic; name is 1 to 100 chars. */
  spotifyCreatePlaylist: (name: string, isPublic = false) =>
    desktopRequest<SpotifyPlaylistRef>('POST', '/playlists', { name, public: isPublic }),
  /** Adds 1 to 100 track or episode URIs to the end of the playlist id (its base62 id). */
  spotifyAddToPlaylist: (id: string, uris: string[]) =>
    desktopRequest<void>('POST', `/playlists/${enc(id)}/items`, { uris }),
  /** Changes a playlist the account owns; send at least one field, name 1 to 100 chars. */
  spotifyUpdatePlaylist: (
    id: string,
    changes: { name?: string; description?: string; public?: boolean },
  ) => desktopRequest<void>('PUT', `/playlists/${enc(id)}`, changes),
  /** Replaces the cover of a playlist the account owns with a JPEG, given as base64 (at most 256 KB). */
  spotifySetPlaylistCover: (id: string, jpegBase64: string) =>
    desktopRequest<void>('PUT', `/playlists/${enc(id)}/image`, { jpegBase64 }),
  /**
   * Removes the track or episode URIs from a playlist the account owns, at the version
   * snapshotId; answers the playlist's new version.
   */
  spotifyRemoveFromPlaylist: (id: string, uris: string[], snapshotId?: string) =>
    desktopRequest<{ snapshotId: string }>('DELETE', `/playlists/${enc(id)}/items`, {
      uris,
      snapshotId,
    }),
  /**
   * Moves the item at rangeStart of a playlist the account owns to before the item at
   * insertBefore, both positions in the order before the move, at the version snapshotId; answers
   * the playlist's new version.
   */
  spotifyReorderPlaylist: (
    id: string,
    move: { rangeStart: number; insertBefore: number; snapshotId?: string },
  ) => desktopRequest<{ snapshotId: string }>('PUT', `/playlists/${enc(id)}/items`, move),
  /** The albums the account saved, 20 from offset (default 0). */
  spotifySavedAlbums: (offset?: number) =>
    desktopRequest<SpotifyPage<SpotifyAlbumSummary>>(
      'GET',
      '/saved-albums' + (offset ? `?offset=${offset}` : ''),
    ),
  /** The account's 20 most played artists. */
  spotifyTopArtists: () => desktopRequest<SpotifyTopArtists>('GET', '/top-artists'),
  /** The artists the account follows, 20 after the artist id after (none for the first page). */
  spotifyFollowedArtists: (after?: string) =>
    desktopRequest<SpotifyFollowedArtists>(
      'GET',
      '/followed-artists' + (after ? `?after=${enc(after)}` : ''),
    ),
  /** The shows the account saved, 20 from offset. */
  spotifySavedShows: (offset?: number) =>
    desktopRequest<SpotifyPage<SpotifyShowSummary>>(
      'GET',
      '/saved-shows' + (offset ? `?offset=${offset}` : ''),
    ),
  spotifyTransfer: (deviceId: string, play: boolean) =>
    desktopRequest<void>('POST', '/transfer', { deviceId, play }),
  spotifySoloist: (cmd: SoloistCommand) => desktopRequest<void>('POST', '/soloist', cmd),
};
