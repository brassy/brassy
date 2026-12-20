<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { api } from '@/api/client';

// Which protocols the server runs, read-only: they are set in config.yaml.
const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
</script>

<template>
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
</template>
