import { ref } from 'vue';

/** Whether the event stream to musicd is up. */
export const connected = ref(false);
/** When the event stream last (re)connected, in ms since the epoch; 0 before the first time. */
export const connectedAt = ref(0);
/** When the event stream last dropped, in ms since the epoch; 0 if it never did. */
export const disconnectedAt = ref(0);
