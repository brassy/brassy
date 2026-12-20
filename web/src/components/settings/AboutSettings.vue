<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { api } from '@/api/client';
import { desktopVersion } from '@/lib/desktop';

// The server's and the desktop app's versions and where the server runs; admins only.
const system = useQuery({ queryKey: ['system'], queryFn: api.system });
const appVersion = desktopVersion();
</script>

<template>
  <section>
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
</template>
