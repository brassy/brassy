<script setup lang="ts">
import { Copy } from '@lucide/vue';
import { useIsFetching, useQuery, useQueryClient } from '@tanstack/vue-query';
import { computed, nextTick, ref, watch } from 'vue';
import { api } from '@/api/client';
import SpotifyAllowAccess from '@/components/spotify/SpotifyAllowAccess.vue';
import type { SpotifyMadeForYou, SpotifyPrivateSignIn, SpotifySettings } from '@/api/types';
import { useSpotifyMadeForYou } from '@/composables/useSpotifyRows';
import { desktopNavigate } from '@/lib/desktop';
import { useToastsStore } from '@/stores/toasts';

const qc = useQueryClient();
const toasts = useToastsStore();
const settings = useQuery({
  queryKey: ['spotify-settings'],
  queryFn: api.spotifySettings,
  staleTime: Infinity,
});
// The app learns the user's name, and that Spotify refused the token, only after a state
// request, so a connected account is read again while the page is open.
const accountEvery = 5000;
const account = useQuery({
  queryKey: ['spotify-account'],
  queryFn: api.spotifyAccount,
  staleTime: Infinity,
  refetchInterval: (q) => (q.state.data?.connected ? accountEvery : false),
});

type Mode = SpotifySettings['soloist']['mode'];
const mode = ref<Mode>('off');
const path = ref('');
const deviceName = ref('');
const addr = ref('');
const apiKey = ref('');
const clientId = ref('');
const saving = ref(false);

// The form follows the saved settings, which a save answers with. The switch for Spotify's own mixes
// is saved on its own, so it leaves what is typed here alone.
watch(
  [() => settings.data.value?.soloist, () => settings.data.value?.account],
  () => {
    const s = settings.data.value;
    if (!s) return;
    mode.value = s.soloist.mode;
    path.value = s.soloist.path;
    deviceName.value = s.soloist.deviceName;
    addr.value = s.soloist.addr;
    clientId.value = s.account.clientId;
    apiKey.value = '';
  },
  { immediate: true },
);

const modes: { value: Mode; label: string }[] = [
  { value: 'off', label: 'Off' },
  { value: 'launch', label: 'Run Soloist on this Mac' },
  { value: 'connect', label: 'Connect to a running Soloist' },
];

/** True for a host other than this computer: Soloist's WebSocket has no authentication. */
const remote = computed(() => {
  const a = addr.value.trim();
  if (!a) return false;
  const host = (
    a.startsWith('[') ? a.slice(1, a.indexOf(']')) : a.replace(/:\d*$/, '')
  ).toLowerCase();
  return !(host === 'localhost' || host === '::1' || /^127(\.\d{1,3}){3}$/.test(host));
});

async function saveSoloist(key?: string) {
  saving.value = true;
  try {
    const soloist: NonNullable<Parameters<typeof api.saveSpotifySettings>[0]['soloist']> = {
      mode: mode.value,
      path: path.value,
      deviceName: deviceName.value,
      addr: addr.value,
    };
    const k = key ?? (apiKey.value ? apiKey.value : undefined);
    if (k !== undefined) soloist.apiKey = k;
    qc.setQueryData(['spotify-settings'], await api.saveSpotifySettings({ soloist }));
  } catch (e) {
    toasts.error(e);
  } finally {
    saving.value = false;
  }
}

async function saveClientId() {
  saving.value = true;
  try {
    qc.setQueryData(
      ['spotify-settings'],
      await api.saveSpotifySettings({ account: { clientId: clientId.value } }),
    );
    await qc.invalidateQueries({ queryKey: ['spotify-account'] });
  } catch (e) {
    toasts.error(e);
  } finally {
    saving.value = false;
  }
}

const { query: mixes } = useSpotifyMadeForYou(computed(() => !!settings.data.value?.privateHome));
const noMixes: Record<SpotifyMadeForYou['unavailable'], string> = {
  '': '',
  off: '',
  signin: 'Sign in below, or sign in again, to get them.',
  refused: "Spotify refused this app's sign-in for them.",
  failed: "Spotify didn't send them. The app's log says why.",
};
const mixesNotice = computed(() =>
  settings.data.value?.privateHome ? noMixes[mixes.data.value?.unavailable ?? ''] : '',
);

/** Fetches again what the private API fills in: the mixes, playlists and artists' pages. */
const askAgain = () =>
  Promise.all([
    qc.invalidateQueries({ queryKey: ['spotify-made-for-you'] }),
    qc.invalidateQueries({ queryKey: ['spotify-context'] }),
    qc.invalidateQueries({ queryKey: ['spotify-artist-page'] }),
  ]);

async function savePrivateHome(privateHome: boolean) {
  saving.value = true;
  try {
    qc.setQueryData(['spotify-settings'], await api.saveSpotifySettings({ privateHome }));
    await askAgain();
  } catch (e) {
    toasts.error(e);
  } finally {
    saving.value = false;
  }
}

// The private API has a sign-in of its own, approved with a code on Spotify's site.
const privateStatus = useQuery({
  queryKey: ['spotify-private-signin'],
  queryFn: api.spotifyPrivateStatus,
  refetchInterval: (q) => (q.state.data?.status === 'pending' ? 2000 : false),
});
const code = ref<SpotifyPrivateSignIn>();
const signIn = computed(() => privateStatus.data.value?.status ?? '');
const signedIn = computed(() => privateStatus.data.value?.signedIn ?? false);
const approved = computed(() => signIn.value === 'approved');
const signInAgain = computed(() => !approved.value || mixes.data.value?.unavailable === 'signin');
const signInErrors: Partial<Record<typeof signIn.value, string>> = {
  expired: 'The code expired. Try again.',
  denied: 'Spotify did not get your permission.',
  failed: "The sign-in didn't work. The app's log says why.",
};
watch(approved, (now) => {
  if (now && mixes.data.value?.unavailable === 'signin') void askAgain();
});

async function privateSignIn() {
  saving.value = true;
  try {
    code.value = await api.spotifyPrivateSignIn();
    qc.setQueryData(['spotify-private-signin'], { status: 'pending', signedIn: signedIn.value });
  } catch (e) {
    toasts.error(e);
  } finally {
    saving.value = false;
  }
}

async function privateSignOut() {
  saving.value = true;
  try {
    await api.spotifyPrivateSignOut();
    qc.setQueryData(['spotify-private-signin'], { status: '', signedIn: false });
    await askAgain();
  } catch (e) {
    toasts.error(e);
  } finally {
    saving.value = false;
  }
}

async function connect() {
  try {
    desktopNavigate((await api.spotifyAuthorize()).url);
  } catch (e) {
    toasts.error(e);
  }
}

async function disconnect() {
  try {
    await api.spotifyDisconnect();
    await qc.invalidateQueries({ queryKey: ['spotify-account'] });
  } catch (e) {
    toasts.error(e);
  }
}

async function copyRedirect(uri: string) {
  try {
    await navigator.clipboard.writeText(uri);
    toasts.push('Redirect URI copied');
  } catch (e) {
    toasts.error(e);
  }
}

// The app sends the window back here after a sign-in, with ?spotify_error= when it failed.
const errors: Record<string, string> = {
  expired: 'The sign-in took too long or was already used. Try again.',
  access_denied: 'Spotify did not get your permission.',
  denied: 'Spotify did not get your permission.',
  no_code: 'Spotify sent no sign-in code. Try again.',
  exchange_failed:
    "Spotify didn't accept the sign-in. Check that the redirect URI is registered and the client ID is right.",
  client_id_changed: 'The client ID changed during the sign-in. Try again.',
  save_failed: "The app couldn't save the account.",
};
// The sign-in and the "Spotify settings" links land on #spotify. The section is the last on the
// page, so it is scrolled to once nothing above it is still loading and growing.
const section = ref<HTMLElement>();
const fetching = useIsFetching();
if (window.location.hash === '#spotify') {
  let scrolled = false;
  watch(
    [() => settings.data.value, fetching],
    async ([s, n]) => {
      if (scrolled || !s || n > 0) return;
      scrolled = true;
      await nextTick();
      section.value?.scrollIntoView({ block: 'start' });
    },
    { immediate: true },
  );
}

const signInError = (() => {
  const code = new URLSearchParams(window.location.search).get('spotify_error');
  return code ? (errors[code] ?? `Spotify sign-in failed (${code}).`) : '';
})();
</script>

<template>
  <section id="spotify" ref="section">
    <h2 class="section-title">Spotify (this app)</h2>
    <p class="mb-3 text-xs text-zinc-500">
      These settings belong to this Mac's app, not to the server. Soloist is Spotify's own receiver,
      which you install yourself.
    </p>
    <p v-if="signInError" class="mb-3 text-sm text-red-600 dark:text-red-400" role="alert">
      {{ signInError }}
    </p>

    <template v-if="settings.data.value">
      <h3 class="mb-2 text-sm font-medium">Soloist</h3>
      <p class="mb-2 text-xs text-zinc-500">
        Soloist plays at the quality picked for it in the Spotify app, Lossless included; the player
        bar shows the format it gets.
      </p>
      <form class="space-y-3 text-sm" @submit.prevent="saveSoloist()">
        <div class="flex flex-wrap gap-4" role="radiogroup" aria-label="Soloist mode">
          <label v-for="m in modes" :key="m.value" class="flex items-center gap-2">
            <input
              v-model="mode"
              type="radio"
              name="soloist-mode"
              :value="m.value"
              class="accent-accent"
              :disabled="m.value === 'launch' && !settings.data.value.soloist.launchSupported"
            />
            {{ m.label }}
          </label>
        </div>
        <p v-if="!settings.data.value.soloist.launchSupported" class="text-xs text-zinc-500">
          Soloist has no build for this Mac, so it can only be connected to.
        </p>

        <template v-if="mode === 'launch'">
          <input
            v-model="path"
            type="text"
            autocomplete="off"
            placeholder="/path/to/soloist"
            aria-label="Soloist binary path"
            class="field-pill block w-full"
          />
          <div class="flex flex-wrap items-center gap-2">
            <input
              v-model="apiKey"
              type="password"
              autocomplete="off"
              :placeholder="
                settings.data.value.soloist.hasApiKey ? 'Saved. Type to replace' : 'API key'
              "
              aria-label="Soloist API key"
              class="field-pill block w-full min-w-0 flex-1"
            />
            <button
              v-if="settings.data.value.soloist.hasApiKey"
              type="button"
              class="btn-outline"
              :disabled="saving"
              @click="saveSoloist('')"
            >
              Remove key
            </button>
          </div>
          <input
            v-model="deviceName"
            type="text"
            autocomplete="off"
            aria-label="Spotify device name"
            class="field-pill block w-full"
          />
        </template>
        <template v-else-if="mode === 'connect'">
          <input
            v-model="addr"
            type="text"
            autocomplete="off"
            placeholder="127.0.0.1:9000"
            aria-label="Soloist address"
            class="field-pill block w-full"
          />
          <p v-if="remote" class="text-sm text-amber-600 dark:text-amber-400" role="alert">
            This isn't this Mac. Soloist's WebSocket has no password, so anyone on that network can
            control it.
          </p>
        </template>
        <button class="btn-outline" type="submit" :disabled="saving">Save Soloist</button>
      </form>

      <h3 class="mt-6 mb-2 text-sm font-medium">Spotify account</h3>
      <p class="mb-2 text-xs text-zinc-500">
        Shows and controls what plays on your account, on any device. It needs your own app from the
        <a
          href="https://developer.spotify.com/dashboard"
          target="_blank"
          rel="noopener noreferrer"
          class="underline"
          >Spotify developer dashboard</a
        >
        and a Premium account.
      </p>
      <form class="flex flex-wrap gap-2 text-sm" @submit.prevent="saveClientId()">
        <input
          v-model="clientId"
          type="text"
          autocomplete="off"
          placeholder="Client ID"
          aria-label="Spotify client ID"
          class="field-pill block w-full min-w-0 flex-1"
        />
        <button
          class="btn-outline"
          type="submit"
          :disabled="saving || clientId.trim() === settings.data.value.account.clientId"
        >
          Save client ID
        </button>
      </form>
      <div v-if="account.data.value" class="mt-3 space-y-2 text-sm">
        <div class="flex flex-wrap items-center gap-2">
          <code class="rounded bg-zinc-500/10 px-2 py-1 text-xs break-all">{{
            account.data.value.redirectUri
          }}</code>
          <button
            type="button"
            class="btn-outline"
            aria-label="Copy the redirect URI"
            @click="copyRedirect(account.data.value.redirectUri)"
          >
            <Copy class="size-4" aria-hidden="true" /> Copy
          </button>
        </div>
        <p class="text-xs text-zinc-500">Add this redirect URI to your Spotify app.</p>
        <div class="flex flex-wrap items-center gap-3">
          <template v-if="account.data.value.connected">
            <span>
              Connected<template v-if="account.data.value.user">
                as <strong>{{ account.data.value.user }}</strong></template
              >
            </span>
            <button class="btn-outline" @click="disconnect()">Disconnect</button>
          </template>
          <button
            v-else
            class="btn-outline"
            aria-label="Connect Spotify account"
            :disabled="!account.data.value.configured"
            @click="connect()"
          >
            Connect
          </button>
        </div>
        <SpotifyAllowAccess v-if="account.data.value.connected && account.data.value.reconnect" />
        <p v-if="account.data.value.error" class="text-sm text-red-600 dark:text-red-400">
          {{ account.data.value.error }}
        </p>
      </div>

      <div class="mt-6 flex items-center gap-3 text-sm">
        <button
          type="button"
          role="switch"
          :aria-checked="settings.data.value.privateHome"
          aria-labelledby="spotify-private-home"
          :disabled="saving"
          class="relative inline-flex h-6 w-10 shrink-0 items-center rounded-full transition-colors disabled:opacity-50"
          :class="settings.data.value.privateHome ? 'bg-accent' : 'bg-zinc-500/40'"
          @click="savePrivateHome(!settings.data.value.privateHome)"
        >
          <span
            class="inline-block h-4 w-4 rounded-full bg-white shadow transition-transform"
            :class="settings.data.value.privateHome ? 'translate-x-5' : 'translate-x-1'"
            aria-hidden="true"
          />
        </button>
        <span id="spotify-private-home">Spotify's own mixes (experimental)</span>
      </div>
      <p class="mt-2 text-xs text-zinc-500">
        Fills "Made for you" on the Spotify page with your Daily Mixes and the like, and lists the
        tracks of playlists you don't own, and adds popular tracks, playlists and similar artists to
        an artist's page, from an API Spotify keeps for its own apps. It needs a sign-in of its own,
        as Spotify's desktop app. It can stop working at any time, and Spotify may restrict an
        account that uses it.
      </p>
      <p v-if="mixesNotice" class="mt-2 text-sm text-amber-600 dark:text-amber-400" role="status">
        {{ mixesNotice }}
      </p>
      <div
        v-if="settings.data.value.privateHome || signedIn"
        class="mt-3 space-y-2 text-sm"
        role="group"
        aria-label="Sign-in for Spotify's own mixes"
      >
        <p v-if="signIn === 'pending' && code">
          Enter <strong class="font-mono">{{ code.userCode }}</strong> at
          <a
            :href="code.verificationUriComplete || code.verificationUri"
            target="_blank"
            rel="noopener noreferrer"
            class="break-all underline"
            >{{ code.verificationUri }}</a
          >
          and allow the access.
        </p>
        <div class="flex flex-wrap items-center gap-3">
          <span v-if="signedIn">Signed in</span>
          <button
            v-if="signInAgain"
            type="button"
            class="btn-outline"
            :disabled="saving"
            @click="privateSignIn()"
          >
            {{ signIn === 'pending' ? 'Get a new code' : 'Sign in to Spotify' }}
          </button>
          <button
            v-if="signedIn"
            type="button"
            class="btn-outline"
            :disabled="saving"
            @click="privateSignOut()"
          >
            Sign out
          </button>
        </div>
        <p v-if="signInErrors[signIn]" class="text-red-600 dark:text-red-400" role="alert">
          {{ signInErrors[signIn] }}
        </p>
      </div>
    </template>
  </section>
</template>
