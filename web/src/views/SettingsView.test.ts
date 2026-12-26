import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { desktopNavigate } from '@/lib/desktop';
import { useAuthStore } from '@/stores/auth';
import SettingsView from './SettingsView.vue';

vi.mock('@/lib/desktop', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/desktop')>()),
  desktopNavigate: vi.fn(),
}));

const roots = [
  { id: 1, path: '/path/to/music', name: 'music', enabled: true, available: true },
  { id: 2, path: '/path/to/archive', name: 'archive', enabled: false, available: true },
  { id: 3, path: '/path/to/nas', name: 'nas', enabled: true, available: false },
];
const settings = {
  musicDirs: roots,
  serverName: 'Brassy',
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

function setup(
  admin: boolean,
  patch?: () => Promise<Response>,
  current: object = settings,
  desktop?: (url: string, init?: RequestInit) => Promise<Response>,
) {
  const fetchMock = vi.fn((url: string, init?: RequestInit) => {
    if (url.startsWith('/desktop/')) return desktop ? desktop(url, init) : respond(404, {});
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
      return respond(200, { version: 'v1.2.0', commit: 'abc1234', serverName: 'Brassy' });
    return respond(200, {});
  });
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  const auth = useAuthStore();
  auth.status = { enabled: true, user: { id: 1, username: 'u', admin } } as typeof auth.status;
  const queryClient = new QueryClient();
  const wrapper = mount(SettingsView, {
    global: { plugins: [pinia, [VueQueryPlugin, { queryClient }]] },
  });
  return { wrapper, fetchMock, queryClient };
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
    document.head.querySelector('meta[name="brassy-desktop-version"]')?.remove();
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
    meta.name = 'brassy-desktop-version';
    meta.content = 'v1.3.0 (def5678)';
    document.head.append(meta);
    const { wrapper } = setup(true);
    await flushPromises();
    const about = wrapper.findAll('section').find((s) => s.text().startsWith('About'))!;
    expect(about.text()).toContain('Server versionv1.2.0 (abc1234)');
    expect(about.text()).toContain('Desktop app versionv1.3.0 (def5678)');
  });
});

describe('SettingsView Spotify', () => {
  const spotify = {
    soloist: {
      mode: 'off',
      path: '',
      hasApiKey: false,
      deviceName: 'Test Mac',
      addr: '',
      launchSupported: true,
    },
    account: { clientId: '' },
    privateHome: false,
  };
  const account = {
    configured: true,
    connected: false,
    user: '',
    error: '',
    redirectUri: 'http://127.0.0.1:8321/desktop/spotify/callback',
    reconnect: false,
  };

  function desktopSetup(
    saved: object = spotify,
    acc: object = account,
    extra?: (url: string, init?: RequestInit) => Promise<Response> | undefined,
  ) {
    const meta = document.createElement('meta');
    meta.name = 'brassy-desktop-player';
    meta.content = 'slimproto:00:00:00:00:00:00';
    document.head.append(meta);
    return setup(true, undefined, settings, (url, init) => {
      const r = extra?.(url, init);
      if (r) return r;
      if (url === '/desktop/spotify/settings') return respond(200, saved);
      if (url === '/desktop/spotify/state') return respond(200, { account: acc });
      if (url === '/desktop/spotify/private/signin')
        return respond(200, { status: '', signedIn: false });
      return respond(404, {});
    });
  }

  afterEach(() => {
    vi.unstubAllGlobals();
    document.head.querySelectorAll('meta[name="brassy-desktop-player"]').forEach((m) => m.remove());
    window.history.replaceState(null, '', '/');
    vi.mocked(desktopNavigate).mockClear();
  });

  it('is hidden outside the desktop app', async () => {
    const { wrapper, fetchMock } = setup(true);
    await flushPromises();
    expect(wrapper.text()).not.toContain('Spotify');
    expect(fetchMock.mock.calls.some(([url]) => String(url).startsWith('/desktop/'))).toBe(false);
  });

  it('shows the fields of the chosen mode and never the key', async () => {
    const { wrapper } = desktopSetup({
      ...spotify,
      soloist: { ...spotify.soloist, mode: 'launch', path: '/path/to/soloist', hasApiKey: true },
    });
    await flushPromises();
    expect(wrapper.get('[aria-label="Soloist binary path"]').element).toHaveProperty(
      'value',
      '/path/to/soloist',
    );
    const key = wrapper.get<HTMLInputElement>('[aria-label="Soloist API key"]');
    expect(key.element.value).toBe('');
    expect(key.attributes('placeholder')).toContain('Saved');
    expect(wrapper.find('[aria-label="Soloist address"]').exists()).toBe(false);

    await wrapper.get('input[value="connect"]').setValue();
    expect(wrapper.find('[aria-label="Soloist address"]').exists()).toBe(true);
    expect(wrapper.find('[aria-label="Soloist binary path"]').exists()).toBe(false);
    await wrapper.get('input[value="off"]').setValue();
    expect(wrapper.find('[aria-label="Soloist address"]').exists()).toBe(false);
    expect(wrapper.find('[aria-label="Soloist API key"]').exists()).toBe(false);
  });

  it('says Soloist plays at the quality picked in the Spotify app', async () => {
    const { wrapper } = desktopSetup(spotify);
    await flushPromises();
    expect(wrapper.text()).toContain(
      'Soloist plays at the quality picked for it in the Spotify app',
    );
  });

  it('sends the key only when one is typed', async () => {
    const saved = {
      ...spotify,
      soloist: { ...spotify.soloist, mode: 'launch', path: '/path/to/soloist', hasApiKey: true },
    };
    const { wrapper, fetchMock } = desktopSetup(saved, account, (_url, init) =>
      init?.method === 'PUT' ? respond(200, saved) : undefined,
    );
    await flushPromises();
    const form = wrapper.findAll('form').find((f) => f.text().includes('Save Soloist'))!;
    await form.trigger('submit');
    await flushPromises();
    const puts = () =>
      fetchMock.mock.calls
        .filter(([, init]) => init?.method === 'PUT')
        .map(([, init]) => JSON.parse(init?.body as string));
    expect(puts()[0].soloist).not.toHaveProperty('apiKey');

    await wrapper.get('[aria-label="Soloist API key"]').setValue('<soloist-api-key>');
    await form.trigger('submit');
    await flushPromises();
    expect(puts()[1].soloist.apiKey).toBe('<soloist-api-key>');
  });

  it("saves the switch for Spotify's own mixes alone, asks for them and says why there are none", async () => {
    let privateHome = false;
    let unavailable = 'refused';
    const { wrapper, fetchMock, queryClient } = desktopSetup(spotify, account, (url, init) => {
      if (url === '/desktop/spotify/settings' && init?.method === 'PUT')
        privateHome = JSON.parse(init.body as string).privateHome;
      if (url === '/desktop/spotify/settings') return respond(200, { ...spotify, privateHome });
      if (url === '/desktop/spotify/made-for-you') return respond(200, { unavailable, items: [] });
      return undefined;
    });
    const asked = () =>
      fetchMock.mock.calls.filter(([url]) => url === '/desktop/spotify/made-for-you').length;
    await flushPromises();
    const sw = wrapper.get('[aria-labelledby="spotify-private-home"]');
    expect(sw.attributes('aria-checked')).toBe('false');
    expect(asked()).toBe(0);
    await wrapper.get('[aria-label="Spotify client ID"]').setValue('half-typed');
    const opened = ['spotify-context', 'spotify:playlist:p1'];
    queryClient.setQueryData(opened, { tracks: null });

    await sw.trigger('click');
    await flushPromises();
    expect(queryClient.getQueryState(opened)?.isInvalidated).toBe(true);
    expect(
      fetchMock.mock.calls
        .filter(([, init]) => init?.method === 'PUT')
        .map(([, init]) => JSON.parse(init?.body as string)),
    ).toEqual([{ privateHome: true }]);
    expect(sw.attributes('aria-checked')).toBe('true');
    expect(asked()).toBe(1);
    expect(wrapper.text()).toContain("Spotify refused this app's sign-in for them");
    expect(wrapper.get('[aria-label="Spotify client ID"]').element).toHaveProperty(
      'value',
      'half-typed',
    );

    await sw.trigger('click');
    await flushPromises();
    expect(sw.attributes('aria-checked')).toBe('false');
    expect(wrapper.text()).not.toContain('Spotify refused');

    for (const [reason, notice] of [
      ['failed', "Spotify didn't send them"],
      ['signin', 'or sign in again'],
    ] as const) {
      unavailable = reason;
      await sw.trigger('click');
      await flushPromises();
      expect(wrapper.text()).toContain(notice);
      await sw.trigger('click');
      await flushPromises();
    }
  });

  it("signs in for Spotify's own mixes with a code, asks for them again and signs out", async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] });
    try {
      let status = '';
      const { wrapper, fetchMock } = desktopSetup(
        { ...spotify, privateHome: true },
        account,
        (url, init) => {
          if (url === '/desktop/spotify/made-for-you')
            return respond(200, { unavailable: status === 'approved' ? '' : 'signin', items: [] });
          if (url === '/desktop/spotify/private/account') {
            status = '';
            return respond(204, undefined);
          }
          if (url !== '/desktop/spotify/private/signin') return undefined;
          if (init?.method !== 'POST')
            return respond(200, { status, signedIn: status === 'approved' });
          status = 'pending';
          return respond(200, {
            userCode: 'ABC123',
            verificationUri: 'https://spotify.test/pair',
            verificationUriComplete: 'https://spotify.test/pair?code=ABC123',
            expiresAt: '2026-01-01T00:05:00Z',
          });
        },
      );
      const asked = () =>
        fetchMock.mock.calls.filter(([url]) => url === '/desktop/spotify/made-for-you').length;
      const poll = async () => {
        await vi.advanceTimersByTimeAsync(2000);
        await vi.advanceTimersByTimeAsync(10);
      };
      await vi.advanceTimersByTimeAsync(10);
      const group = wrapper.get('[aria-label="Sign-in for Spotify\'s own mixes"]');
      const button = (text: string) => group.findAll('button').find((b) => b.text() === text);
      expect(group.text()).not.toContain('Signed in');

      for (const [end, error] of [
        ['expired', 'The code expired'],
        ['denied', 'did not get your permission'],
        ['failed', "The sign-in didn't work"],
      ]) {
        await button('Sign in to Spotify')!.trigger('click');
        await vi.advanceTimersByTimeAsync(10);
        expect(group.text()).toContain('ABC123');
        expect(group.get('a').attributes('href')).toBe('https://spotify.test/pair?code=ABC123');
        status = end;
        await poll();
        expect(group.text()).toContain(error);
        expect(group.text()).not.toContain('ABC123');
      }

      await button('Sign in to Spotify')!.trigger('click');
      await vi.advanceTimersByTimeAsync(10);
      const before = asked();
      status = 'approved';
      await poll();
      expect(asked()).toBe(before + 1);
      expect(group.text()).toContain('Signed in');
      expect(group.text()).not.toContain('ABC123');
      expect(button('Sign in to Spotify')).toBeUndefined();
      expect(wrapper.text()).not.toContain('or sign in again');

      await button('Sign out')!.trigger('click');
      await vi.advanceTimersByTimeAsync(10);
      expect(status).toBe('');
      expect(group.text()).not.toContain('Signed in');
      expect(button('Sign in to Spotify')).toBeDefined();
    } finally {
      vi.useRealTimers();
    }
  });

  it('asks for the mixes again when a sign-in started before the page loaded is approved', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] });
    try {
      let status = 'pending';
      const { wrapper, fetchMock } = desktopSetup(
        { ...spotify, privateHome: true },
        account,
        (url) => {
          if (url === '/desktop/spotify/made-for-you')
            return respond(200, { unavailable: status === 'approved' ? '' : 'signin', items: [] });
          if (url === '/desktop/spotify/private/signin')
            return respond(200, { status, signedIn: status === 'approved' });
          return undefined;
        },
      );
      const asked = () =>
        fetchMock.mock.calls.filter(([url]) => url === '/desktop/spotify/made-for-you').length;
      await vi.advanceTimersByTimeAsync(10);
      expect(wrapper.text()).toContain('Get a new code');
      expect(asked()).toBe(1);
      status = 'approved';
      await vi.advanceTimersByTimeAsync(2010);
      expect(asked()).toBe(2);
      expect(wrapper.text()).not.toContain('or sign in again');
    } finally {
      vi.useRealTimers();
    }
  });

  it('says why a new sign-in ended while an earlier one is saved, and still signs out', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] });
    try {
      let status = 'approved';
      let signedIn = true;
      let unavailable = 'signin';
      const { wrapper } = desktopSetup({ ...spotify, privateHome: true }, account, (url, init) => {
        if (url === '/desktop/spotify/made-for-you')
          return respond(200, { unavailable, items: [] });
        if (url === '/desktop/spotify/private/account') {
          status = '';
          signedIn = false;
          return respond(204, undefined);
        }
        if (url !== '/desktop/spotify/private/signin') return undefined;
        if (init?.method !== 'POST') return respond(200, { status, signedIn });
        status = 'pending';
        return respond(200, {
          userCode: 'ABC123',
          verificationUri: 'https://spotify.test/pair',
          verificationUriComplete: '',
          expiresAt: '2026-01-01T00:05:00Z',
        });
      });
      await vi.advanceTimersByTimeAsync(10);
      const group = wrapper.get('[aria-label="Sign-in for Spotify\'s own mixes"]');
      const button = (text: string) => group.findAll('button').find((b) => b.text() === text);
      const end = async (as: string) => {
        await button('Sign in to Spotify')!.trigger('click');
        await vi.advanceTimersByTimeAsync(10);
        expect(group.text()).toContain('ABC123');
        expect(button('Sign out')).toBeDefined();
        status = as;
        await vi.advanceTimersByTimeAsync(2010);
        expect(group.text()).not.toContain('ABC123');
        expect(button('Sign out')).toBeDefined();
      };

      await end('denied');
      expect(group.get('[role="alert"]').text()).toContain('did not get your permission');

      unavailable = '';
      await end('approved');
      expect(group.find('[role="alert"]').exists()).toBe(false);
      expect(wrapper.text()).not.toContain('or sign in again');

      await button('Sign out')!.trigger('click');
      await vi.advanceTimersByTimeAsync(10);
      expect(button('Sign out')).toBeUndefined();
    } finally {
      vi.useRealTimers();
    }
  });

  it('asks for the mixes again when they were asked for just before the approval', async () => {
    let asked = 0;
    let answerStatus!: (r: Response) => void;
    const status = new Promise<Response>((resolve) => (answerStatus = resolve));
    const { wrapper } = desktopSetup({ ...spotify, privateHome: true }, account, (url) => {
      if (url === '/desktop/spotify/made-for-you')
        return respond(200, { unavailable: asked++ ? '' : 'signin', items: [] });
      if (url === '/desktop/spotify/private/signin') return status;
      return undefined;
    });
    await flushPromises();
    expect(asked).toBe(1);
    answerStatus(await respond(200, { status: 'approved', signedIn: true }));
    await flushPromises();
    expect(wrapper.text()).toContain('Signed in');
    expect(asked).toBe(2);
    expect(wrapper.text()).not.toContain('or sign in again');
  });

  it('warns when the address is not on this Mac', async () => {
    const { wrapper } = desktopSetup({
      ...spotify,
      soloist: { ...spotify.soloist, mode: 'connect', addr: '127.0.0.1:9000' },
    });
    await flushPromises();
    const addr = wrapper.get('[aria-label="Soloist address"]');
    expect(wrapper.text()).not.toContain('no password');
    for (const local of ['localhost:9000', '[::1]:9000', '127.0.0.1']) {
      await addr.setValue(local);
      expect(wrapper.text()).not.toContain('no password');
    }
    await addr.setValue('192.168.1.10:9000');
    expect(wrapper.text()).toContain('no password');
  });

  it('shows the redirect URI to register', async () => {
    const { wrapper } = desktopSetup();
    await flushPromises();
    expect(wrapper.text()).toContain('http://127.0.0.1:8321/desktop/spotify/callback');
  });

  it('connects by going to the URL the app returns', async () => {
    const { wrapper } = desktopSetup(spotify, account, (url, init) =>
      url === '/desktop/spotify/authorize' && init?.method === 'POST'
        ? respond(200, { url: 'https://accounts.spotify.com/authorize?state=abc' })
        : undefined,
    );
    await flushPromises();
    await wrapper.get('[aria-label="Connect Spotify account"]').trigger('click');
    await flushPromises();
    expect(desktopNavigate).toHaveBeenCalledWith(
      'https://accounts.spotify.com/authorize?state=abc',
    );
  });

  it('shows a failed sign-in from the redirect', async () => {
    window.history.replaceState(null, '', '/settings?spotify_error=access_denied#spotify');
    const { wrapper } = desktopSetup();
    await flushPromises();
    expect(wrapper.get('[role="alert"]').text()).toContain('did not get your permission');
  });

  it('scrolls to the Spotify section only when the URL names it', async () => {
    const scroll = vi.spyOn(HTMLElement.prototype, 'scrollIntoView').mockImplementation(() => {});
    try {
      const plain = desktopSetup();
      await flushPromises();
      expect(scroll).not.toHaveBeenCalled();
      plain.wrapper.unmount();

      window.history.replaceState(null, '', '/settings#spotify');
      desktopSetup();
      await flushPromises();
      expect(scroll).toHaveBeenCalledTimes(1);
      expect(scroll.mock.contexts[0]).toHaveProperty('id', 'spotify');
    } finally {
      scroll.mockRestore();
    }
  });

  it('follows a connected account: its name, then a dropped token', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    try {
      const reads = [
        { ...account, connected: true, user: '' },
        { ...account, connected: true, user: 'tester' },
        account,
      ];
      let read = 0;
      const { wrapper, fetchMock } = desktopSetup(spotify, account, (url) =>
        url === '/desktop/spotify/state'
          ? respond(200, { account: reads[Math.min(read++, reads.length - 1)] })
          : undefined,
      );
      await flushPromises();
      expect(wrapper.text()).toContain('Connected');
      expect(wrapper.text()).not.toContain('Connected as');

      vi.advanceTimersByTime(5000);
      await flushPromises();
      expect(wrapper.text()).toContain('Connected as tester');

      vi.advanceTimersByTime(5000);
      await flushPromises();
      expect(wrapper.find('[aria-label="Connect Spotify account"]').exists()).toBe(true);

      // A disconnected account is not read again.
      const before = fetchMock.mock.calls.length;
      vi.advanceTimersByTime(15000);
      await flushPromises();
      expect(fetchMock.mock.calls.length).toBe(before);
    } finally {
      vi.useRealTimers();
    }
  });

  it('asks a sign-in that lacks a scope for access, until it has them', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    try {
      const reads = [
        { ...account, connected: true, user: 'tester', reconnect: true },
        { ...account, connected: true, user: 'tester', reconnect: false },
      ];
      let read = 0;
      const { wrapper } = desktopSetup(spotify, account, (url) =>
        url === '/desktop/spotify/state'
          ? respond(200, { account: reads[Math.min(read++, reads.length - 1)] })
          : undefined,
      );
      await flushPromises();
      const allow = () => wrapper.findAll('button').filter((b) => b.text() === 'Allow access');
      expect(wrapper.text()).toContain('Spotify needs your permission');
      expect(allow()).toHaveLength(1);

      vi.advanceTimersByTime(5000);
      await flushPromises();
      expect(wrapper.text()).not.toContain('Spotify needs your permission');
      expect(allow()).toHaveLength(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it('disconnects with a JSON request, as the app requires', async () => {
    const { wrapper, fetchMock } = desktopSetup(
      spotify,
      { ...account, connected: true, user: 'tester' },
      (url, init) =>
        url === '/desktop/spotify/account' && init?.method === 'DELETE'
          ? Promise.resolve(
              new Response(null, {
                status:
                  new Headers(init.headers).get('Content-Type') === 'application/json' ? 204 : 415,
              }),
            )
          : undefined,
    );
    await flushPromises();
    expect(wrapper.text()).toContain('Connected as tester');
    await wrapper
      .findAll('button')
      .find((b) => b.text() === 'Disconnect')!
      .trigger('click');
    await flushPromises();
    const call = fetchMock.mock.calls.find(([, init]) => init?.method === 'DELETE')!;
    expect(new Headers(call[1]?.headers).get('Content-Type')).toBe('application/json');
  });
});
