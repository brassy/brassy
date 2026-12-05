<script setup lang="ts">
import { Plus, RefreshCw, Trash2 } from '@lucide/vue';
import { useQuery, useQueryClient } from '@tanstack/vue-query';
import { computed, ref } from 'vue';
import { api } from '@/api/client';
import SpotifySettings from '@/components/spotify/SpotifySettings.vue';
import { desktopPlayerId, desktopVersion } from '@/lib/desktop';
import type { ReplayGain } from '@/api/types';
import { formatBytes, formatLongDuration } from '@/lib/format';
import { applyTheme, currentTheme, type Theme } from '@/lib/theme';
import { useAuthStore } from '@/stores/auth';
import { useScanStore } from '@/stores/scan';
import { useToastsStore } from '@/stores/toasts';

const qc = useQueryClient();
const toasts = useToastsStore();
const scan = useScanStore();
const auth = useAuthStore();
const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
const appVersion = desktopVersion();
const inApp = desktopPlayerId() !== null;
const system = useQuery({
  queryKey: ['system'],
  queryFn: api.system,
  enabled: computed(() => auth.isAdmin),
});
const stats = useQuery({ queryKey: ['stats'], queryFn: api.stats });
const scanStatus = useQuery({
  queryKey: ['scan'],
  queryFn: api.scanStatus,
  refetchInterval: () => (scan.progress.running ? 1000 : false),
});
const newDir = ref('');
const theme = ref<Theme>(currentTheme());
const dirs = computed(() => settings.data.value?.musicDirs ?? []);

async function saveDirs(list: string[]) {
  try {
    await api.updateSettings(list);
    await qc.invalidateQueries({ queryKey: ['settings'] });
  } catch (e) {
    toasts.push(e instanceof Error ? e.message : String(e), 'error');
  }
}
async function addDir() {
  const d = newDir.value.trim();
  if (!d) return;
  await saveDirs([...dirs.value.map((x) => x.path), d]);
  newDir.value = '';
}
async function removeDir(path: string) {
  if (!confirm(`Remove ${path} from the library? Files on disk are not touched.`)) return;
  await saveDirs(dirs.value.filter((x) => x.path !== path).map((x) => x.path));
}
const switching = ref<Record<number, boolean>>({});
const switchErrors = ref<Record<number, string>>({});
async function setRootEnabled(id: number, enabled: boolean) {
  switching.value = { ...switching.value, [id]: true };
  const { [id]: _cleared, ...rest } = switchErrors.value;
  switchErrors.value = rest;
  try {
    await api.setRootEnabled(id, enabled);
    await qc.invalidateQueries({ predicate: (q) => q.queryKey[0] !== 'queue' });
  } catch (e) {
    switchErrors.value = {
      ...switchErrors.value,
      [id]: e instanceof Error ? e.message : String(e),
    };
  } finally {
    switching.value = { ...switching.value, [id]: false };
  }
}
async function rescan(full: boolean) {
  try {
    await api.startScan(full);
    scan.set({ running: true, scanned: 0, total: 0, current: '' });
    toasts.push(full ? 'Full rescan started' : 'Rescan started');
  } catch (e) {
    toasts.push(e instanceof Error ? e.message : String(e), 'error');
  }
}
const rgModes: { value: ReplayGain['mode']; label: string }[] = [
  { value: 'off', label: 'Off' },
  { value: 'track', label: 'Track' },
  { value: 'album', label: 'Album' },
  { value: 'auto', label: 'Auto' },
];
const rg = computed(() => settings.data.value?.replayGain);
async function setReplayGain(change: Partial<ReplayGain>) {
  if (!rg.value) return;
  try {
    const s = await api.setReplayGain({ ...rg.value, ...change });
    qc.setQueryData(['settings'], s);
  } catch (e) {
    toasts.push(e instanceof Error ? e.message : String(e), 'error');
  }
}
function setPreamp(e: Event) {
  const v = Number((e.target as HTMLInputElement).value);
  if (Number.isFinite(v)) setReplayGain({ preamp: Math.max(-15, Math.min(15, v)) });
}

const lb = computed(() => settings.data.value?.listenBrainz);
const lbToken = ref('');
const lbSaving = ref(false);
async function setListenBrainzToken(token: string) {
  lbSaving.value = true;
  try {
    qc.setQueryData(['settings'], await api.setListenBrainzToken(token));
    lbToken.value = '';
  } catch (e) {
    toasts.push(e instanceof Error ? e.message : String(e), 'error');
  } finally {
    lbSaving.value = false;
  }
}

function setTheme(t: Theme) {
  theme.value = t;
  applyTheme(t);
}
</script>

<template>
  <div class="max-w-3xl space-y-10 p-4 md:p-8">
    <h1 class="text-2xl font-semibold tracking-tight">Settings</h1>
    <p v-if="!auth.isAdmin" class="text-sm text-zinc-500">
      Only an admin can change the library and playback settings.
    </p>

    <section>
      <h2 class="mb-3 text-lg font-semibold">Music folders</h2>
      <ul class="space-y-2">
        <li v-for="d in dirs" :key="d.id" class="rounded-lg bg-zinc-500/5 px-3 py-2">
          <div class="flex items-center gap-3">
            <span
              class="min-w-0 flex-1 truncate font-mono text-sm"
              :class="{ 'opacity-50': !d.enabled }"
              :title="d.path"
              >{{ d.path }}</span
            >
            <span
              v-if="!d.available"
              class="shrink-0 rounded-full bg-amber-500/15 px-2 py-0.5 text-xs text-amber-600"
              >Not found</span
            >
            <button
              v-if="auth.isAdmin"
              type="button"
              role="switch"
              :aria-checked="d.enabled"
              :aria-label="`Show ${d.path} in the library`"
              :disabled="switching[d.id]"
              class="relative inline-flex h-6 w-10 shrink-0 items-center rounded-full transition-colors disabled:opacity-50"
              :class="d.enabled ? 'bg-accent' : 'bg-zinc-500/40'"
              @click="setRootEnabled(d.id, !d.enabled)"
            >
              <span
                class="inline-block h-4 w-4 rounded-full bg-white shadow transition-transform"
                :class="d.enabled ? 'translate-x-5' : 'translate-x-1'"
                aria-hidden="true"
              />
            </button>
            <span v-else class="shrink-0 text-xs text-zinc-500">{{
              d.enabled ? 'On' : 'Off'
            }}</span>
            <button
              v-if="auth.isAdmin"
              class="inline-flex h-8 w-8 items-center justify-center rounded-full hover:bg-zinc-500/15"
              :aria-label="`Remove ${d.path}`"
              @click="removeDir(d.path)"
            >
              <Trash2 class="h-4 w-4" aria-hidden="true" />
            </button>
          </div>
          <p v-if="switchErrors[d.id]" class="mt-1 text-xs text-red-500" role="alert">
            {{ switchErrors[d.id] }}
          </p>
        </li>
      </ul>
      <form v-if="auth.isAdmin" class="mt-3 flex gap-2" @submit.prevent="addDir">
        <input
          v-model="newDir"
          placeholder="/path/to/music"
          aria-label="Folder path"
          class="min-w-0 flex-1 rounded-lg border border-zinc-300 bg-transparent px-3 py-1.5 font-mono text-sm dark:border-zinc-700"
        />
        <button
          class="inline-flex items-center gap-1.5 rounded-lg bg-accent px-3 py-1.5 text-sm font-medium text-zinc-950"
        >
          <Plus class="h-4 w-4" aria-hidden="true" /> Add
        </button>
      </form>
    </section>

    <section>
      <h2 class="mb-3 text-lg font-semibold">Library</h2>
      <p v-if="stats.data.value" class="text-sm text-zinc-500">
        {{ stats.data.value.tracks }} tracks · {{ stats.data.value.albums }} albums ·
        {{ stats.data.value.artists }} artists ·
        {{ formatLongDuration(stats.data.value.durationMs) }} ·
        {{ formatBytes(stats.data.value.sizeBytes) }}
      </p>
      <div v-if="auth.isAdmin" class="mt-3 flex flex-wrap gap-2">
        <button class="btn" :disabled="scan.progress.running" @click="rescan(false)">
          <RefreshCw class="h-4 w-4" aria-hidden="true" /> Rescan
        </button>
        <button class="btn" :disabled="scan.progress.running" @click="rescan(true)">
          Full rescan
        </button>
      </div>
      <p v-if="scan.progress.running" class="mt-2 truncate text-sm text-zinc-500" role="status">
        Scanning: {{ scan.progress.scanned }} files · {{ scan.progress.current }}
      </p>
      <details v-if="scanStatus.data.value?.errors?.length" class="mt-2 text-sm">
        <summary class="cursor-pointer text-amber-600">
          {{ scanStatus.data.value.errors.length }} files could not be read
        </summary>
        <ul class="mt-2 space-y-1 font-mono text-xs">
          <li v-for="e in scanStatus.data.value.errors" :key="e.path">
            {{ e.path }}: {{ e.error }}
          </li>
        </ul>
      </details>
    </section>

    <section v-if="rg">
      <h2 class="mb-3 text-lg font-semibold">ReplayGain</h2>
      <p class="mb-3 text-xs text-zinc-500">
        Evens out loudness using the ReplayGain tags in your files. Applies to Squeezelite players
        and this browser, from the next track on; UPnP players play without it. Auto uses album
        gain, or track gain while the queue is shuffled.
      </p>
      <fieldset
        :disabled="!auth.isAdmin"
        class="flex flex-wrap gap-2"
        role="radiogroup"
        aria-label="ReplayGain mode"
      >
        <button
          v-for="m in rgModes"
          :key="m.value"
          class="btn"
          role="radio"
          :aria-checked="rg.mode === m.value"
          :class="{ 'ring-2 ring-accent': rg.mode === m.value }"
          @click="setReplayGain({ mode: m.value })"
        >
          {{ m.label }}
        </button>
      </fieldset>
      <div class="mt-3 flex flex-wrap items-center gap-x-6 gap-y-2 text-sm">
        <label class="flex items-center gap-2">
          <span class="text-zinc-500">Preamp</span>
          <input
            type="number"
            min="-15"
            max="15"
            step="0.5"
            :value="rg.preamp"
            :disabled="!auth.isAdmin || rg.mode === 'off'"
            class="w-20 rounded-lg border border-zinc-300 bg-transparent px-2 py-1 text-right disabled:opacity-50 dark:border-zinc-700"
            @change="setPreamp"
          />
          <span class="text-zinc-500">dB</span>
        </label>
        <label class="flex items-center gap-2">
          <input
            type="checkbox"
            :checked="rg.preventClipping"
            :disabled="!auth.isAdmin || rg.mode === 'off'"
            class="accent-accent"
            @change="
              setReplayGain({ preventClipping: ($event.target as HTMLInputElement).checked })
            "
          />
          Prevent clipping
        </label>
      </div>
    </section>

    <section v-if="lb">
      <h2 class="mb-3 text-lg font-semibold">ListenBrainz</h2>
      <p class="mb-3 text-xs text-zinc-500">
        Sends every play to ListenBrainz, from players, this browser and Subsonic apps. Plays made
        while it can't be reached are sent later. Turn off scrobbling in your Subsonic apps to avoid
        counting their plays twice.
      </p>
      <div v-if="lb.enabled" class="flex flex-wrap items-center gap-3 text-sm">
        <span v-if="lb.error">
          Not sending plays as <strong>{{ lb.user }}</strong>
        </span>
        <span v-else>
          Sending plays as <strong>{{ lb.user }}</strong>
        </span>
        <button
          v-if="auth.isAdmin"
          class="btn"
          :disabled="lbSaving"
          @click="setListenBrainzToken('')"
        >
          Disconnect
        </button>
      </div>
      <p v-if="lb.error" class="mt-2 text-sm text-red-600 dark:text-red-400" role="alert">
        {{ lb.error }}. Plays are kept until you set a new token.
      </p>
      <form
        v-if="auth.isAdmin && (!lb.enabled || lb.error)"
        class="mt-3 flex flex-wrap gap-2"
        @submit.prevent="setListenBrainzToken(lbToken)"
      >
        <input
          v-model="lbToken"
          type="password"
          autocomplete="off"
          placeholder="User token"
          aria-label="ListenBrainz user token"
          class="min-w-0 flex-1 rounded-full border border-zinc-300 bg-transparent px-4 py-1.5 text-sm dark:border-zinc-700"
        />
        <button class="btn" type="submit" :disabled="lbSaving || !lbToken.trim()">Connect</button>
      </form>
      <p v-if="auth.isAdmin && !lb.enabled" class="mt-2 text-xs text-zinc-500">
        Find your token at
        <a
          href="https://listenbrainz.org/settings/"
          target="_blank"
          rel="noopener noreferrer"
          class="underline"
          >listenbrainz.org/settings</a
        >.
      </p>
      <p v-else-if="!auth.isAdmin && !lb.enabled" class="text-sm text-zinc-500">Off.</p>
    </section>

    <SpotifySettings v-if="inApp" />

    <section>
      <h2 class="mb-3 text-lg font-semibold">Appearance</h2>
      <div class="flex gap-2">
        <button
          class="btn"
          :class="{ 'ring-2 ring-accent': theme === 'dark' }"
          @click="setTheme('dark')"
        >
          Dark
        </button>
        <button
          class="btn"
          :class="{ 'ring-2 ring-accent': theme === 'light' }"
          @click="setTheme('light')"
        >
          Light
        </button>
      </div>
    </section>

    <section>
      <h2 class="mb-3 text-lg font-semibold">Protocols</h2>
      <p class="mb-2 text-xs text-zinc-500">
        Set in config.yaml; changes take effect after a restart.
      </p>
      <dl v-if="settings.data.value" class="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1 text-sm">
        <dt class="text-zinc-500">UPnP control point</dt>
        <dd>{{ settings.data.value.upnp ? 'on' : 'off' }}</dd>
        <dt class="text-zinc-500">UPnP media server</dt>
        <dd>{{ settings.data.value.mediaServer ? 'on (coming in a later release)' : 'off' }}</dd>
        <dt class="text-zinc-500">Slimproto</dt>
        <dd>{{ settings.data.value.slimproto ? 'on' : 'off' }}</dd>
        <dt class="text-zinc-500">OpenSubsonic</dt>
        <dd>{{ settings.data.value.subsonic ? 'on' : 'off' }}</dd>
        <dt class="text-zinc-500">Folder watching</dt>
        <dd>{{ settings.data.value.watch ? 'on' : 'off' }}</dd>
      </dl>
    </section>

    <section v-if="auth.isAdmin">
      <h2 class="mb-3 text-lg font-semibold">About</h2>
      <dl v-if="system.data.value" class="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1 text-sm">
        <dt class="text-zinc-500">Server version</dt>
        <dd>{{ system.data.value.version }} ({{ system.data.value.commit }})</dd>
        <template v-if="appVersion">
          <dt class="text-zinc-500">Desktop app version</dt>
          <dd>{{ appVersion }}</dd>
        </template>
        <dt class="text-zinc-500">Server name</dt>
        <dd>{{ system.data.value.serverName }}</dd>
        <dt class="text-zinc-500">Advertised address</dt>
        <dd>{{ system.data.value.advertiseAddress || 'none found' }}</dd>
        <dt class="text-zinc-500">ffmpeg</dt>
        <dd>{{ system.data.value.ffmpeg || 'not found' }}</dd>
        <dt class="text-zinc-500">Data directory</dt>
        <dd class="truncate font-mono text-xs">{{ system.data.value.dataDir }}</dd>
      </dl>
    </section>
  </div>
</template>

<style scoped>
@reference '../styles/main.css';
.btn {
  @apply inline-flex items-center gap-1.5 rounded-full border border-zinc-300 px-4 py-1.5 text-sm hover:bg-zinc-500/10 disabled:opacity-50 dark:border-zinc-700;
}
</style>
