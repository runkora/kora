'use client';
/** @tier 3 — Profile identity and tenant switcher. */

import { Avatar, CopyButton, Heading, Separator, Stack, Text } from '@runkora/hades';
import { TenantList, useTenantSwitch } from '@runkora/components';
import { startTenantSwitch } from '@runkora/lib/tenant-switch';
import { APP_ROUTES } from '@runkora/lib/routing';
import type { TenantOption } from '@runkora/server/auth-config';
import { SettingsRow, SettingsSection } from '../../settings/_components/settings-section';

interface ProfilePageProps {
  name: string;
  email: string;
  principalId: string;
  tenantId: string;
  tenants: TenantOption[];
}

function Identifier({ label, value }: { label: string; value: string }) {
  return (
    <SettingsRow label={label}>
      <Stack direction="horizontal" align="center" minWidth="none" gap="tight">
        <Text size="supporting" mono>
          {value}
        </Text>
        <CopyButton
          label={'Copy ' + label.charAt(0).toLowerCase() + label.slice(1)}
          value={value}
        />
      </Stack>
    </SettingsRow>
  );
}

export function ProfilePage({ name, email, principalId, tenantId, tenants }: ProfilePageProps) {
  const active = tenants.find((t) => t.id === tenantId);
  const switching = useTenantSwitch((id) =>
    startTenantSwitch({ email, tenantId: id, returnPath: APP_ROUTES.profile }),
  );
  const alternatives = tenants.filter((t) => t.id !== tenantId);
  return (
    <Stack gap="comfortable" style={{ overflowWrap: 'anywhere' }}>
      <Stack direction="horizontal" align="center" gap="cozy">
        <Avatar name={name} size="md" />
        <Stack gap="tight" minWidth="none">
          <Heading variant="title">{name}</Heading>
          <Text size="supporting" color="muted">
            {email}
          </Text>
        </Stack>
      </Stack>
      <SettingsSection title="Identity">
        <SettingsRow
          label="Sign-in"
          description="Your identity provider manages your name and email."
        >
          <Text size="supporting">Single sign-on</Text>
        </SettingsRow>
        <Separator />
        <Identifier label="User ID" value={principalId} />
      </SettingsSection>
      <SettingsSection title="Organisation">
        {active && (
          <>
            <SettingsRow label="Current organisation">
              <Text size="supporting" weight="emphasis">
                {active.displayName}
              </Text>
            </SettingsRow>
            <Separator />
          </>
        )}
        <Identifier label="Tenant ID" value={tenantId} />
        {alternatives.length > 0 && (
          <>
            <Separator />
            <Stack gap="snug" padding="comfortable">
              <Text size="supporting" weight="emphasis">
                Switch organisation
              </Text>
              <TenantList
                showArrow
                tenants={alternatives}
                switching={switching.switching}
                failed={switching.failed}
                onPick={(t) => void switching.start(t.id)}
              />
            </Stack>
          </>
        )}
      </SettingsSection>
    </Stack>
  );
}
