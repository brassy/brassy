<script setup lang="ts">
import { ArrowLeftRight, Laptop, Pencil, RefreshCw } from '@lucide/vue';
import { computed, ref } from 'vue';
import { api } from '@/api/client';
import type { Device } from '@/api/types';
import { usePlayback } from '@/composables/usePlayback';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';
import { useToastsStore } from '@/stores/toasts';
import { deviceIcon } from '@/lib/deviceIcon';
import { driverLabel } from '@/lib/format';

const devices = useDevicesStore();
const player = usePlayerStore();
const toasts = useToastsStore();
const pb = usePlayback();
const editing = ref<string | null>(null);
const newName = ref('');

async function discover() {
  await api.discover();
  toasts.push('Searching for players…');
}
function startEdit(d: Device) {
  editing.value = d.id;
  newName.value = d.name;
}
async function saveName(d: Device) {
  editing.value = null;
  if (newName.value.trim() === d.name) return;
  try {
    devices.upsert(await api.updateDevice(d.id, { name: newName.value.trim() }));
  } catch (e) {
    toasts.push(String(e), 'error');
  }
}
/** Twins listed Squeezelite first, as the default. */
function endpointsOf(d: Device) {
  return [...(d.endpoints ?? [])].sort(
    (a, b) => Number(b.driver === 'slimproto') - Number(a.driver === 'slimproto'),
  );
}
const driverHint: Record<string, string> = {
  slimproto: 'musicd starts each next track itself, for gapless playback',
  upnp: 'The player fetches the next track by itself over UPnP',
};

/**
 * Switches a player with a twin to the other driver. A queue in progress moves along,
 * and the twin becomes the selected player if this one was.
 */
async function useDriver(d: Device, driver: string) {
  const target = d.endpoints?.find((e) => e.driver === driver);
  if (!target || target.id === d.id) return;
  const session = player.sessions[d.id];
  const moving =
    target.online && !!session && (session.state === 'playing' || session.state === 'paused');
  const wasActive = devices.activeId === d.id;
  try {
    devices.upsert(await api.updateDevice(d.id, { preferredDriver: driver }));
    if (moving) await api.transfer(d.id, target.id);
    if (wasActive) devices.select(target.id);
  } catch (e) {
    toasts.push(String(e), 'error');
  }
}
/** The browser plays through HTML5 audio; the desktop app's player is a Squeezelite one. */
const localDetail = computed(() => {
  if (devices.localId === devices.browserId) return 'HTML5 audio';
  const d = devices.local;
  if (!d) return 'Connecting';
  if (!d.online) return 'Offline';
  return d.model ?? driverLabel(d.driver);
});
function stateOf(id: string) {
  const s = player.sessions[id];
  if (!s) return '';
  if (s.detached) {
    return s.external
      ? `Another app is playing: ${s.external.track.title}`
      : 'In use by another app';
  }
  return s.state === 'playing' ? `Playing: ${s.track?.title ?? ''}` : s.state;
}
</script>

<template>
  <div class="p-4 md:p-8">
    <header class="mb-6 flex items-end gap-3">
      <h1 class="mr-auto text-2xl font-semibold tracking-tight">Devices</h1>
      <button
        type="button"
        class="inline-flex items-center gap-2 rounded-full border border-zinc-300 px-4 py-1.5 text-sm hover:bg-zinc-500/10 dark:border-zinc-700"
        @click="discover"
      >
        <RefreshCw class="h-4 w-4" aria-hidden="true" /> Search
      </button>
    </header>
    <ul class="space-y-2">
      <li class="device-card" :class="{ 'ring-2 ring-accent': devices.isLocalActive }">
        <Laptop class="h-6 w-6 shrink-0" aria-hidden="true" />
        <div class="min-w-0 flex-1">
          <p class="font-medium">{{ devices.localLabel }}</p>
          <p class="text-xs text-zinc-500">{{ localDetail }} · {{ stateOf(devices.localId) }}</p>
        </div>
        <button v-if="!devices.isLocalActive" class="btn" @click="devices.select(devices.localId)">
          Use
        </button>
        <button
          v-if="player.transferSource(devices.localId)"
          class="btn"
          :title="`Move playback from ${devices.nameOf(player.transferSource(devices.localId))}`"
          @click="pb.transferTo(devices.localId)"
        >
          <ArrowLeftRight class="h-4 w-4" aria-hidden="true" /> Move playback here
        </button>
      </li>
      <li
        v-for="d in devices.pickable"
        :key="d.id"
        class="device-card"
        :class="{ 'ring-2 ring-accent': d.id === devices.activeId, 'opacity-60': !d.online }"
      >
        <component :is="deviceIcon(d)" class="h-6 w-6 shrink-0" aria-hidden="true" />
        <div class="min-w-0 flex-1">
          <form v-if="editing === d.id" @submit.prevent="saveName(d)">
            <input
              v-model="newName"
              class="rounded border border-zinc-300 bg-transparent px-2 py-1 text-sm dark:border-zinc-700"
              aria-label="Device name"
              autofocus
              @blur="saveName(d)"
            />
          </form>
          <p v-else class="flex items-center gap-2 font-medium">
            {{ d.name }}
            <button
              class="text-zinc-400 hover:text-zinc-600"
              :aria-label="`Rename ${d.name}`"
              @click="startEdit(d)"
            >
              <Pencil class="h-3.5 w-3.5" aria-hidden="true" />
            </button>
          </p>
          <p class="truncate text-xs text-zinc-500">
            {{ [d.manufacturer, d.model].filter(Boolean).join(' ') || d.driver }} ·
            {{ driverLabel(d.driver) }}
            <template v-if="d.address"> · {{ d.address }}</template>
            · {{ d.online ? 'online' : 'offline' }}
            <template v-if="d.capabilities.gapless"> · gapless</template>
          </p>
          <p v-if="stateOf(d.id)" class="truncate text-xs text-zinc-500">{{ stateOf(d.id) }}</p>
          <div
            v-if="d.endpoints && d.endpoints.length > 1"
            class="mt-2 inline-flex items-center gap-2 text-xs"
            role="group"
            :aria-label="`Protocol for ${d.name}`"
          >
            <span class="text-zinc-500">Protocol</span>
            <span
              class="inline-flex rounded-full border border-zinc-300 p-0.5 dark:border-zinc-700"
            >
              <button
                v-for="e in endpointsOf(d)"
                :key="e.id"
                type="button"
                class="rounded-full px-2.5 py-0.5 disabled:opacity-40"
                :class="e.id === d.id ? 'bg-zinc-500/20 font-medium' : 'hover:bg-zinc-500/10'"
                :aria-pressed="e.id === d.id"
                :disabled="!e.online && e.id !== d.id"
                :title="e.online ? driverHint[e.driver] : `${driverLabel(e.driver)} is offline`"
                @click="useDriver(d, e.driver)"
              >
                {{ driverLabel(e.driver) }}
              </button>
            </span>
          </div>
        </div>
        <button v-if="d.id !== devices.activeId" class="btn" @click="devices.select(d.id)">
          Use
        </button>
        <button
          v-if="d.online && player.transferSource(d.id)"
          class="btn"
          :title="`Move playback from ${devices.nameOf(player.transferSource(d.id))}`"
          @click="pb.transferTo(d.id)"
        >
          <ArrowLeftRight class="h-4 w-4" aria-hidden="true" /> Move playback here
        </button>
      </li>
    </ul>
    <p v-if="devices.pickable.length === 0" class="mt-6 text-sm text-zinc-500">
      No network players found. Players must be on the same network; check that multicast (SSDP, UDP
      port 1900) is not blocked.
    </p>
  </div>
</template>

<style scoped>
@reference '../styles/main.css';
.device-card {
  @apply flex items-center gap-4 rounded-xl bg-zinc-500/5 p-4;
}
.btn {
  @apply inline-flex items-center gap-1.5 rounded-full border border-zinc-300 px-3 py-1 text-sm hover:bg-zinc-500/10 dark:border-zinc-700;
}
</style>
