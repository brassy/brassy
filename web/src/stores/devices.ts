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

  /** Devices shown in the picker: this browser first, then other online players, then offline ones. */
  const pickable = computed(() => {
    const others = devices.value.filter((d) => d.id !== browserId && !d.id.startsWith('browser:'));
    return others.sort(
      (a, b) => Number(b.online) - Number(a.online) || a.name.localeCompare(b.name),
    );
  });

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
  };
});
