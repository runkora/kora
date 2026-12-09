// RSC: loads one bundle, the agents it is assigned to and the Marketplaces its wizard searches.

import Link from 'next/link';
import { Button, EmptyState, Icon, Stack } from '@runkora/hades';
import { APP_ROUTES } from '@runkora/lib/routing';
import { loadErrorMessage } from '@runkora/lib/load-error';
import { getSession, isSessionValid } from '@runkora/server/session';
import { LoadErrorAlert } from '../../_components/load-error-alert';
import { loadBundle, loadBundleAgents, loadMarketplaces } from '../../_services/skills-server';
import { decodeParam } from '../../_types';
import { BundleDetail } from './_components/bundle-detail';

interface BundlePageProps {
  params: Promise<{ bundle: string }>;
}

export default async function BundlePage({ params }: BundlePageProps) {
  const slug = decodeParam((await params).bundle);
  const session = await getSession();
  const [bundle, agents, marketplaces] = isSessionValid(session)
    ? await Promise.all([
        loadBundle(session.accessToken, slug),
        loadBundleAgents(session.accessToken, slug),
        loadMarketplaces(session.accessToken),
      ])
    : [{ ok: false as const, status: 401, message: loadErrorMessage(401, 'this bundle') }];

  return (
    <Stack gap="comfortable">
      <Stack direction="horizontal">
        <Button variant="ghost" size="sm" asChild>
          <Link href={APP_ROUTES.skills.bundles}>
            <Icon name="arrow-left" size="xs" />
            Bundles
          </Link>
        </Button>
      </Stack>

      {bundle.ok ? (
        <BundleDetail
          initialBundle={bundle.data}
          agents={agents?.ok ? agents.data : null}
          marketplaces={marketplaces?.ok ? marketplaces.data : []}
        />
      ) : bundle.status === 404 ? (
        <EmptyState
          icon="library"
          title="Bundle not found"
          description="No bundle matches this address."
          action={
            <Button asChild>
              <Link href={APP_ROUTES.skills.bundles}>Back to Bundles</Link>
            </Button>
          }
        />
      ) : (
        <LoadErrorAlert error={{ status: bundle.status, message: bundle.message }} />
      )}
    </Stack>
  );
}
