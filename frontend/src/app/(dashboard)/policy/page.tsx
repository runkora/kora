'use client';

import { redirect } from 'next/navigation';
import { APP_ROUTES } from '@runkora/lib/routing';
import { useSession } from '../_components/permissions-provider';
import { accessLanding } from '../_utils';

export default function PolicyIndexPage() {
  const { scopes, loaded } = useSession();
  if (!loaded) return null;
  redirect(accessLanding(scopes) ?? APP_ROUTES.profile);
}
