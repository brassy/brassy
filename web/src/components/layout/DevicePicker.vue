<script setup lang="ts">
import { ArrowLeftRight, Check, Laptop, MonitorSpeaker, RefreshCw } from '@lucide/vue';
import { computed, onBeforeUnmount, ref } from 'vue';
import { api } from '@/api/client';
import type { Device, SpotifyDevice } from '@/api/types';
import {
  deviceIcon,
  spotifyDeviceIcon,
  spotifyDeviceName,
  spotifyDeviceTitle,
} from '@/lib/deviceIcon';
import { usePlayback } from '@/composables/usePlayback';
import { useSpotifyOutputs } from '@/composables/useSpotifyOutputs';
import { driverLabel } from '@/lib/format';
import { useDevicesStore } from '@/stores/devices';
import { useSourceStore } from '@/stores/nowPlayingSource';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';

const devices = useDevicesStore();
const player = usePlayerStore();
const spotify = useSpotifyStore();
const source = useSourceStore();
const pb = usePlayback();
const open = ref(false);
const root = ref<HTMLElement>();

// One choice for what the player bar controls: a Brassy player, or the Spotify device that
// plays. The menu marks only that one; Brassy's selected player carries a note instead while the
// bar shows Spotify.
const onSpotify = computed(() => source.kind === 'spotify');
const spotifyRawName = computed(() => spotify.nowPlaying?.deviceName || 'Spotify');
const spotifyName = computed(() =>
  spotifyDeviceName(spotifyRawName.value, spotify.nowPlaying?.deviceType),
);
const brassyName = computed(() =>
  devices.isLocalActive ? devices.localLabel : (devices.active?.name ?? 'Unknown player'),
);
const activeName = computed(() => (onSpotify.value ? spotifyName.value : brassyName.value));
// The bar button shows the icon of the device that plays: Spotify's, this computer or a player.
const buttonIcon = computed(() => {
  if (onSpotify.value) return spotifyDeviceIcon(spotifyRows.value.find((d) => d.active)?.type);
  if (devices.isLocalActive) return Laptop;
  return devices.active ? deviceIcon(devices.active) : MonitorSpeaker;
});
const brassyChosen = (id: string) => !onSpotify.value && id === devices.activeId;
const brassyTarget = (id: string) => onSpotify.value && id === devices.activeId;
const NOTE = 'Brassy plays here';
function brassyNote(d: Device) {
  const target = brassyTarget(d.id);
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
  source.select('brassy');
  close();
}
function move(id: string) {
  close();
  void pb.transferTo(id);
}
function playingOn(id: string) {
  return player.sessions[id]?.state === 'playing';
}

const outputs = useSpotifyOutputs();
const showSpotify = outputs.show;
const spotifyRows = outputs.rows;
function pickSpotify(d: SpotifyDevice) {
  close();
  void outputs.pick(d);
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
      <span class="truncate" :title="onSpotify ? spotifyDeviceTitle(spotifyRawName) : undefined">{{
        activeName
      }}</span>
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
      <p v-if="showSpotify" class="section-label">Brassy</p>
      <div class="flex">
        <button
          role="option"
          :aria-selected="brassyChosen(devices.localId)"
          class="device-row"
          @click="pick(devices.localId)"
        >
          <Laptop class="h-5 w-5" aria-hidden="true" />
          <span class="min-w-0 flex-1 text-left">
            <span class="block truncate">{{ devices.localLabel }}</span>
            <span
              v-if="brassyTarget(devices.localId)"
              class="block truncate text-xs text-zinc-500"
              >{{ NOTE }}</span
            >
          </span>
          <Check
            v-if="brassyChosen(devices.localId)"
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
          :aria-selected="brassyChosen(d.id)"
          class="device-row"
          :class="{ 'opacity-50': !d.online }"
          @click="pick(d.id)"
        >
          <component :is="deviceIcon(d)" class="h-5 w-5" aria-hidden="true" />
          <span class="min-w-0 flex-1 text-left">
            <span class="block truncate">{{ d.name }}</span>
            <span class="block truncate text-xs text-zinc-500">
              {{ brassyNote(d) }}
            </span>
          </span>
          <Check v-if="brassyChosen(d.id)" class="h-4 w-4 text-accent" aria-hidden="true" />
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
          :aria-selected="outputs.selected(d)"
          :aria-label="outputs.label(d)"
          class="device-row disabled:cursor-default disabled:opacity-50 disabled:hover:bg-transparent"
          :disabled="!outputs.pickable(d)"
          :data-spotify-device="d.id"
          @click="pickSpotify(d)"
        >
          <component :is="spotifyDeviceIcon(d.type)" class="h-5 w-5 shrink-0" aria-hidden="true" />
          <span class="min-w-0 flex-1 text-left">
            <span class="block truncate"
              ><span :title="outputs.nameTitle(d)">{{ outputs.shownName(d) }}</span></span
            >
            <span class="block truncate text-xs text-zinc-500">{{ outputs.note(d) }}</span>
          </span>
          <Check v-if="outputs.selected(d)" class="h-4 w-4 text-accent" aria-hidden="true" />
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
  @apply flex w-full min-w-0 items-center gap-3 px-4 py-2.5 text-sm hover:bg-zinc-100 dark:hover:bg-zinc-800;
}
.section-label {
  @apply px-4 pt-2.5 pb-1 text-xs font-medium text-zinc-500;
}
.move-btn {
  @apply flex shrink-0 items-center px-4 text-zinc-500 hover:bg-zinc-100 hover:text-accent dark:hover:bg-zinc-800;
}
</style>
