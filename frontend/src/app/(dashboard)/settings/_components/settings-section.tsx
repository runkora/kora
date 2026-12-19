/** @tier 3 — Sections and rows shared by personal settings pages. */
import type { ReactNode } from 'react';
import { Card, CardContent, CardHeader, CardTitle, Separator, Stack, Text } from '@runkora/hades';

export function SettingsSection({ title, children }: { title: string; children: ReactNode }) {
  return (
    <Card column>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
      </CardHeader>
      <Separator />
      <CardContent flush>{children}</CardContent>
    </Card>
  );
}

export function SettingsRow({
  label,
  description,
  children,
}: {
  label: string;
  description?: string;
  children: ReactNode;
}) {
  return (
    <Stack
      direction="horizontal"
      align="center"
      justify="between"
      wrap
      gap="cozy"
      paddingInline="comfortable"
      paddingBlock="cozy"
    >
      <Stack gap="tight" minWidth="none">
        <Text size="supporting" weight="emphasis">
          {label}
        </Text>
        {description && (
          <Text size="caption" color="muted">
            {description}
          </Text>
        )}
      </Stack>
      {children}
    </Stack>
  );
}
