/**
 * /api/integration-links/callback: where the outside system sends the person after sign-in.
 *
 * GET ?code=&state=  completes the link with the person's session, then redirects
 *     to the profile with `linked=<integration>` or `link_error=<code>`.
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
 * The origin the browser used, from the host and scheme the ingress forwards.
 * In the container `request.url` holds the server's bind address.
 */
function publicOrigin(request: NextRequest): string {
  const host = request.headers.get('x-forwarded-host') ?? request.headers.get('host');
  if (!host) return request.nextUrl.origin;
  const forwarded = request.headers.get('x-forwarded-proto')?.split(',')[0]?.trim();
  return `${forwarded || request.nextUrl.protocol.replace(':', '')}://${host}`;
}

export async function GET(request: NextRequest): Promise<NextResponse> {
  const params = request.nextUrl.searchParams;
  const origin = publicOrigin(request);
  const profile = (key: string, value: string, path: string = APP_ROUTES.profile) =>
    `${path}?${new URLSearchParams({ [key]: value }).toString()}`;
  const go = (path: string) => NextResponse.redirect(new URL(path, origin));

  const session = await getSession();
  if (!isSessionValid(session)) {
    // The state has a short life: after signing in again the person starts the link again.
    const login = new URLSearchParams({ next: profile(PROFILE_LINK.error, 'unauthorized') });
    return go(`${APP_ROUTES.login}?${login.toString()}`);
  }

  const code = params.get('code');
  const state = params.get('state');
  if (!code || !state) {
    // The outside system sends `error=access_denied` in place of a code when the person cancels.
    const cancelled = params.get('error') === 'access_denied';
    return go(profile(PROFILE_LINK.error, cancelled ? 'cancelled' : 'failed'));
  }

  try {
    const link = await completeIntegrationLink(session.accessToken, code, state);
    const path = isSafeRedirectPath(link.return_to) ? link.return_to : APP_ROUTES.profile;
    return go(profile(PROFILE_LINK.linked, link.integration, path));
  } catch (err) {
    return go(profile(PROFILE_LINK.error, err instanceof ApiError ? err.code : 'failed'));
  }
}
