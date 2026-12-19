/**
 * /api/integration-links/callback: where the outside system sends the person after sign-in.
 *
 * GET ?code=&state=  completes the link with the person's session, then redirects
 *     to Connected accounts with `linked=<integration>` or `link_error=<code>`.
 *
 * The path is public to the proxy, which would drop the query on its way to the
 * login page. The handler checks the session itself.
 */
import 'server-only';

import { type NextRequest, NextResponse } from 'next/server';
import { ApiError } from '@runkora/server/api-error';
import { getSession, isSessionValid } from '@runkora/server/session';
import { APP_ROUTES, PROFILE_LINK, isSafeRedirectPath } from '@runkora/lib/routing';
import { completeIntegrationLink } from '../../../(dashboard)/profile/_services/integration-links-server';

/**
 * The console's public origin: the configured public URL, else the request's
 * Host with the request's own scheme. In the container `request.url` holds the
 * bind address, and a forwarded-host header is the client's to forge.
 */
function publicOrigin(request: NextRequest): string {
  const configured = process.env.KORA_APP_URL;
  if (configured && URL.canParse(configured)) return new URL(configured).origin;
  const host = request.headers.get('host');
  return host ? `${request.nextUrl.protocol}//${host}` : request.nextUrl.origin;
}

export async function GET(request: NextRequest): Promise<NextResponse> {
  const params = request.nextUrl.searchParams;
  const origin = publicOrigin(request);
  // `path` may hold a query of its own, so the key is set on the parsed URL.
  const resultUrl = (key: string, value: string, path: string = APP_ROUTES.connectedAccounts) => {
    const url = new URL(path, origin);
    url.searchParams.set(key, value);
    return url;
  };
  const go = (url: URL) => NextResponse.redirect(url);

  const session = await getSession();
  if (!isSessionValid(session)) {
    // The state has a short life: after signing in again the person starts the link again.
    const next = resultUrl(PROFILE_LINK.error, 'unauthorized');
    const login = new URL(APP_ROUTES.login, origin);
    login.searchParams.set('next', `${next.pathname}${next.search}`);
    return go(login);
  }

  const code = params.get('code');
  const state = params.get('state');
  if (!code || !state) {
    // The outside system sends `error=access_denied` in place of a code when the person cancels.
    const cancelled = params.get('error') === 'access_denied';
    return go(resultUrl(PROFILE_LINK.error, cancelled ? 'cancelled' : 'failed'));
  }

  try {
    const link = await completeIntegrationLink(session.accessToken, code, state);
    const path = isSafeRedirectPath(link.return_to) ? link.return_to : APP_ROUTES.connectedAccounts;
    return go(resultUrl(PROFILE_LINK.linked, link.integration, path));
  } catch (err) {
    return go(resultUrl(PROFILE_LINK.error, err instanceof ApiError ? err.code : 'failed'));
  }
}
