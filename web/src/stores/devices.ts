import { defineStore } from 'pinia';
import { computed, ref, watch } from 'vue';
import type { Device } from '@/api/types';
import { clientId, load, save } from '@/lib/storage';

export const useDevicesStore = defineStore('devices', () => {
  const devices = ref<Device[]>([]);
  const browserId = `browser:${clientId()}`;
  const activeId = ref(load('musicd.activeDevice') ?? browserId);
  watch(activeId, (id) => save('musicd.activeDevice', id));

  const active = computed(() => devices.value.find((d) => d.id === activeId.value));
  const isBrowserActive = computed(() => activeId.value === browserId);

  /**
   * Devices shown in the picker: this browser first, then other online players, then offline
   * ones. A player reachable through two drivers (a WiiM's UPnP and Squeezelite) shows once.
   */
  const pickable = computed(() => {
    const others = devices.value.filter(
      (d) => d.id !== browserId && !d.id.startsWith('browser:') && !d.hidden,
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
    if (id === browserId) return 'this browser';
    if (id.startsWith('browser:')) return 'another browser';
    return devices.value.find((d) => d.id === id)?.name ?? id;
  }

  return {
    devices,
    activeId,
    active,
    browserId,
    isBrowserActive,
    pickable,
    setAll,
    upsert,
    select,
    nameOf,
  };
});
