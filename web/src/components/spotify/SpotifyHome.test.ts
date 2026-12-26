import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, getActivePinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import type {
  SpotifyContext,
  SpotifyAlbumSummary,
  SpotifyArtistSummary,
  SpotifyMadeForYou,
  SpotifyPage,
  SpotifyPlaylistSummary,
  SpotifyRecent,
  SpotifyRecentEntry,
  SpotifyState,
  SpotifyTopArtists,
  SpotifyTrack,
} from '@/api/types';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifyStore } from '@/stores/spotify';
import SpotifyHome from './SpotifyHome.vue';

const id = (n: number) => String(n).padStart(22, '0');

const track: SpotifyTrack = {
  uri: `spotify:track:${id(1)}`,
  name: 'Sine 1',
  artists: ['Test Artist'],
  artistUris: [`spotify:artist:${id(90)}`],
  album: 'Test Album',
  albumUri: `spotify:album:${id(91)}`,
  coverUrl: '',
  durationMs: 180_000,
  url: '',
};

function playlist(n: number, spotifyOwned = false): SpotifyPlaylistSummary {
  return {
    uri: `spotify:playlist:${id(n)}`,
    name: `Playlist ${n}`,
    coverUrl: '',
    owner: spotifyOwned ? 'Spotify' : 'Listener',
    ownerId: spotifyOwned ? 'spotify' : 'user-1',
    spotifyOwned,
    collaborative: false,
    writable: !spotifyOwned,
    total: 10,
    url: '',
  };
}

function album(n: number): SpotifyAlbumSummary {
  return {
    uri: `spotify:album:${id(n)}`,
    name: `Album ${n}`,
    artists: ['Test Artist'],
    coverUrl: '',
    year: '2020',
    type: 'album',
    url: '',
  };
}

function artist(n: number): SpotifyArtistSummary {
  return { uri: `spotify:artist:${id(n)}`, name: `Artist ${n}`, coverUrl: '', url: '' };
}

const entry = (
  n: number,
  type: 'playlist' | 'album' | 'artist' | 'collection' = 'playlist',
): SpotifyRecentEntry => ({
  track,
  playedAt: '2026-01-01T00:00:00Z',
  context: {
    uri: `spotify:${type}:${id(n)}`,
    type,
    name: `Recent ${n}`,
    coverUrl: '',
    url: '',
  },
});

const page = <T>(items: T[], hasMore = false, next = items.length): SpotifyPage<T> => ({
  items,
  total: items.length,
  hasMore,
  next,
});

type Failure = { status: number; text: string };

type Answers = {
  recent: SpotifyRecent | Failure;
  /** What /recent answers to ?before=; unset answers the same as without it. */
  recentBefore?: (before: string) => SpotifyRecent | Failure;
  playlists: (offset: string | null) => SpotifyPage<SpotifyPlaylistSummary> | Failure;
  savedAlbums: (offset: string | null) => SpotifyPage<SpotifyAlbumSummary> | Failure;
  topArtists: SpotifyTopArtists | Failure;
  madeForYou: SpotifyMadeForYou | Failure | Promise<Response>;
  privateHome: boolean;
  /** The context of an artist uri; unset answers 404. */
  contexts?: (uri: string) => SpotifyContext | Failure;
};

const answers = (patch: Partial<Answers> = {}): Answers => ({
  recent: { unavailable: '', entries: [entry(1)] },
  playlists: () => page([playlist(1), playlist(2)]),
  savedAlbums: () => page([album(1)]),
  topArtists: { unavailable: '', page: page([artist(1)]) },
  madeForYou: { unavailable: 'off', items: [] },
  privateHome: false,
  ...patch,
});

const account = {
  configured: true,
  connected: true,
  user: 'Listener',
  error: '',
  redirectUri: 'http://127.0.0.1:8321/desktop/spotify/callback',
  reconnect: false,
};

const current: SpotifyState = {
  soloist: { mode: 'off', state: 'off', deviceName: 'Test Mac', remote: false, snapshot: null },
  account,
  player: null,
  devices: [
    {
      id: 'dev-mac',
      name: 'Test Mac',
      type: 'Computer',
      active: false,
      volume: 50,
      restricted: false,
      soloist: true,
    },
  ],
};

let wrapper: VueWrapper | undefined;

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  useSpotifyBrowse().clear();
  vi.unstubAllGlobals();
});

async function setup(a: Answers = answers()) {
  const respond = (status: number, body?: unknown) =>
    Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }));
  const reply = (r: unknown) => {
    const failure = r as { status?: number; text?: string };
    return failure.status
      ? Promise.resolve(new Response(failure.text, { status: failure.status }))
      : respond(200, r);
  };
  const fetchMock = vi.fn((url: string, init?: RequestInit) => {
    if (init?.method === 'POST') return respond(204);
    const u = new URL(url, 'http://localhost');
    const offset = u.searchParams.get('offset');
    switch (u.pathname) {
      case '/desktop/spotify/recent':
        return reply(
          u.searchParams.has('before') && a.recentBefore
            ? a.recentBefore(u.searchParams.get('before') ?? '')
            : a.recent,
        );
      case '/desktop/spotify/playlists':
        return reply(a.playlists(offset));
      case '/desktop/spotify/saved-albums':
        return reply(a.savedAlbums(offset));
      case '/desktop/spotify/top-artists':
        return reply(a.topArtists);
      case '/desktop/spotify/made-for-you':
        return a.madeForYou instanceof Promise ? a.madeForYou : reply(a.madeForYou);
      case '/desktop/spotify/settings':
        return respond(200, { privateHome: a.privateHome });
      case '/desktop/spotify/context':
        return reply(a.contexts?.(u.searchParams.get('uri') ?? '') ?? { status: 404, text: '' });
    }
    return respond(404);
  });
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  useSpotifyStore().state = current;
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  wrapper = mount(SpotifyHome, {
    global: { plugins: [pinia, [VueQueryPlugin, { queryClient }]] },
  });
  await flushPromises();
  const posts = () =>
    fetchMock.mock.calls
      .filter(([, init]) => init?.method === 'POST')
      .map(([url, init]) => [url, JSON.parse(String(init?.body))]);
  const urls = () => fetchMock.mock.calls.map(([url]) => url);
  return { wrapper, posts, urls, queryClient };
}

const headings = (w: VueWrapper) => w.findAll('h2').map((h) => h.text());
const cards = (w: VueWrapper, section: string) =>
  w.findAll(`[data-testid="spotify-home-${section}"] [data-testid="spotify-home-card"]`);

describe('SpotifyHome', () => {
  it('shows recently played, your playlists, saved albums and top artists, in that order', async () => {
    const { wrapper } = await setup();
    expect(headings(wrapper)).toEqual([
      'Recently played',
      'Your playlists',
      'Saved albums',
      'Top artists',
    ]);
    expect(cards(wrapper, 'recent')[0]!.text()).toContain('Recent 1');
    expect(cards(wrapper, 'playlists')).toHaveLength(2);
    expect(cards(wrapper, 'albums')[0]!.text()).toContain('Album 1');
    expect(cards(wrapper, 'artists')[0]!.text()).toContain('Artist 1');
  });

  it("links a saved album's artists, each opening that artist and not the album", async () => {
    const saved = { ...album(1), artistUris: [`spotify:artist:${id(92)}`] };
    const { wrapper } = await setup(answers({ savedAlbums: () => page([saved]) }));
    const browse = useSpotifyBrowse();
    await cards(wrapper, 'albums')[0]!.get('[data-testid="spotify-artist-link"]').trigger('click');
    expect(browse.current.value).toMatchObject({
      type: 'artist',
      uri: `spotify:artist:${id(92)}`,
      name: 'Test Artist',
    });
  });

  it('shows "Made for you" only with a playlist Spotify owns, between recent and yours', async () => {
    const { wrapper } = await setup(
      answers({ playlists: () => page([playlist(1), playlist(2, true)]) }),
    );
    expect(headings(wrapper)).toEqual([
      'Recently played',
      'Made for you',
      'Your playlists',
      'Saved albums',
      'Top artists',
    ]);
    expect(cards(wrapper, 'made')).toHaveLength(1);
    expect(cards(wrapper, 'made')[0]!.text()).toContain('Playlist 2');
    expect(cards(wrapper, 'playlists')).toHaveLength(1);
  });

  it('shows the mixes of the private Home in "Made for you", each played by its URI', async () => {
    const { wrapper, posts } = await setup(
      answers({
        playlists: () => page([playlist(1), playlist(2, true)]),
        madeForYou: { unavailable: '', items: [playlist(11, true), playlist(12, true)] },
        privateHome: true,
      }),
    );
    expect(cards(wrapper, 'made').map((c) => c.text())).toEqual([
      expect.stringContaining('Playlist 11'),
      expect.stringContaining('Playlist 12'),
    ]);
    await cards(wrapper, 'made')[0]!.get('[aria-label^="Play"]').trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      [
        '/desktop/spotify/player/play',
        expect.objectContaining({ contextUri: `spotify:playlist:${id(11)}` }),
      ],
    ]);
  });

  it.each<[string, Answers['madeForYou']]>([
    ['empty', { unavailable: '', items: [] }],
    ['off', { unavailable: 'off', items: [] }],
    ['without a sign-in', { unavailable: 'signin', items: [] }],
    ['refused', { unavailable: 'refused', items: [] }],
    ['failed', { unavailable: 'failed', items: [] }],
    ['not answered', { status: 502, text: 'no' }],
  ])("falls back to the account's playlists when the private Home is %s", async (_, madeForYou) => {
    const { wrapper } = await setup(
      answers({
        playlists: () => page([playlist(1), playlist(2, true)]),
        madeForYou,
        privateHome: true,
      }),
    );
    expect(cards(wrapper, 'made')).toHaveLength(1);
    expect(cards(wrapper, 'made')[0]!.text()).toContain('Playlist 2');
    expect(wrapper.findAll('[role="alert"]')).toHaveLength(0);
  });

  it('waits for the private Home only while its switch is on', async () => {
    const madeForYou = new Promise<Response>(() => {});
    const on = await setup(answers({ madeForYou, privateHome: true }));
    expect(on.wrapper.findComponent(LoadingSpinner).exists()).toBe(true);
    expect(cards(on.wrapper, 'recent')).toHaveLength(1);
    on.wrapper.unmount();
    const off = await setup(answers({ madeForYou }));
    expect(off.wrapper.findComponent(LoadingSpinner).exists()).toBe(false);
  });

  it('leaves out a row with no items, and says "Nothing playing" when all are empty', async () => {
    const empty = answers({
      recent: { unavailable: '', entries: [] },
      playlists: () => page([]),
      savedAlbums: () => page([]),
      topArtists: { unavailable: '', page: page([]) },
    });
    const { wrapper } = await setup(empty);
    expect(headings(wrapper)).toEqual([]);
    expect(wrapper.text()).toContain('Nothing playing');
  });

  it('shows the notice in the rows that need a new sign-in while the others render', async () => {
    const { wrapper } = await setup(
      answers({
        recent: { unavailable: 'reconnect', entries: [] },
        topArtists: { unavailable: 'reconnect', page: page([]) },
      }),
    );
    expect(wrapper.findAll('[data-testid="spotify-allow-access"]')).toHaveLength(2);
    expect(
      wrapper
        .find('[data-testid="spotify-home-recent"] [data-testid="spotify-allow-access"]')
        .exists(),
    ).toBe(true);
    expect(
      wrapper
        .find('[data-testid="spotify-home-albums"] [data-testid="spotify-allow-access"]')
        .exists(),
    ).toBe(false);
    expect(cards(wrapper, 'playlists')).toHaveLength(2);
    expect(cards(wrapper, 'albums')).toHaveLength(1);
  });

  it("shows a failed row's error alone", async () => {
    const { wrapper } = await setup(
      answers({ topArtists: { status: 502, text: 'Spotify said no' } }),
    );
    const alerts = wrapper.findAll('[role="alert"]');
    expect(alerts).toHaveLength(1);
    expect(alerts[0]!.text()).toContain('Spotify said no');
    expect(wrapper.get('[data-testid="spotify-home-artists"]').text()).toContain('Spotify said no');
    expect(cards(wrapper, 'artists')).toHaveLength(0);
    expect(cards(wrapper, 'recent')).toHaveLength(1);
    expect(cards(wrapper, 'playlists')).toHaveLength(2);
    expect(cards(wrapper, 'albums')).toHaveLength(1);
  });

  it('shows a failed playlists or saved-albums row with its error alone', async () => {
    const failure = { status: 502, text: 'Spotify said no' };
    const { wrapper } = await setup(answers({ playlists: () => failure }));
    expect(wrapper.findAll('[role="alert"]')).toHaveLength(1);
    expect(wrapper.get('[data-testid="spotify-home-playlists"]').text()).toContain(
      'Spotify said no',
    );
    expect(cards(wrapper, 'playlists')).toHaveLength(0);
    expect(cards(wrapper, 'albums')).toHaveLength(1);
    wrapper.unmount();
    const second = await setup(answers({ savedAlbums: () => failure }));
    expect(second.wrapper.findAll('[role="alert"]')).toHaveLength(1);
    expect(second.wrapper.get('[data-testid="spotify-home-albums"]').text()).toContain(
      'Spotify said no',
    );
    expect(cards(second.wrapper, 'albums')).toHaveLength(0);
    expect(cards(second.wrapper, 'playlists')).toHaveLength(2);
  });

  it('keeps the cards of a row when a refetch fails', async () => {
    const a = answers();
    const { wrapper, queryClient } = await setup(a);
    a.recent = { status: 502, text: 'Spotify said no' };
    a.topArtists = { status: 502, text: 'Spotify said no' };
    await queryClient.invalidateQueries();
    await flushPromises();
    expect(wrapper.findAll('[role="alert"]')).toHaveLength(0);
    expect(cards(wrapper, 'recent')).toHaveLength(1);
    expect(cards(wrapper, 'artists')).toHaveLength(1);
  });

  it('opens what a card shows', async () => {
    const { wrapper } = await setup(
      answers({ recent: { unavailable: '', entries: [entry(7, 'playlist'), entry(8, 'album')] } }),
    );
    const browse = useSpotifyBrowse();
    await cards(wrapper, 'recent')[0]!.trigger('click');
    expect(browse.current.value).toMatchObject({
      type: 'playlist',
      uri: `spotify:playlist:${id(7)}`,
      name: 'Recent 7',
    });
    await cards(wrapper, 'recent')[1]!.trigger('click');
    expect(browse.current.value).toMatchObject({ type: 'album', uri: `spotify:album:${id(8)}` });
    await cards(wrapper, 'playlists')[1]!.trigger('click');
    expect(browse.current.value).toMatchObject({ type: 'playlist', name: 'Playlist 2' });
    await cards(wrapper, 'albums')[0]!.trigger('click');
    expect(browse.current.value).toMatchObject({ type: 'album', name: 'Album 1' });
    await cards(wrapper, 'artists')[0]!.trigger('click');
    expect(browse.current.value).toMatchObject({ type: 'artist', name: 'Artist 1' });
  });

  it("names a recent album's artists, each opening that artist and not the album", async () => {
    const { wrapper } = await setup(
      answers({ recent: { unavailable: '', entries: [entry(8, 'album'), entry(7, 'playlist')] } }),
    );
    const browse = useSpotifyBrowse();
    const [albumCard, playlistCard] = cards(wrapper, 'recent');
    expect(albumCard!.text()).toContain('Test Artist');
    expect(albumCard!.text()).not.toContain('Album');
    expect(playlistCard!.text()).toContain('Playlist');
    expect(playlistCard!.find('[data-testid="spotify-artist-link"]').exists()).toBe(false);
    await albumCard!.get('[data-testid="spotify-artist-link"]').trigger('click');
    expect(browse.current.value).toMatchObject({
      type: 'artist',
      uri: `spotify:artist:${id(90)}`,
      name: 'Test Artist',
    });
  });

  it("names a recent album's own artists over the played track's guests", async () => {
    const albumEntry = entry(8, 'album');
    albumEntry.context!.artists = ['Album Artist'];
    albumEntry.context!.artistUris = [`spotify:artist:${id(91)}`];
    const { wrapper } = await setup(
      answers({ recent: { unavailable: '', entries: [albumEntry] } }),
    );
    const browse = useSpotifyBrowse();
    const card = cards(wrapper, 'recent')[0]!;
    expect(card.text()).toContain('Album Artist');
    expect(card.text()).not.toContain('Test Artist');
    await card.get('[data-testid="spotify-artist-link"]').trigger('click');
    expect(browse.current.value).toMatchObject({
      uri: `spotify:artist:${id(91)}`,
      name: 'Album Artist',
    });
  });

  it('shows a recent artist with its own image and name from its context', async () => {
    const artistEntry = entry(9, 'artist');
    artistEntry.context!.name = 'Track Artist';
    const { wrapper } = await setup(
      answers({
        recent: { unavailable: '', entries: [artistEntry] },
        contexts: (u) => ({
          uri: u,
          type: 'artist',
          name: 'Black Sabbath',
          owner: '',
          coverUrl: 'https://img.test/artist.jpg',
          url: '',
          total: 0,
          tracks: [],
          unavailable: 'restricted',
        }),
      }),
    );
    const card = cards(wrapper, 'recent')[0]!;
    expect(card.find('img').attributes('src')).toBe('https://img.test/artist.jpg');
    expect(card.text()).toContain('Black Sabbath');
  });

  it('opens a recent artist and Liked Songs, without the track album as their cover', async () => {
    const withCover = { ...track, coverUrl: 'https://img.test/album.jpg' };
    const artistEntry = entry(9, 'artist');
    artistEntry.track = withCover;
    artistEntry.context!.coverUrl = 'https://img.test/album.jpg';
    artistEntry.context!.name = '';
    const likedEntry = entry(10, 'collection');
    likedEntry.track = withCover;
    likedEntry.context!.name = '';
    const { wrapper } = await setup(
      answers({ recent: { unavailable: '', entries: [artistEntry, likedEntry] } }),
    );
    const browse = useSpotifyBrowse();
    const recent = cards(wrapper, 'recent');
    expect(recent[0]!.find('img').exists()).toBe(false);
    expect(recent[0]!.text()).toContain('Artist');
    await recent[0]!.trigger('click');
    expect(browse.current.value).toMatchObject({
      type: 'artist',
      uri: `spotify:artist:${id(9)}`,
      name: 'Artist',
      coverUrl: '',
    });
    await recent[1]!.trigger('click');
    expect(browse.current.value).toMatchObject({
      type: 'collection',
      uri: `spotify:collection:${id(10)}`,
      name: 'Liked Songs',
      coverUrl: 'https://img.test/album.jpg',
    });
  });

  it('opens nothing for a track played from no context, and plays that track', async () => {
    const { wrapper, posts } = await setup(
      answers({
        recent: { unavailable: '', entries: [{ ...entry(1), context: null }] },
      }),
    );
    const card = cards(wrapper, 'recent')[0]!;
    expect(card.text()).toContain('Sine 1');
    await card.trigger('click');
    expect(useSpotifyBrowse().current.value).toBeUndefined();
    await card.get('[data-testid="spotify-album-play"]').trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      ['/desktop/spotify/player/play', { trackUri: track.uri, deviceId: 'dev-mac' }],
    ]);
  });

  it('plays a card from its start without opening it', async () => {
    const { wrapper, posts } = await setup();
    await cards(wrapper, 'playlists')[0]!
      .get('[data-testid="spotify-album-play"]')
      .trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      [
        '/desktop/spotify/player/play',
        { contextUri: `spotify:playlist:${id(1)}`, deviceId: 'dev-mac' },
      ],
    ]);
    expect(useSpotifyBrowse().current.value).toBeUndefined();
  });

  it('offers no Play when the account cannot be played on', async () => {
    const { wrapper } = await setup();
    expect(wrapper.findAll('[data-testid="spotify-album-play"]').length).toBeGreaterThan(0);
    useSpotifyStore().state = { ...current, devices: [] };
    await flushPromises();
    expect(wrapper.findAll('[data-testid="spotify-album-play"]')).toHaveLength(0);
  });

  it('asks for the next 20 with Show more, and adds them to the row', async () => {
    const { wrapper, urls } = await setup(
      answers({
        playlists: (offset) =>
          offset === '20' ? page([playlist(21)]) : page([playlist(1)], true, 20),
      }),
    );
    expect(cards(wrapper, 'playlists')).toHaveLength(1);
    expect(
      wrapper
        .find('[data-testid="spotify-home-albums"] [data-testid="spotify-home-more"]')
        .exists(),
    ).toBe(false);
    await wrapper
      .get('[data-testid="spotify-home-playlists"] [data-testid="spotify-home-more"]')
      .trigger('click');
    await flushPromises();
    expect(urls()).toContain('/desktop/spotify/playlists?offset=20');
    expect(cards(wrapper, 'playlists')).toHaveLength(2);
    expect(
      wrapper
        .find('[data-testid="spotify-home-playlists"] [data-testid="spotify-home-more"]')
        .exists(),
    ).toBe(false);
  });

  it('keeps Show more for your playlists when the first page holds only ones Spotify owns', async () => {
    const { wrapper } = await setup(
      answers({
        playlists: (offset) =>
          offset === '20' ? page([playlist(21)]) : page([playlist(1, true)], true, 20),
      }),
    );
    expect(cards(wrapper, 'made')).toHaveLength(1);
    await wrapper
      .get('[data-testid="spotify-home-playlists"] [data-testid="spotify-home-more"]')
      .trigger('click');
    await flushPromises();
    expect(cards(wrapper, 'playlists')).toHaveLength(1);
  });

  describe('older recently played', () => {
    const more = (w: VueWrapper) =>
      w.find('[data-testid="spotify-home-recent"] [data-testid="spotify-home-more"]');

    it('asks for the plays before the cursor with Show more, and adds them to the row', async () => {
      const { wrapper, urls } = await setup(
        answers({
          recent: { unavailable: '', entries: [entry(1)], before: '1700000000000' },
          recentBefore: () => ({ unavailable: '', entries: [entry(2), entry(3)] }),
        }),
      );
      expect(cards(wrapper, 'recent')).toHaveLength(1);
      await more(wrapper).trigger('click');
      await flushPromises();
      expect(urls()).toContain('/desktop/spotify/recent?before=1700000000000');
      expect(cards(wrapper, 'recent').map((c) => c.text())).toEqual([
        expect.stringContaining('Recent 1'),
        expect.stringContaining('Recent 2'),
        expect.stringContaining('Recent 3'),
      ]);
    });

    it('drops an entry whose context an earlier page shows, but keeps a context-less one', async () => {
      const lone = { ...entry(9), context: null };
      const { wrapper } = await setup(
        answers({
          recent: { unavailable: '', entries: [entry(1), entry(2)], before: '5' },
          recentBefore: () => ({ unavailable: '', entries: [entry(2), entry(3), lone] }),
        }),
      );
      await more(wrapper).trigger('click');
      await flushPromises();
      expect(cards(wrapper, 'recent')).toHaveLength(4);
      expect(cards(wrapper, 'recent').filter((c) => c.text().includes('Recent 2'))).toHaveLength(1);
    });

    it('has no Show more when no cursor comes back, and after the last page', async () => {
      const { wrapper } = await setup(
        answers({
          recent: { unavailable: '', entries: [entry(1)], before: '5' },
          recentBefore: () => ({ unavailable: '', entries: [entry(2)] }),
        }),
      );
      await more(wrapper).trigger('click');
      await flushPromises();
      expect(more(wrapper).exists()).toBe(false);
    });

    it('refetches only the newest page when the home mounts again', async () => {
      const a = answers({
        recent: { unavailable: '', entries: [entry(1)], before: '5' },
        recentBefore: () => ({ unavailable: '', entries: [entry(2)] }),
      });
      const { wrapper, urls, queryClient } = await setup(a);
      await more(wrapper).trigger('click');
      await flushPromises();
      wrapper.unmount();
      const before = urls().length;
      const again = mount(SpotifyHome, {
        global: { plugins: [getActivePinia()!, [VueQueryPlugin, { queryClient }]] },
      });
      await flushPromises();
      expect(urls().slice(before)).toEqual(['/desktop/spotify/recent']);
      again.unmount();
    });

    it('has no Show more when the first answer has no cursor', async () => {
      const { wrapper } = await setup();
      expect(more(wrapper).exists()).toBe(false);
    });
  });

  it('asks for the next saved albums with Show more', async () => {
    const { wrapper, urls } = await setup(
      answers({
        savedAlbums: (offset) => (offset === '20' ? page([album(21)]) : page([album(1)], true, 20)),
      }),
    );
    await wrapper
      .get('[data-testid="spotify-home-albums"] [data-testid="spotify-home-more"]')
      .trigger('click');
    await flushPromises();
    expect(urls()).toContain('/desktop/spotify/saved-albums?offset=20');
    expect(cards(wrapper, 'albums')).toHaveLength(2);
  });

  it('fetches what played last again when the home returns', async () => {
    const a = answers();
    const { wrapper: first, urls, queryClient } = await setup(a);
    const recentCalls = () => urls().filter((u) => u === '/desktop/spotify/recent').length;
    const playlistCalls = () =>
      urls().filter((u) => String(u).startsWith('/desktop/spotify/playlists')).length;
    expect(recentCalls()).toBe(1);
    first.unmount();
    a.recent = { unavailable: '', entries: [entry(2)] };
    const again = mount(SpotifyHome, {
      global: { plugins: [getActivePinia()!, [VueQueryPlugin, { queryClient }]] },
    });
    wrapper = again;
    await flushPromises();
    expect(recentCalls()).toBe(2);
    expect(playlistCalls()).toBe(1);
    expect(again.text()).toContain('Recent 2');
  });
});
