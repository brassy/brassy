import { describe, expect, it } from 'vite-plus/test';
import { authRedirect, safeRedirect } from './auth';

const to = (name: string, fullPath = `/${name}`, meta: { admin?: boolean } = {}) => ({
  name,
  fullPath,
  meta,
});

describe('authRedirect', () => {
  it('lets everything through with logins off, except the account pages', () => {
    const off = { enabled: false, setup: false };
    expect(authRedirect(off, to('albums'))).toBeNull();
    expect(authRedirect(off, to('users', '/users', { admin: true }))).toEqual({ name: 'home' });
    expect(authRedirect(off, to('login'))).toEqual({ name: 'home' });
  });

  it('sends everyone to setup until an account exists', () => {
    const setup = { enabled: true, setup: true };
    expect(authRedirect(setup, to('albums'))).toEqual({ name: 'setup' });
    expect(authRedirect(setup, to('setup'))).toBeNull();
  });

  it('sends a logged-out user to login and back', () => {
    const out = { enabled: true, setup: false };
    expect(authRedirect(out, to('album', '/albums/3?x=1'))).toEqual({
      name: 'login',
      query: { redirect: '/albums/3?x=1' },
    });
    expect(authRedirect(out, to('home', '/'))).toEqual({ name: 'login' });
    expect(authRedirect(out, to('login'))).toBeNull();
    expect(authRedirect(out, to('setup'))).toEqual({ name: 'login' });
  });

  it('keeps plain users off admin pages', () => {
    const user = { enabled: true, setup: false, user: { admin: false } };
    expect(authRedirect(user, to('users', '/users', { admin: true }))).toEqual({ name: 'home' });
    expect(authRedirect(user, to('account'))).toBeNull();
    expect(authRedirect(user, to('login'))).toEqual({ name: 'home' });
    const admin = { enabled: true, setup: false, user: { admin: true } };
    expect(authRedirect(admin, to('users', '/users', { admin: true }))).toBeNull();
  });
});

describe('safeRedirect', () => {
  it('only returns paths inside the app', () => {
    expect(safeRedirect('/albums/3')).toBe('/albums/3');
    expect(safeRedirect('//evil.example/x')).toBe('/');
    expect(safeRedirect('https://evil.example/')).toBe('/');
    expect(safeRedirect(['/a'])).toBe('/');
    expect(safeRedirect(undefined)).toBe('/');
  });
});
