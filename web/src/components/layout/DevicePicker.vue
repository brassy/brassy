<script setup lang="ts">
import { ArrowLeftRight, Check, Laptop, MonitorSpeaker, RefreshCw } from '@lucide/vue';
import { computed, onBeforeUnmount, ref } from 'vue';
import { api } from '@/api/client';
import type { Device, SpotifyDevice } from '@/api/types';
import { deviceIcon, spotifyDeviceIcon } from '@/lib/deviceIcon';
import { usePlayback } from '@/composables/usePlayback';
import { driverLabel } from '@/lib/format';
import { useDevicesStore } from '@/stores/devices';
import { useSourceStore } from '@/stores/nowPlayingSource';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

const devices = useDevicesStore();
const player = usePlayerStore();
const spotify = useSpotifyStore();
const toasts = useToastsStore();
const source = useSourceStore();
const pb = usePlayback();
const open = ref(false);
const root = ref<HTMLElement>();

// One choice for what the player bar controls: a musicd player, or the Spotify device that
// plays. The menu marks only that one; musicd's selected player carries a note instead while the
// bar shows Spotify.
const onSpotify = computed(() => source.kind === 'spotify');
const spotifyName = computed(() => spotify.nowPlaying?.deviceName || 'Spotify');
const musicdName = computed(() =>
  devices.isLocalActive ? devices.localLabel : (devices.active?.name ?? 'Unknown player'),
);
const activeName = computed(() => (onSpotify.value ? spotifyName.value : musicdName.value));
// The bar button shows the icon of the device that plays: Spotify's, this computer or a player.
const buttonIcon = computed(() => {
  if (onSpotify.value) return spotifyDeviceIcon(spotifyRows.value.find((d) => d.active)?.type);
  if (devices.isLocalActive) return Laptop;
  return devices.active ? deviceIcon(devices.active) : MonitorSpeaker;
});
const musicdChosen = (id: string) => !onSpotify.value && id === devices.activeId;
const musicdTarget = (id: string) => onSpotify.value && id === devices.activeId;
const NOTE = 'musicd plays here';
function musicdNote(d: Device) {
  const target = musicdTarget(d.id);
  let text: string;
  if (!d.online) text = target ? `Offline · ${NOTE}` : 'Offline';
  else if (playingOn(d.id)) text = target ? `Playing · ${NOTE}` : 'Playing';
  else text = target ? NOTE : (d.model ?? d.driver);
  return d.endpoints ? `${text} · ${driverLabel(d.driver)}` : text;
}

function onDoc(e: MouseEvent) {
  if (root.value && !root.value.contains(e.target as Node)) close();
}
// While the menu is open, Spotify is watched as by its page, so the devices are fetched at once
// rather than on the player bar's slow schedule.
let unwatch: (() => void) | undefined;
// The outside-click listener is added after the click that opened the menu has passed.
let listen: ReturnType<typeof setTimeout> | undefined;
function toggle() {
  if (open.value) return close();
  open.value = true;
  unwatch = spotify.watch('page');
  listen = setTimeout(() => document.addEventListener('click', onDoc));
}
function close() {
  open.value = false;
  unwatch?.();
  unwatch = undefined;
  clearTimeout(listen);
  document.removeEventListener('click', onDoc);
}
onBeforeUnmount(close);

function pick(id: string) {
  devices.select(id);
  source.select('musicd');
  close();
}
function move(id: string) {
  close();
  void pb.transferTo(id);
}
function playingOn(id: string) {
  return player.sessions[id]?.state === 'playing';
}

// The Spotify account's Connect devices, in the desktop app with an account connected.
const showSpotify = computed(() => !!spotify.account?.connected);
/**
 * The device rows. With the bar's switch gone, a row is the only way to hand the bar back to
 * Spotify, so the device Spotify plays on always has one: the list is fetched less often than
 * the playback, and may still be loading or not show it yet.
 */
const spotifyRows = computed<SpotifyDevice[]>(() => {
  const list = spotify.devices;
  const np = spotify.nowPlaying;
  if (!np?.track || list.some((d) => d.active)) return list;
  const here: SpotifyDevice = {
    id: '',
    name: np.deviceName || 'Spotify',
    type: '',
    active: true,
    volume: np.volume,
    restricted: np.restricted,
    soloist: np.source === 'soloist',
  };
  return [here, ...list];
});
// The active device is the one Spotify plays on, or paused on: it stays active, and keeps a
// WiiM on its Spotify input, until another device takes the playback.
function spotifyNote(d: SpotifyDevice) {
  const kind = [d.type, d.soloist && 'Soloist'].filter(Boolean).join(' · ');
  const state = d.active && (spotify.nowPlaying?.playing ? 'Playing' : 'Paused');
  const notes = [state, d.restricted ? "Can't be controlled from here" : kind];
  return notes.filter(Boolean).join(' · ');
}
// The device Spotify plays on only takes the bar, as picking musicd's selected player does; even
// a restricted one, whose playback the bar can still show. Another one takes the playback, which
// keeps playing or paused as it was: picking an output never starts anything, for musicd or
// Spotify. Spotify's own "keep the state" pauses a moved playback, so play is sent as it was.
// When Spotify plays, musicd pauses once the transfer went through.
async function pickSpotify(d: SpotifyDevice) {
  close();
  if (d.active) return source.select('spotify');
  const playing = !!spotify.nowPlaying?.playing;
  try {
    await spotify.transfer(d.id, playing);
  } catch (e) {
    toasts.push(e instanceof Error ? e.message : String(e), 'error');
    return;
  }
  if (playing && source.musicdPlaying) void pb.pause();
  source.select('spotify');
}
function spotifyLabel(d: SpotifyDevice) {
  return d.active ? `Show Spotify on ${d.name} in the player bar` : `Move Spotify to ${d.name}`;
}
</script>

<template>
  <div ref="root" class="relative">
    <button
      type="button"
      class="flex max-w-56 items-center gap-2 rounded-full border border-zinc-300 px-3 py-1.5 text-sm hover:bg-zinc-500/10 dark:border-zinc-700"
      aria-haspopup="listbox"
      :aria-expanded="open"
      :aria-label="`Output device: ${activeName}`"
      @click.stop="toggle"
    >
      <component :is="buttonIcon" class="h-4 w-4 shrink-0" aria-hidden="true" />
      <span class="truncate">{{ activeName }}</span>
      <span v-if="onSpotify" class="shrink-0 text-xs text-zinc-500">Spotify</span>
      <span
        v-else-if="!devices.isBrowserActive && devices.active && !devices.active.online"
        class="text-xs text-zinc-500"
        >(offline)</span
      >
    </button>
    <div
      v-if="open"
      class="absolute right-0 z-40 mt-2 w-72 overflow-hidden rounded-xl border border-zinc-200 bg-white shadow-2xl dark:border-zinc-700 dark:bg-zinc-900"
      role="listbox"
      aria-label="Output devices"
    >
      <p v-if="showSpotify" class="section-label">musicd</p>
      <div class="flex">
        <button
          role="option"
          :aria-selected="musicdChosen(devices.localId)"
          class="device-row"
          @click="pick(devices.localId)"
        >
          <Laptop class="h-5 w-5" aria-hidden="true" />
          <span class="min-w-0 flex-1 text-left">
            <span class="block truncate">{{ devices.localLabel }}</span>
            <span
              v-if="musicdTarget(devices.localId)"
              class="block truncate text-xs text-zinc-500"
              >{{ NOTE }}</span
            >
          </span>
          <Check
            v-if="musicdChosen(devices.localId)"
            class="h-4 w-4 text-accent"
            aria-hidden="true"
          />
        </button>
        <button
          v-if="player.transferSource(devices.localId)"
          class="move-btn"
          :title="`Move playback from ${devices.nameOf(player.transferSource(devices.localId))}`"
          :aria-label="`Move playback from ${devices.nameOf(player.transferSource(devices.localId))} to ${devices.nameOf(devices.localId)}`"
          @click="move(devices.localId)"
        >
          <ArrowLeftRight class="h-4 w-4" aria-hidden="true" />
        </button>
      </div>
      <div v-for="d in devices.pickable" :key="d.id" class="flex">
        <button
          role="option"
          :aria-selected="musicdChosen(d.id)"
          class="device-row"
          :class="{ 'opacity-50': !d.online }"
          @click="pick(d.id)"
        >
          <component :is="deviceIcon(d)" class="h-5 w-5" aria-hidden="true" />
          <span class="min-w-0 flex-1 text-left">
            <span class="block truncate">{{ d.name }}</span>
            <span class="block truncate text-xs text-zinc-500">
              {{ musicdNote(d) }}
            </span>
          </span>
          <Check v-if="musicdChosen(d.id)" class="h-4 w-4 text-accent" aria-hidden="true" />
        </button>
        <button
          v-if="d.online && player.transferSource(d.id)"
          class="move-btn"
          :title="`Move playback from ${devices.nameOf(player.transferSource(d.id))}`"
          :aria-label="`Move playback from ${devices.nameOf(player.transferSource(d.id))} to ${d.name}`"
          @click="move(d.id)"
        >
          <ArrowLeftRight class="h-4 w-4" aria-hidden="true" />
        </button>
      </div>
      <p v-if="devices.pickable.length === 0" class="px-4 py-3 text-xs text-zinc-500">
        No network players found yet.
      </p>
      <div
        v-if="showSpotify"
        role="group"
        aria-labelledby="device-picker-spotify"
        class="border-t border-zinc-200 dark:border-zinc-800"
      >
        <p id="device-picker-spotify" class="section-label">Spotify</p>
        <button
          v-for="d in spotifyRows"
          :key="d.id"
          role="option"
          :aria-selected="onSpotify && d.active"
          :aria-label="spotifyLabel(d)"
          class="device-row disabled:cursor-default disabled:opacity-50 disabled:hover:bg-transparent"
          :disabled="d.restricted && !d.active"
          :data-spotify-device="d.id"
          @click="pickSpotify(d)"
        >
          <component :is="spotifyDeviceIcon(d.type)" class="h-5 w-5 shrink-0" aria-hidden="true" />
          <span class="min-w-0 flex-1 text-left">
            <span class="block truncate">{{ d.name }}</span>
            <span class="block truncate text-xs text-zinc-500">{{ spotifyNote(d) }}</span>
          </span>
          <Check v-if="onSpotify && d.active" class="h-4 w-4 text-accent" aria-hidden="true" />
        </button>
        <div
          v-if="spotify.devicesLoading"
          class="flex justify-center py-3"
          role="status"
          aria-label="Loading Spotify devices"
        >
          <div
            class="h-4 w-4 animate-spin rounded-full border-2 border-zinc-400 border-t-transparent"
          />
        </div>
        <p v-else-if="spotifyRows.length === 0" class="px-4 pb-3 text-xs text-zinc-500">
          No Spotify Connect devices. Open Spotify on a device, or wake the speaker.
        </p>
      </div>
      <button
        class="device-row border-t border-zinc-200 text-xs dark:border-zinc-800"
        @click="api.discover()"
      >
        <RefreshCw class="h-4 w-4" aria-hidden="true" /> Search for players
      </button>
    </div>
  </div>
</template>

<style scoped>
@reference '../../styles/main.css';
.device-row {
  @apply flex w-full items-center gap-3 px-4 py-2.5 text-sm hover:bg-zinc-100 dark:hover:bg-zinc-800;
}
.section-label {
  @apply px-4 pt-2.5 pb-1 text-xs font-medium text-zinc-500;
}
.move-btn {
  @apply flex shrink-0 items-center px-4 text-zinc-500 hover:bg-zinc-100 hover:text-accent dark:hover:bg-zinc-800;
}
</style>
