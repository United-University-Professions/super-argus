// Client side of the uup-auth SSO redirect flow (GET /auth/config picks this
// mode). Modeled on life-insurance's ui-library/src/auth/SsoLoginPage.tsx and
// uup-finder/client/src/lib/auth.ts, trimmed to what Argus's single login
// page needs: no separate SessionGate, since bootstrap() in session.ts reads
// ?code=&state= itself before the app ever renders a route.

const SSO_TOKEN_KEY = 'argus-sso-token';
const SSO_STATE_KEY = 'argus-sso-state';
export const SSO_SYSTEM = 'argus';

export function getSsoToken(): string | null {
  try {
    return localStorage.getItem(SSO_TOKEN_KEY);
  } catch {
    return null;
  }
}

export function setSsoToken(token: string) {
  try {
    localStorage.setItem(SSO_TOKEN_KEY, token);
  } catch {
    /* ignore */
  }
}

export function clearSsoToken() {
  try {
    localStorage.removeItem(SSO_TOKEN_KEY);
  } catch {
    /* ignore */
  }
}

/** Where /login sends the browser back to after sign-in (survives the SPA's own router, since /login is a real route, not a redirect). */
function returnTo(): string {
  return `${window.location.origin}/login`;
}

/** Sends the browser to uup-auth's hosted sign-in for the argus system. */
export function redirectToSsoSignIn(ssoBaseUrl: string) {
  const state = crypto.randomUUID();
  try {
    sessionStorage.setItem(SSO_STATE_KEY, state);
  } catch {
    /* state check is skipped on return if storage is unavailable */
  }
  const params = new URLSearchParams({ return_to: returnTo(), state, system: SSO_SYSTEM });
  window.location.href = `${ssoBaseUrl}/auth/sso/login?${params.toString()}`;
}

/** The hosted page uup-auth shows a signed-in user this system refuses. */
export function ssoNoAccessUrl(ssoBaseUrl: string): string {
  const params = new URLSearchParams({ system: SSO_SYSTEM, return_to: returnTo() });
  return `${ssoBaseUrl}/auth/sso/no-access?${params.toString()}`;
}

// Read once: a state is good for a single return trip.
function takeExpectedState(): string | null {
  try {
    const state = sessionStorage.getItem(SSO_STATE_KEY);
    sessionStorage.removeItem(SSO_STATE_KEY);
    return state;
  } catch {
    return null;
  }
}

/**
 * Redeems a `?code=&state=` pair off the current URL against uup-auth's
 * /auth/sso/exchange, returning the session token on success. Returns null
 * (and leaves nothing stored) when there's no code, the state doesn't match,
 * or the exchange fails -- the caller falls back to showing the sign-in button.
 */
export async function redeemSsoCodeFromUrl(ssoBaseUrl: string): Promise<string | null> {
  const params = new URLSearchParams(window.location.search);
  const code = params.get('code');
  if (!code) return null;

  const expected = takeExpectedState();
  const state = params.get('state');
  // Drop the one-time code from the address bar whatever happens next.
  window.history.replaceState(null, '', window.location.pathname);
  if (expected === null || expected !== state) return null;

  try {
    const res = await fetch(`${ssoBaseUrl}/auth/sso/exchange`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ code }),
    });
    if (!res.ok) return null;
    const data = (await res.json().catch(() => ({}))) as { response?: string };
    return data.response ?? null;
  } catch {
    return null;
  }
}
