<script setup lang="ts">
import { Copy } from '@lucide/vue';
import { useIsFetching, useQuery, useQueryClient } from '@tanstack/vue-query';
import { computed, nextTick, ref, watch } from 'vue';
import { api } from '@/api/client';
import type { SpotifySettings } from '@/api/types';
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

// The form follows the saved settings, which a save answers with.
watch(
  () => settings.data.value,
  (s) => {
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

function fail(e: unknown) {
  toasts.push(e instanceof Error ? e.message : String(e), 'error');
}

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
    fail(e);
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
    fail(e);
  } finally {
    saving.value = false;
  }
}

async function connect() {
  try {
    desktopNavigate((await api.spotifyAuthorize()).url);
  } catch (e) {
    fail(e);
  }
}

async function disconnect() {
  try {
    await api.spotifyDisconnect();
    await qc.invalidateQueries({ queryKey: ['spotify-account'] });
  } catch (e) {
    fail(e);
  }
}

async function copyRedirect(uri: string) {
  try {
    await navigator.clipboard.writeText(uri);
    toasts.push('Redirect URI copied');
  } catch (e) {
    fail(e);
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
    <h2 class="mb-3 text-lg font-semibold">Spotify (this app)</h2>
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
            class="field"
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
              class="field min-w-0 flex-1"
            />
            <button
              v-if="settings.data.value.soloist.hasApiKey"
              type="button"
              class="btn"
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
            class="field"
          />
        </template>
        <template v-else-if="mode === 'connect'">
          <input
            v-model="addr"
            type="text"
            autocomplete="off"
            placeholder="127.0.0.1:9000"
            aria-label="Soloist address"
            class="field"
          />
          <p v-if="remote" class="text-sm text-amber-600 dark:text-amber-400" role="alert">
            This isn't this Mac. Soloist's WebSocket has no password, so anyone on that network can
            control it.
          </p>
        </template>
        <button class="btn" type="submit" :disabled="saving">Save Soloist</button>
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
          class="field min-w-0 flex-1"
        />
        <button
          class="btn"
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
            class="btn"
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
            <button class="btn" @click="disconnect()">Disconnect</button>
            <template v-if="account.data.value.reconnect">
              <span class="text-neutral-600 dark:text-neutral-400">
                Reconnect to see playlist and Liked Songs tracks, and what played last.
              </span>
              <button class="btn" aria-label="Reconnect Spotify account" @click="connect()">
                Connect
              </button>
            </template>
          </template>
          <button
            v-else
            class="btn"
            aria-label="Connect Spotify account"
            :disabled="!account.data.value.configured"
            @click="connect()"
          >
            Connect
          </button>
        </div>
        <p v-if="account.data.value.error" class="text-sm text-red-600 dark:text-red-400">
          {{ account.data.value.error }}
        </p>
      </div>
    </template>
  </section>
</template>

<style scoped>
@reference '../../styles/main.css';
.btn {
  @apply inline-flex items-center gap-1.5 rounded-full border border-zinc-300 px-4 py-1.5 text-sm hover:bg-zinc-500/10 disabled:opacity-50 dark:border-zinc-700;
}
.field {
  @apply block w-full rounded-full border border-zinc-300 bg-transparent px-4 py-1.5 text-sm dark:border-zinc-700;
}
</style>
