import { defineStore } from 'pinia';
import { computed, ref } from 'vue';
import { api } from '@/api/client';
import type { AuthStatus } from '@/api/types';
import { accountItems as allAccountItems } from '@/components/layout/navItems';

/** Who is logged in, from GET /auth/status. With logins off, everyone may do everything. */
export const useAuthStore = defineStore('auth', () => {
  const status = ref<AuthStatus | null>(null);

  const enabled = computed(() => status.value?.enabled ?? false);
  const user = computed(() => status.value?.user ?? null);
  /** Whether the API may be used: logins are off, or someone is logged in. */
  const loggedIn = computed(() => !!status.value && (!enabled.value || !!user.value));
  const isAdmin = computed(() => !enabled.value || !!user.value?.admin);
  /** The account pages this user may open: none with logins off. */
  const accountItems = computed(() =>
    enabled.value ? allAccountItems.filter((i) => !i.admin || isAdmin.value) : [],
  );

  async function load() {
    status.value = await api.authStatus();
  }

  async function login(username: string, password: string) {
    await api.login(username, password);
    await load();
  }

  async function setup(code: string, username: string, password: string) {
    await api.setup(code, username, password);
    await load();
  }

  async function logout() {
    try {
      await api.logout();
    } finally {
      await load();
    }
  }

  return { status, enabled, user, loggedIn, isAdmin, accountItems, load, login, setup, logout };
});

export type AuthState = Pick<AuthStatus, 'enabled' | 'setup'> & { user?: { admin: boolean } };

/** Where a navigation should go instead, or null to let it through. */
export function authRedirect(
  status: AuthState,
  to: { name?: unknown; fullPath: string; meta: { admin?: boolean } },
): { name: string; query?: Record<string, string> } | null {
  const name = String(to.name ?? '');
  if (!status.enabled) {
    // Nothing to log in to, and no accounts to manage.
    return name === 'login' || name === 'setup' || name === 'account' || name === 'users'
      ? { name: 'home' }
      : null;
  }
  if (status.setup) return name === 'setup' ? null : { name: 'setup' };
  if (name === 'setup') return { name: status.user ? 'home' : 'login' };
  if (!status.user) {
    if (name === 'login') return null;
    return to.fullPath === '/'
      ? { name: 'login' }
      : { name: 'login', query: { redirect: to.fullPath } };
  }
  if (name === 'login') return { name: 'home' };
  if (to.meta.admin && !status.user.admin) return { name: 'home' };
  return null;
}

/** A redirect target from the login page's query, limited to paths inside the app. */
export function safeRedirect(v: unknown): string {
  return typeof v === 'string' && v.startsWith('/') && !v.startsWith('//') ? v : '/';
}
