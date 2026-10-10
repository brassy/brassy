<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import ModalDialog from '@/components/common/ModalDialog.vue';
import TrackDetails from './TrackDetails.vue';

const props = defineProps<{ trackId: number; title: string }>();
const emit = defineEmits<{ close: [] }>();
const q = useQuery({
  queryKey: computed(() => ['track', props.trackId]),
  queryFn: () => api.track(props.trackId),
});
</script>

<template>
  <ModalDialog :title="title" @close="emit('close')">
    <LoadingSpinner v-if="q.isPending.value" />
    <p v-else-if="q.isError.value" class="text-sm text-zinc-500">
      The track is no longer in the library.
    </p>
    <TrackDetails v-else-if="q.data.value" :track="q.data.value" />
    <div class="mt-5 flex justify-end">
      <button
        type="button"
        class="rounded-full px-4 py-1.5 text-sm hover:bg-zinc-500/10"
        @click="emit('close')"
      >
        Close
      </button>
    </div>
  </ModalDialog>
</template>
