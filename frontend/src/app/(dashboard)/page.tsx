'use client';

import { redirect } from 'next/navigation';
import { APP_ROUTES } from '@runkora/lib/routing';
import { useSession } from './_components/permissions-provider';
import { useDisplay } from './_preferences/preferences-context';
import { homePage } from './_utils';

export default function HomeRoute() {
  const { home } = useDisplay();
  const { loaded, scopes } = useSession();
  if (!loaded && home !== APP_ROUTES.runs) return null;
  redirect(homePage(home, scopes));
}
