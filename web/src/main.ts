import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { createPinia } from 'pinia';
import { createApp } from 'vue';
import App from './App.vue';
import { startEventsSocket } from './composables/useEventsSocket';
import { applyTheme } from './lib/theme';
import { router } from './router';
import './styles/main.css';

applyTheme();
const queryClient = new QueryClient({
  defaultOptions: { queries: { staleTime: 60_000, refetchOnWindowFocus: false, retry: 1 } },
});
const app = createApp(App).use(createPinia()).use(router).use(VueQueryPlugin, { queryClient });
startEventsSocket(queryClient);
app.mount('#app');
