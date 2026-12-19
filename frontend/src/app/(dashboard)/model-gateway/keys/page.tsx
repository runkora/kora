import { redirect } from 'next/navigation';
import { APP_ROUTES } from '@runkora/lib/routing';

/** Older bookmarks and links in setup guides still point here. */
export default function LegacyKeysPage() {
  redirect(APP_ROUTES.apiKeys);
}
