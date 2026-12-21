import { create } from 'zustand';

import { api, configureClient, ApiError, unwrap, type Me } from '@/api/client';
import { clearSsoToken, getSsoToken, redeemSsoCodeFromUrl, setSsoToken } from '@/auth/sso';

export type SessionStatus = 'loading' | 'signedOut' | 'signedIn';
export type AuthMode = 'env' | 'uup-auth';

interface SessionState {
  status: SessionStatus;
  /** Server origin. Empty means same-origin; only set in dev via VITE_ARGUS_URL. */
  origin: string;
  accessToken: string | null;
  user: Me | null;
  /** From GET /auth/config, learned during bootstrap. null only while loading. */
  authMode: AuthMode | null;
  /** uup-auth's base URL (e.g. https://auth.uupvault.org/prod); set only when authMode is 'uup-auth'. */
  ssoBaseUrl: string;
  bootstrap(): Promise<void>;
  signIn(email: string, password: string): Promise<void>;
  signOut(): Promise<void>;
}

/** Normalises user input like "10.0.0.5:8080" into "http://10.0.0.5:8080". */
export function normalizeServerUrl(input: string): string {
  let s = input.trim().replace(/\/+$/, '');
  if (!s) return '';
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(s)) s = `http://${s}`;
  return s;
}

const devOrigin = (import.meta.env.VITE_ARGUS_URL ?? '').replace(/\/+$/, '');

let refreshInFlight: Promise<string | null> | null = null;

export const useSession = create<SessionState>((set) => ({
  status: 'loading',
  origin: devOrigin,
  accessToken: null,
  user: null,
  authMode: null,
  ssoBaseUrl: '',

  async bootstrap() {
    let authMode: AuthMode = 'env';
    let ssoBaseUrl = '';
    try {
      const cfg = unwrap(await api.GET('/auth/config'));
      if (cfg.provider === 'uup-auth') {
        authMode = 'uup-auth';
        ssoBaseUrl = cfg.sso_base_url ?? '';
      }
    } catch {
      /* unreachable server: fall back to the env/local-login assumption */
    }
    set({ authMode, ssoBaseUrl });

    if (authMode === 'uup-auth') {
      const exchanged = await redeemSsoCodeFromUrl(ssoBaseUrl);
      if (exchanged) setSsoToken(exchanged);
      const token = getSsoToken();
      if (!token) {
        set({ status: 'signedOut' });
        return;
      }
      set({ accessToken: token });
      try {
        const user = unwrap(await api.GET('/me'));
        set({ user, status: 'signedIn' });
      } catch {
        clearSsoToken();
        set({ status: 'signedOut', accessToken: null });
      }
      return;
    }

    const token = await refreshAccessToken();
    if (!token) {
      set({ status: 'signedOut' });
      return;
    }
    try {
      const user = unwrap(await api.GET('/me'));
      set({ user, status: 'signedIn' });
    } catch {
      set({ status: 'signedOut', accessToken: null });
    }
  },

  async signIn(email, password) {
    let res;
    try {
      res = await api.POST('/auth/login', { body: { email, password } });
    } catch {
      throw new ApiError('Could not reach the server. Check your network.');
    }
    const tokens = unwrap(res);
    set({ accessToken: tokens.access_token });
    const user = unwrap(await api.GET('/me'));
    set({ user, status: 'signedIn' });
  },

  async signOut() {
    try {
      await api.POST('/auth/logout'); // clears the HttpOnly refresh-token cookie, a no-op under uup-auth
    } catch {
      /* offline: still sign out locally */
    }
    clearSsoToken();
    set({ accessToken: null, user: null, status: 'signedOut' });
  },
}));

/**
 * Exchanges the refresh-token cookie for a new access token. Single-flight.
 * Under uup-auth there's no refresh token to exchange (Refresh is unsupported
 * server-side) -- a 401 there just signs the browser out, back to the SSO button.
 */
export function refreshAccessToken(): Promise<string | null> {
  if (useSession.getState().authMode === 'uup-auth') {
    useSession.setState({ status: 'signedOut', accessToken: null });
    return Promise.resolve(null);
  }
  refreshInFlight ??= (async () => {
    try {
      const res = await api.POST('/auth/refresh');
      if (res.error !== undefined || !res.data) return null;
      useSession.setState({ accessToken: res.data.access_token });
      return res.data.access_token;
    } catch {
      return null;
    } finally {
      refreshInFlight = null;
    }
  })();
  return refreshInFlight;
}

configureClient({
  getOrigin: () => useSession.getState().origin,
  getAccessToken: () => useSession.getState().accessToken,
  async refresh() {
    const token = await refreshAccessToken();
    if (!token) useSession.setState({ status: 'signedOut', accessToken: null, user: null });
    return token;
  },
});
