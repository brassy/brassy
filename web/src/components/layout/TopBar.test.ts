import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { createMemoryHistory, createRouter, type Router } from 'vue-router';
import type { SpotifyState } from '@/api/types';
import { useRecentSearches } from '@/composables/useRecentSearches';
import { useSpotifySearch } from '@/composables/useSpotifySearch';
import { useSpotifyStore } from '@/stores/spotify';
import TopBar from './TopBar.vue';

const account = {
  configured: true,
  connected: true,
  user: 'Listener',
  error: '',
  redirectUri: 'http://127.0.0.1:8321/desktop/spotify/callback',
  reconnect: false,
};

function spotifyState(connected: boolean): SpotifyState {
  return {
    soloist: { mode: 'off', state: 'off', deviceName: 'Test Mac', remote: false, snapshot: null },
    account: { ...account, connected },
    player: null,
    devices: [],
  };
}

let wrapper: VueWrapper | undefined;
let router: Router;

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
});

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  useRecentSearches().clear();
  localStorage.clear();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.head.querySelectorAll('meta[name="musicd-desktop-player"]').forEach((m) => m.remove());
});

/** Where: 'spotify' the desktop app with a connected account, 'desktop' with none, 'browser'. */
async function setup(at = '/', where: 'spotify' | 'desktop' | 'browser' = 'spotify') {
  if (where !== 'browser') {
    const meta = document.createElement('meta');
    meta.name = 'musicd-desktop-player';
    meta.content = 'slimproto:00:00:00:00:00:00';
    document.head.append(meta);
  }
  const pinia = createPinia();
  setActivePinia(pinia);
  if (where !== 'browser') useSpotifyStore().state = spotifyState(where === 'spotify');
  router = createRouter({
    history: createMemoryHistory(),
    routes: ['home', 'search', 'albums', 'settings', 'account'].map((name) => ({
      path: name === 'home' ? '/' : `/${name}`,
      name,
      component: { template: '<p />' },
    })),
  });
  await router.push(at);
  wrapper = mount(TopBar, {
    global: { plugins: [pinia, router], stubs: { DevicePicker: true } },
  });
  await flushPromises();
  return wrapper;
}

const input = () => wrapper!.get<HTMLInputElement>('#global-search');
const box = () => input().element.value;
const url = () => router.currentRoute.value.fullPath;

async function type(text: string) {
  await input().setValue(text);
  await vi.advanceTimersByTimeAsync(150);
  await flushPromises();
}

async function enter() {
  await input().trigger('keydown', { key: 'Enter' });
  await flushPromises();
}

describe('TopBar search', () => {
  it.each([
    ['spotify:rock', 'spotify'],
    ['Sp:rock', 'spotify'],
    ['lib:rock', 'library'],
    ['LIBRARY: rock', 'library'],
  ])('takes the prefix of %s off the box and searches %s', async (text, scope) => {
    await setup();
    await type(text);
    expect(box()).toBe('rock');
    expect(url()).toBe(`/search?q=rock&in=${scope}`);
  });

  it('keeps a pasted Spotify URI as the term, in All', async () => {
    await setup();
    await type('spotify:album:0000000000000000000001');
    expect(box()).toBe('spotify:album:0000000000000000000001');
    expect(url()).toBe('/search?q=spotify:album:0000000000000000000001');
  });

  it('goes to the scope alone for a bare prefix', async () => {
    await setup('/albums');
    await type('sp:');
    expect(box()).toBe('');
    expect(url()).toBe('/search?in=spotify');
  });

  it('carries the scope on every navigation', async () => {
    await setup('/search?q=a&in=library');
    expect(box()).toBe('a');
    await type('ab');
    expect(url()).toBe('/search?q=ab&in=library');
    await input().setValue('abc');
    await enter();
    expect(url()).toBe('/search?q=abc&in=library');
  });

  it('follows the scope the search page switches to', async () => {
    await setup('/search?q=a');
    await router.replace('/search?q=a&in=spotify');
    await type('ab');
    expect(url()).toBe('/search?q=ab&in=spotify');
  });

  it('starts at All when typing from another page', async () => {
    await setup('/search?q=a&in=spotify');
    await router.push('/albums');
    await type('b');
    expect(url()).toBe('/search?q=b');
  });

  it('keeps a prefix typed before the term of another scope', async () => {
    await setup('/search?q=rock&in=library');
    await type('sp:rock');
    expect(box()).toBe('rock');
    expect(url()).toBe('/search?q=rock&in=spotify');
  });

  it('sends Spotify the term at once on Enter, and after the pause when typing', async () => {
    await setup();
    const search = useSpotifySearch();
    await input().setValue('sine');
    await enter();
    expect(search.settled.value).toBe('sine');
    await type('square');
    expect(search.settled.value).toBe('sine');
    await vi.advanceTimersByTimeAsync(300);
    expect(search.settled.value).toBe('square');
  });

  it('reads the placeholder for both sources', async () => {
    await setup();
    expect(input().attributes('placeholder')).toBe('Search library and Spotify…  ( / )');
    expect(input().attributes('maxlength')).toBe('200');
  });

  describe.each(['browser', 'desktop'] as const)('without Spotify (%s)', (where) => {
    it('searches the library for the text as typed, prefix and all', async () => {
      await setup('/', where);
      await type('spotify:rock');
      expect(box()).toBe('spotify:rock');
      expect(url()).toBe('/search?q=spotify:rock');
    });

    it('ignores the scope in the URL', async () => {
      await setup('/search?q=a&in=spotify', where);
      await type('ab');
      expect(url()).toBe('/search?q=ab');
    });

    it('offers no recent searches and remembers none', async () => {
      useRecentSearches().add('sp:sine');
      await setup('/', where);
      expect(wrapper!.find('[data-testid="recent-searches"]').exists()).toBe(false);
      expect(input().attributes('role')).toBeUndefined();
      await input().setValue('rock');
      await enter();
      expect(useRecentSearches().items.value).toEqual(['sp:sine']);
    });

    it('keeps the placeholder and sets no length limit', async () => {
      await setup('/', where);
      expect(input().attributes('placeholder')).toBe('Search…  ( / )');
      expect(input().attributes('maxlength')).toBeUndefined();
    });
  });
});

describe('TopBar recent searches', () => {
  const recent = () => useRecentSearches().items.value;
  const rows = () => wrapper!.findAll('[data-testid="recent-search"]').map((r) => r.text());
  const shown = () =>
    (wrapper!.get('[data-testid="recent-searches"]').element as HTMLElement).style.display !==
    'none';

  it('remembers the search with its scope on Enter, never for typing alone', async () => {
    await setup('/search?in=spotify');
    await type('sine');
    expect(recent()).toEqual([]);
    await enter();
    expect(recent()).toEqual(['sp:sine']);
    await type('');
    await enter();
    expect(recent()).toEqual(['sp:sine']);
  });

  it('lists the searches when the empty box is focused, and not when it holds text', async () => {
    useRecentSearches().add('one');
    useRecentSearches().add('lib:two');
    await setup();
    expect(shown()).toBe(false);
    await input().trigger('focus');
    expect(shown()).toBe(true);
    expect(rows()).toEqual(['lib:two', 'one']);
    expect(input().attributes('aria-expanded')).toBe('true');
    await input().setValue('t');
    expect(shown()).toBe(false);
  });

  it('restores the scope of a picked search and runs it at once', async () => {
    useRecentSearches().add('sp:sine');
    useRecentSearches().add('two');
    await setup('/albums');
    await input().trigger('focus');
    await wrapper!.findAll('[data-testid="recent-search"]')[1]!.trigger('click');
    await flushPromises();
    expect(box()).toBe('sine');
    expect(url()).toBe('/search?q=sine&in=spotify');
    expect(useSpotifySearch().settled.value).toBe('sine');
    expect(recent()).toEqual(['sp:sine', 'two']);
    expect(shown()).toBe(false);
  });

  it('picks with ArrowDown and Enter', async () => {
    useRecentSearches().add('one');
    useRecentSearches().add('lib:two');
    await setup();
    await input().trigger('focus');
    await input().trigger('keydown', { key: 'ArrowDown' });
    await input().trigger('keydown', { key: 'ArrowDown' });
    expect(input().attributes('aria-activedescendant')).toBe(
      wrapper!.findAll('[data-testid="recent-search"]')[1]!.attributes('id'),
    );
    await enter();
    expect(url()).toBe('/search?q=one');
  });

  it('leaves the arrows to the caret while the box holds text', async () => {
    useRecentSearches().add('one');
    await setup();
    await input().trigger('focus');
    await input().setValue('t');
    const down = new KeyboardEvent('keydown', { key: 'ArrowDown', cancelable: true });
    input().element.dispatchEvent(down);
    expect(down.defaultPrevented).toBe(false);
    await input().setValue('');
    const up = new KeyboardEvent('keydown', { key: 'ArrowUp', cancelable: true });
    input().element.dispatchEvent(up);
    expect(up.defaultPrevented).toBe(true);
  });

  it('removes one search with its X, and clears all', async () => {
    useRecentSearches().add('one');
    useRecentSearches().add('two');
    await setup();
    await input().trigger('focus');
    await wrapper!.get('[aria-label="Remove two"]').trigger('click');
    expect(recent()).toEqual(['one']);
    expect(rows()).toEqual(['one']);
    await wrapper!.get('[data-testid="recent-clear"]').trigger('click');
    expect(recent()).toEqual([]);
    expect(shown()).toBe(false);
  });

  it('closes on Escape and on blur, and opens again with ArrowDown', async () => {
    useRecentSearches().add('one');
    await setup();
    await input().trigger('focus');
    await input().trigger('keydown', { key: 'Escape' });
    expect(shown()).toBe(false);
    await input().trigger('keydown', { key: 'ArrowDown' });
    expect(shown()).toBe(true);
    await input().trigger('blur');
    expect(shown()).toBe(false);
  });
});
