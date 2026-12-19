import { redirect } from 'next/navigation';
import { APP_ROUTES } from '@runkora/lib/routing';

export default function SettingsPage() {
  redirect(APP_ROUTES.profile);
}
