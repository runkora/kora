// One integration. The page reads its data in the browser through the BFF.

import { IntegrationDetailPage } from '../_components/integration-detail-page';

export default async function IntegrationRoute({ params }: { params: Promise<{ name: string }> }) {
  const { name } = await params;
  // Keyed by name: another integration starts with no state of the last one.
  return <IntegrationDetailPage key={name} name={name} />;
}
