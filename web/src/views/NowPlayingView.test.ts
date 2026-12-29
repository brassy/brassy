import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, RouterLinkStub, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import type { Album, Session, Track } from '@/api/types';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';
import NowPlayingView from './NowPlayingView.vue';

function track(id: number, albumId: number | undefined = 7) {
  return {
    id,
    title: `Track ${id}`,
    artist: 'Test Artist',
    album: 'Test Album',
    albumId,
    trackNo: id,
    codec: 'flac',
    container: 'flac',
    durationMs: 200_000,
    size: 1,
  } as Track;
}

function album(...discs: Track[][]) {
  return {
    id: 7,
    title: 'Test Album',
    albumArtist: 'Test Artist',
    discs: discs.map((tracks, i) => ({ number: i + 1, tracks })),
  } as Album;
}

let wrapper: VueWrapper | undefined;
afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  vi.unstubAllGlobals();
});

async function setup(playing: Track, detail: Album) {
  const fetchMock = vi.fn((url: string, _init?: RequestInit) =>
    Promise.resolve(
      new Response(JSON.stringify(url === '/api/v1/albums/7' ? detail : playing), { status: 200 }),
    ),
  );
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  const player = usePlayerStore();
  const play = (t: Track, rev: number) =>
    player.set({
      deviceId: useDevicesStore().activeId,
      state: 'playing',
      rev,
      track: t,
      positionMs: 0,
      positionAt: 0,
      durationMs: t.durationMs,
    } as Session);
  play(playing, 1);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  wrapper = mount(NowPlayingView, {
    global: {
      plugins: [pinia, [VueQueryPlugin, { queryClient }]],
      stubs: { RouterLink: RouterLinkStub },
    },
  });
  await flushPromises();
  const list = () => wrapper!.find('[data-testid="now-playing-album"]');
  const current = () => list().get('[aria-current="true"]').text();
  return { fetchMock, list, current, play };
}

describe('NowPlayingView album tracks', () => {
  it("lists the playing track's album and marks the track, following playback", async () => {
    const { list, current, play } = await setup(track(1), album([track(1), track(2)]));
    expect(list().findAll('li')).toHaveLength(2);
    expect(current()).toContain('Track 1');
    play(track(2), 2);
    await flushPromises();
    expect(current()).toContain('Track 2');
  });

  it('plays the album from a clicked track, counting earlier discs', async () => {
    const { fetchMock, list } = await setup(track(1), album([track(1), track(2)], [track(3)]));
    expect(list().text()).toContain('Disc 2');
    await list().get('[aria-label="Play Track 3"]').trigger('click');
    await flushPromises();
    const post = fetchMock.mock.calls.find(([, init]) => init?.method === 'POST');
    expect(JSON.parse(post![1]!.body as string)).toMatchObject({
      albumId: 7,
      mode: 'replace',
      play: true,
      startIndex: 2,
    });
  });

  it('shows no list for an album of one track', async () => {
    const { list } = await setup(track(1), album([track(1)]));
    expect(list().exists()).toBe(false);
  });

  it('shows no list, and asks for no album, for a track without one', async () => {
    const { fetchMock, list } = await setup(track(1, 0), album([track(1), track(2)]));
    expect(list().exists()).toBe(false);
    expect(fetchMock.mock.calls.some(([u]) => u.includes('/albums/'))).toBe(false);
  });
});
