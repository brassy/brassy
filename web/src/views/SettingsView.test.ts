import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { useAuthStore } from '@/stores/auth';
import SettingsView from './SettingsView.vue';

const roots = [
  { id: 1, path: '/path/to/music', name: 'music', enabled: true, available: true },
  { id: 2, path: '/path/to/archive', name: 'archive', enabled: false, available: true },
  { id: 3, path: '/path/to/nas', name: 'nas', enabled: true, available: false },
];
const settings = {
  musicDirs: roots,
  serverName: 'musicd',
  upnp: true,
  mediaServer: false,
  slimproto: true,
  subsonic: true,
  watch: true,
  replayGain: { mode: 'off', preamp: 0, preventClipping: true },
  listenBrainz: { enabled: false },
};

function respond(status: number, body: unknown) {
  return Promise.resolve(new Response(JSON.stringify(body), { status }));
}

function setup(admin: boolean, patch?: () => Promise<Response>, current: object = settings) {
  const fetchMock = vi.fn((url: string, init?: RequestInit) => {
    if (init?.method === 'PATCH') return patch ? patch() : respond(200, roots[0]);
    if (url.startsWith('/api/v1/settings')) return respond(200, current);
    if (url.startsWith('/api/v1/library/stats'))
      return respond(200, {
        tracks: 0,
        albums: 0,
        artists: 0,
        genres: 0,
        durationMs: 0,
        sizeBytes: 0,
        updateId: 1,
      });
    if (url.startsWith('/api/v1/scan')) return respond(200, { running: false, errors: [] });
    if (url.startsWith('/api/v1/system'))
      return respond(200, { version: 'v1.2.0', commit: 'abc1234', serverName: 'musicd' });
    return respond(200, {});
  });
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  const auth = useAuthStore();
  auth.status = { enabled: true, user: { id: 1, username: 'u', admin } } as typeof auth.status;
  const wrapper = mount(SettingsView, {
    global: { plugins: [pinia, [VueQueryPlugin, { queryClient: new QueryClient() }]] },
  });
  return { wrapper, fetchMock };
}

describe('SettingsView music folders', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('lets an admin switch a folder off and marks a missing one', async () => {
    const { wrapper, fetchMock } = setup(true);
    await flushPromises();
    const sw = wrapper.get('[aria-label="Show /path/to/music in the library"]');
    expect(sw.attributes('role')).toBe('switch');
    expect(sw.attributes('aria-checked')).toBe('true');
    expect(
      wrapper.get('[aria-label="Show /path/to/archive in the library"]').attributes('aria-checked'),
    ).toBe('false');
    const item = (path: string) => wrapper.findAll('li').find((li) => li.text().includes(path))!;
    expect(item('/path/to/nas').text()).toContain('Not found');
    expect(item('/path/to/music').text()).not.toContain('Not found');
    expect(item('/path/to/archive').text()).not.toContain('Not found');
    expect(wrapper.findAll('.opacity-50').some((e) => e.text() === '/path/to/archive')).toBe(true);

    await sw.trigger('click');
    await flushPromises();
    const call = fetchMock.mock.calls.find(([, init]) => init?.method === 'PATCH');
    expect(call?.[0]).toBe('/api/v1/roots/1');
    expect(JSON.parse(call?.[1]?.body as string)).toEqual({ enabled: false });
  });

  it('shows an error inline when the switch fails', async () => {
    const { wrapper } = setup(true, () =>
      respond(500, { error: { code: 'internal', message: 'disk on fire' } }),
    );
    await flushPromises();
    await wrapper.get('[aria-label="Show /path/to/music in the library"]').trigger('click');
    await flushPromises();
    expect(wrapper.get('[role="alert"]').text()).toBe('disk on fire');
  });

  it('shows a plain user the state without a switch', async () => {
    const { wrapper } = setup(false);
    await flushPromises();
    expect(wrapper.find('[role="switch"]').exists()).toBe(false);
    const state = (path: string) =>
      wrapper
        .findAll('li')
        .find((li) => li.text().includes(path))!
        .text();
    expect(state('/path/to/music')).toContain('On');
    expect(state('/path/to/archive')).toContain('Off');
    expect(state('/path/to/nas')).toContain('On');
  });
});

describe('SettingsView ListenBrainz', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('connects with a token and shows the user', async () => {
    const { wrapper, fetchMock } = setup(true);
    const get = fetchMock.getMockImplementation()!;
    fetchMock.mockImplementation((url: string, init?: RequestInit) =>
      init?.method === 'PUT'
        ? respond(200, { ...settings, listenBrainz: { enabled: true, user: 'tester' } })
        : get(url, init),
    );
    await flushPromises();
    const input = wrapper.get('[aria-label="ListenBrainz user token"]');
    await input.setValue(' secret ');
    await wrapper
      .findAll('form')
      .find((f) => f.find('[aria-label="ListenBrainz user token"]').exists())!
      .trigger('submit');
    await flushPromises();
    const call = fetchMock.mock.calls.find(([, init]) => init?.method === 'PUT');
    expect(JSON.parse(call?.[1]?.body as string)).toEqual({ listenBrainz: { token: ' secret ' } });
    expect(wrapper.text()).toContain('Sending plays as tester');
    expect(wrapper.find('[aria-label="ListenBrainz user token"]').exists()).toBe(false);
  });

  it('says plays wait when the token stopped working', async () => {
    const { wrapper } = setup(true, undefined, {
      ...settings,
      listenBrainz: {
        enabled: true,
        user: 'tester',
        error: 'ListenBrainz did not accept the token',
      },
    });
    await flushPromises();
    expect(wrapper.text()).toContain('Not sending plays as tester');
    expect(wrapper.text()).not.toContain('Sending plays as tester');
    expect(wrapper.find('[aria-label="ListenBrainz user token"]').exists()).toBe(true);
  });

  it('shows a plain user no token field', async () => {
    const { wrapper } = setup(false);
    await flushPromises();
    expect(wrapper.find('[aria-label="ListenBrainz user token"]').exists()).toBe(false);
  });
});

describe('SettingsView About', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    document.head.querySelector('meta[name="musicd-desktop-version"]')?.remove();
  });

  it('shows the server version only in a browser', async () => {
    const { wrapper } = setup(true);
    await flushPromises();
    const about = wrapper.findAll('section').find((s) => s.text().startsWith('About'))!;
    expect(about.text()).toContain('Server versionv1.2.0 (abc1234)');
    expect(about.text()).not.toContain('Desktop app version');
  });

  it('shows the desktop app version beside the server one in the app', async () => {
    const meta = document.createElement('meta');
    meta.name = 'musicd-desktop-version';
    meta.content = 'v1.3.0 (def5678)';
    document.head.append(meta);
    const { wrapper } = setup(true);
    await flushPromises();
    const about = wrapper.findAll('section').find((s) => s.text().startsWith('About'))!;
    expect(about.text()).toContain('Server versionv1.2.0 (abc1234)');
    expect(about.text()).toContain('Desktop app versionv1.3.0 (def5678)');
  });
});
