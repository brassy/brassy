import { mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import type { AlbumSummary, Session } from '@/api/types';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';
import AlbumCard from './AlbumCard.vue';

const pb = vi.hoisted(() => ({
  enqueue: vi.fn(),
  pause: vi.fn(),
  toggle: vi.fn(),
}));
vi.mock('@/composables/usePlayback', () => ({ usePlayback: () => pb }));

const album = {
  id: 7,
  title: 'Test Album',
  albumArtist: 'Test Artist',
  year: 2020,
  bestFormat: 'FLAC',
  inArchive: false,
} as AlbumSummary;

function session(state: Session['state'], extra: Partial<Session> = {}): Session {
  return {
    deviceId: 'dev',
    state,
    index: 0,
    positionMs: 0,
    positionAt: 0,
    durationMs: 0,
    volume: 50,
    muted: false,
    shuffle: false,
    repeat: 'off',
    track: { id: 1, albumId: album.id } as Session['track'],
    queueLength: 3,
    queueVersion: 1,
    online: true,
    detached: false,
    external: null,
    gapless: false,
    rev: 1,
    ...extra,
  };
}

let wrapper: VueWrapper | undefined;

beforeEach(() => {
  setActivePinia(createPinia());
  Object.values(pb).forEach((f) => f.mockReset());
});
afterEach(() => wrapper?.unmount());

function setup(s?: Session) {
  useDevicesStore().activeId = 'dev';
  if (s) usePlayerStore().set(s);
  wrapper = mount(AlbumCard, {
    props: { album },
    global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } },
  });
  return wrapper;
}

describe('AlbumCard play button', () => {
  it('plays an album that is not the current one', async () => {
    const w = setup(session('playing', { track: { id: 1, albumId: 99 } as Session['track'] }));
    const btn = w.get('[aria-label="Play Test Album"]');
    expect(btn.classes()).toContain('opacity-0');
    await btn.trigger('click');
    expect(pb.enqueue).toHaveBeenCalledWith({ albumId: album.id });
    expect(pb.pause).not.toHaveBeenCalled();
  });

  it('shows a visible Pause for the album that plays, and pauses it', async () => {
    const w = setup(session('playing'));
    const btn = w.get('[aria-label="Pause Test Album"]');
    expect(btn.classes()).toContain('opacity-100');
    await btn.trigger('click');
    expect(pb.pause).toHaveBeenCalled();
    expect(pb.enqueue).not.toHaveBeenCalled();
  });

  it('resumes the album that is paused, without enqueueing it again', async () => {
    const w = setup(session('paused'));
    const btn = w.get('[aria-label="Resume Test Album"]');
    expect(btn.classes()).toContain('opacity-100');
    await btn.trigger('click');
    expect(pb.toggle).toHaveBeenCalled();
    expect(pb.enqueue).not.toHaveBeenCalled();
  });

  it('stays a plain Play while another app plays on the player', () => {
    const w = setup(
      session('playing', {
        detached: true,
        external: { track: { id: 1, albumId: album.id } } as Session['external'],
      }),
    );
    expect(w.find('[aria-label="Play Test Album"]').exists()).toBe(true);
  });

  it('is a plain Play when nothing is loaded', () => {
    const w = setup();
    expect(w.find('[aria-label="Play Test Album"]').exists()).toBe(true);
  });
});
