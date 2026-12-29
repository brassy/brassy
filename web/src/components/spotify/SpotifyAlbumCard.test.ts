import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { createMemoryHistory, createRouter } from 'vue-router';
import type { MatchResult, SpotifyState } from '@/api/types';
import { useSpotifyStore } from '@/stores/spotify';
import SpotifyAlbumCard from './SpotifyAlbumCard.vue';

const id = (n: number) => String(n).padStart(22, '0');
const albumUri = `spotify:album:${id(1)}`;
const artistUri = `spotify:artist:${id(2)}`;

const state = (playing: boolean, contextUri: string): SpotifyState => ({
  soloist: { mode: 'off', state: 'off', deviceName: 'Test Mac', remote: false, snapshot: null },
  account: {
    configured: true,
    connected: true,
    user: 'Listener',
    error: '',
    redirectUri: 'http://127.0.0.1:8321/desktop/spotify/callback',
    reconnect: false,
  },
  player: {
    device: { id: 'dev', name: 'Test Mac', type: 'Computer', volume: 50, restricted: false },
    playing,
    track: {
      uri: `spotify:track:${id(3)}`,
      name: 'Sine',
      artists: ['Test Artist'],
      album: 'Test Album',
      coverUrl: '',
      durationMs: 180_000,
      url: '',
    },
    context: { uri: contextUri, type: contextUri.split(':')[1]! },
    positionMs: 0,
    shuffle: false,
    repeat: 'off',
  },
  devices: [],
});

let wrapper: VueWrapper | undefined;

beforeEach(() => setActivePinia(createPinia()));
afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  vi.unstubAllGlobals();
});

function setup(
  s: SpotifyState | null,
  props: { uri?: string; playable?: boolean } = { uri: albumUri },
) {
  const fetchMock = vi.fn(() => Promise.resolve(new Response(null, { status: 204 })));
  vi.stubGlobal('fetch', fetchMock);
  if (s) useSpotifyStore().state = s;
  wrapper = mount(SpotifyAlbumCard, {
    props: {
      album: { name: 'Test Album', coverUrl: '' },
      subtitle: 'Test Artist',
      playable: true,
      ...props,
    },
  });
  const posts = () =>
    fetchMock.mock.calls
      .filter((c) => (c as unknown as [string, RequestInit])[1]?.method === 'POST')
      .map((c) => {
        const [url, init] = c as unknown as [string, RequestInit];
        return [url, init?.method, init?.body ? JSON.parse(String(init.body)) : null];
      });
  return { wrapper, posts };
}

const button = (w: VueWrapper) => w.get('[data-testid="spotify-album-play"]');

describe('SpotifyAlbumCard play button', () => {
  it('shows a visible Pause for the context that plays, and pauses it', async () => {
    const { wrapper: w, posts } = setup(state(true, albumUri));
    expect(button(w).attributes('aria-label')).toBe('Pause Test Album');
    expect(button(w).classes()).toContain('opacity-100');
    await button(w).trigger('click');
    await flushPromises();
    expect(posts()).toEqual([['/desktop/spotify/player/pause', 'POST', {}]]);
    expect(w.emitted('play')).toBeUndefined();
  });

  it('shows Resume for the context that is paused, and plays without starting it over', async () => {
    const { wrapper: w, posts } = setup(state(false, albumUri));
    expect(button(w).attributes('aria-label')).toBe('Resume Test Album');
    await button(w).trigger('click');
    await flushPromises();
    expect(posts()).toEqual([['/desktop/spotify/player/play', 'POST', {}]]);
    expect(w.emitted('play')).toBeUndefined();
  });

  /** The Soloist's paused track, of uri and source, in the album, moved to Kitchen. */
  function held(uri: string, source: string) {
    const s = state(false, albumUri);
    const track = s.player!.track!;
    s.player = null;
    s.devices = [
      { id: 'dev-2', name: 'Kitchen', type: 'Speaker', active: false, volume: 30 },
      { id: 'dev-mac', name: 'Test Mac', type: 'Computer', active: false, volume: 50 },
    ].map((d) => ({ ...d, restricted: false, soloist: d.id === 'dev-mac' }));
    s.soloist.snapshot = {
      loggedIn: true,
      active: false,
      deviceName: 'Test Mac',
      playing: false,
      track: { ...track, uri, source },
      context: { uri: albumUri, name: 'Test Album', coverUrl: '' },
      positionMs: 61_000,
      volume: 50,
      shuffle: false,
      repeatContext: false,
      repeatTrack: false,
    };
    const r = setup(s);
    useSpotifyStore().setStart('dev-2');
    return r;
  }

  it("resumes the Soloist's paused album on the device it was moved to", async () => {
    const uri = `spotify:track:${id(3)}`;
    const { wrapper: w, posts } = held(uri, 'context');
    await flushPromises();
    expect(button(w).attributes('aria-label')).toBe('Resume Test Album');
    await button(w).trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      [
        '/desktop/spotify/player/play',
        'POST',
        { contextUri: albumUri, offsetUri: uri, positionMs: 61_000, deviceId: 'dev-2' },
      ],
    ]);
  });

  it("offers Play, not Resume, for a moved episode it can't resume", async () => {
    const { wrapper: w } = held(`spotify:episode:${id(4)}`, 'queue');
    await flushPromises();
    expect(button(w).attributes('aria-label')).toBe('Play Test Album');
    await button(w).trigger('click');
    expect(w.emitted('play')).toHaveLength(1);
  });

  it('stays a hover Play for another context and emits play', async () => {
    const { wrapper: w, posts } = setup(state(true, `spotify:album:${id(9)}`));
    expect(button(w).attributes('aria-label')).toBe('Play Test Album');
    expect(button(w).classes()).toContain('opacity-0');
    await button(w).trigger('click');
    expect(w.emitted('play')).toHaveLength(1);
    expect(posts()).toEqual([]);
  });

  it('stays idle without a uri, and shows no button when not playable', () => {
    expect(button(setup(state(true, albumUri), {}).wrapper).attributes('aria-label')).toBe(
      'Play Test Album',
    );
    wrapper?.unmount();
    const { wrapper: w } = setup(state(true, albumUri), { uri: albumUri, playable: false });
    expect(w.find('[data-testid="spotify-album-play"]').exists()).toBe(false);
  });

  it("matches an artist card to the Soloist's list of that artist", () => {
    const { wrapper: w } = setup(state(true, `spotify:list:abc:artist_${id(2)}`), {
      uri: artistUri,
    });
    expect(button(w).attributes('aria-label')).toBe('Pause Test Album');
  });
});

describe('SpotifyAlbumCard library badge', () => {
  async function mountWith(answers: MatchResult[]) {
    const fetchMock = vi.fn((_url: string, init?: RequestInit) => {
      const { items } = JSON.parse(String(init!.body)) as { items: unknown[] };
      return Promise.resolve(
        new Response(JSON.stringify({ results: items.map((_, i) => answers[i] ?? {}) })),
      );
    });
    vi.stubGlobal('fetch', fetchMock);
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/', name: 'home', component: { template: '<p />' } },
        { path: '/albums/:id', name: 'album', component: { template: '<p />' } },
      ],
    });
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const cards = ['One', 'Two', 'Three'].map((name) =>
      mount(SpotifyAlbumCard, {
        props: { album: { name, coverUrl: '' }, subtitle: '', playable: false, libraryArtist: 'X' },
        global: { plugins: [router, [VueQueryPlugin, { queryClient }]] },
      }),
    );
    await flushPromises();
    return { cards, fetchMock };
  }
  const badge = (w: VueWrapper) => w.find('[data-testid="library-match-badge"]');

  it('asks for a grid of cards at once and marks the albums the library holds', async () => {
    const { cards, fetchMock } = await mountWith([
      { artistId: 1, albumId: 4, exact: true },
      { artistId: 1, albumId: 5 },
      { artistId: 1 },
    ]);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(JSON.parse(String(fetchMock.mock.calls[0]![1]!.body))).toEqual({
      items: [
        { artist: 'X', album: 'One' },
        { artist: 'X', album: 'Two' },
        { artist: 'X', album: 'Three' },
      ],
    });
    expect(badge(cards[0]!).text()).toBe('In library');
    expect(badge(cards[0]!).attributes('href')).toBe('/albums/4');
    expect(badge(cards[1]!).text()).toBe('Possibly');
    expect(badge(cards[2]!).exists()).toBe(false);
    cards.forEach((c) => c.unmount());
  });
});
