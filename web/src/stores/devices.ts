import { defineStore } from 'pinia';
import { computed, ref, watch } from 'vue';
import type { Device } from '@/api/types';
import { desktopPlayerId } from '@/lib/desktop';
import { clientId, load, save } from '@/lib/storage';

export const useDevicesStore = defineStore('devices', () => {
  const devices = ref<Device[]>([]);
  const browserId = `browser:${clientId()}`;
  // In the desktop app, its own Squeezelite player stands in for the browser's player. It
  // may be missing from the device list until it has connected to musicd.
  const desktopId = desktopPlayerId();
  const localId = desktopId ?? browserId;
  const localLabel = desktopId ? 'This computer' : 'This browser';
  const activeId = ref(load('musicd.activeDevice') ?? localId);
  watch(activeId, (id) => save('musicd.activeDevice', id));

  const active = computed(() => devices.value.find((d) => d.id === activeId.value));
  const local = computed(() => devices.value.find((d) => d.id === localId));
  const isLocalActive = computed(() => activeId.value === localId);
  /** The browser's <audio> player is selected: it is online whenever the event stream is. */
  const isBrowserActive = computed(() => activeId.value === browserId);

  /**
   * Devices shown in the picker after the local player: online players first, then offline
   * ones. A player reachable through two drivers (a WiiM's UPnP and Squeezelite) shows once.
   */
  const pickable = computed(() => {
    const others = devices.value.filter(
      (d) => d.id !== localId && !d.id.startsWith('browser:') && !d.hidden,
    );
    return others.sort(
      (a, b) => Number(b.online) - Number(a.online) || a.name.localeCompare(b.name),
    );
  });

  // The selected player's twin takes over when it becomes the one in use (the
  // preferred driver changed, or one of them went offline).
  watch(
    () => active.value?.hidden && active.value.settings.twin,
    (twin) => {
      if (twin && devices.value.some((d) => d.id === twin && !d.hidden)) activeId.value = twin;
    },
  );

  function setAll(list: Device[]) {
    devices.value = list;
  }

  function upsert(d: Device) {
    const i = devices.value.findIndex((x) => x.id === d.id);
    if (i >= 0) devices.value[i] = d;
    else devices.value.push(d);
  }

  function select(id: string) {
    activeId.value = id;
  }

  /** A player's name for use in a sentence ("Move playback from …"). */
  function nameOf(id: string | null) {
    if (!id) return '';
    if (id === localId) return localLabel.toLowerCase();
    if (id.startsWith('browser:')) return 'another browser';
    return devices.value.find((d) => d.id === id)?.name ?? id;
  }

  return {
    devices,
    activeId,
    active,
    browserId,
    localId,
    localLabel,
    local,
    isLocalActive,
    isBrowserActive,
    pickable,
    setAll,
    upsert,
    select,
    nameOf,
  };
});
