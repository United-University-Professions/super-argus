import { redeemSsoCodeFromUrl, ssoNoAccessUrl } from '@/auth/sso';

const BASE = 'https://auth.example.com/prod';

function setUrl(search: string) {
  window.history.replaceState(null, '', `/login${search}`);
}

beforeEach(() => {
  sessionStorage.clear();
  setUrl('');
  vi.unstubAllGlobals();
});

describe('ssoNoAccessUrl', () => {
  it('points at the hosted no-access page for the argus system', () => {
    const url = new URL(ssoNoAccessUrl(BASE));
    expect(url.origin + url.pathname).toBe(`${BASE}/auth/sso/no-access`);
    expect(url.searchParams.get('system')).toBe('argus');
    expect(url.searchParams.get('return_to')).toBe(`${window.location.origin}/login`);
  });
});

describe('redeemSsoCodeFromUrl', () => {
  it('returns null when there is no code on the URL', async () => {
    expect(await redeemSsoCodeFromUrl(BASE)).toBeNull();
  });

  it('returns null and drops the query string when the state does not match', async () => {
    sessionStorage.setItem('argus-sso-state', 'expected');
    setUrl('?code=abc&state=wrong');
    const fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);

    expect(await redeemSsoCodeFromUrl(BASE)).toBeNull();
    expect(fetchMock).not.toHaveBeenCalled();
    expect(window.location.search).toBe('');
    expect(sessionStorage.getItem('argus-sso-state')).toBeNull();
  });

  it('exchanges a matching code for a session token', async () => {
    sessionStorage.setItem('argus-sso-state', 'xyz');
    setUrl('?code=abc&state=xyz');
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({ response: 'session-token' }),
    });
    vi.stubGlobal('fetch', fetchMock);

    expect(await redeemSsoCodeFromUrl(BASE)).toBe('session-token');
    expect(fetchMock).toHaveBeenCalledWith(
      `${BASE}/auth/sso/exchange`,
      expect.objectContaining({ method: 'POST', body: JSON.stringify({ code: 'abc' }) }),
    );
  });

  it('returns null when the exchange fails', async () => {
    sessionStorage.setItem('argus-sso-state', 'xyz');
    setUrl('?code=abc&state=xyz');
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, json: async () => ({}) }));

    expect(await redeemSsoCodeFromUrl(BASE)).toBeNull();
  });
});
