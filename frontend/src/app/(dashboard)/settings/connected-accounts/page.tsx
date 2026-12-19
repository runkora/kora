import { PROFILE_LINK } from '@runkora/lib/routing';
import { ConnectedAccounts } from '../../profile/_components/connected-accounts';

export default async function AccountsRoute({
  searchParams,
}: {
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  const params = await searchParams;
  const error = params[PROFILE_LINK.error];
  const linked = params[PROFILE_LINK.linked];
  return (
    <ConnectedAccounts
      notice={
        typeof error === 'string' ? { error } : typeof linked === 'string' ? { linked } : null
      }
    />
  );
}
