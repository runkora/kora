import 'server-only';
import { type NextRequest, NextResponse } from 'next/server';
import { withAuth } from '@runkora/server/route-helpers';
import {
  fetchKeyUsage,
  fetchUsageFromGateway,
} from '../../(dashboard)/model-gateway/_services/usage-server';
import { listPATsFromIdentity } from '@runkora/server/services/identity-server';

export const GET = withAuth(async (req: NextRequest, session) => {
  const key = req.nextUrl.searchParams.get('key') ?? undefined;
  const cursor = req.nextUrl.searchParams.get('cursor') ?? undefined;

  const [usageResult, patsResult, keyUsage] = await Promise.all([
    fetchUsageFromGateway(session.accessToken, { tokenId: key, cursor }),
    listPATsFromIdentity(session.accessToken),
    cursor ? null : fetchKeyUsage(session.accessToken, key),
  ]);

  if (!usageResult.ok) {
    console.error(`[GET /api/usage] upstream error ${usageResult.status}: ${usageResult.message}`);
    const clientStatus = usageResult.status >= 500 ? 502 : usageResult.status;
    return NextResponse.json(
      { code: 'upstream_error', message: 'Failed to load usage logs from inference gateway' },
      { status: clientStatus },
    );
  }

  return NextResponse.json({
    records: usageResult.records,
    hasNextPage: usageResult.hasNextPage,
    nextCursor: usageResult.nextCursor,
    limit: usageResult.limit,
    keyUsage,
    pats: patsResult.ok ? patsResult.tokens : [],
  });
});
