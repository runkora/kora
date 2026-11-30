'use client';

import { useState } from 'react';
import type { Meta, StoryObj } from '@storybook/react';
import { dashboardPage } from '@runkora/storybook/dashboard-frame';
import { ProfilePageProposed } from './profile-page-proposed';
import type { LinkedAccount } from './profile-page-proposed';
import {
  EXPLAIN,
  EXPLAIN_EMPTY,
  PRINCIPAL_ID,
  PROFILE,
  TENANT_ID,
  TOKENS,
} from './profile-mock-data';

const ACCOUNTS: LinkedAccount[] = [
  {
    integration: 'github-example-org',
    provider: 'github',
    account: 'example-org',
    state: 'linked',
    handle: 'dev-operator',
  },
  { integration: 'slack-engineering', provider: 'slack', account: 'Engineering', state: 'none' },
];

interface ProfileViewProps {
  accounts: LinkedAccount[];
  /** The integration whose sign-in is open when the story loads. */
  initialPending?: string | null;
  /** A new person: no roles, grants or API keys. */
  empty?: boolean;
}

/** Holds the link state, and completes a link after a moment in place of the round trip to the outside system. */
function ProfileView({
  accounts: initial,
  initialPending = null,
  empty = false,
}: ProfileViewProps) {
  const [accounts, setAccounts] = useState(initial);
  const [pending, setPending] = useState<string | null>(initialPending);

  const link = (integration: string) => {
    setPending(integration);
    window.setTimeout(() => {
      setAccounts((rows) =>
        rows.map((row) =>
          row.integration === integration
            ? {
                ...row,
                state: 'linked',
                handle: row.provider === 'slack' ? 'Dev Operator' : 'dev-operator',
              }
            : row,
        ),
      );
      setPending(null);
    }, 1200);
  };
  const unlink = (integration: string) =>
    setAccounts((rows) =>
      rows.map((row) =>
        row.integration === integration ? { ...row, state: 'none', handle: undefined } : row,
      ),
    );

  return (
    <ProfilePageProposed
      name={PROFILE.data.display_name}
      email={PROFILE.data.email}
      principalId={PRINCIPAL_ID}
      tenantId={TENANT_ID}
      accounts={accounts}
      pending={pending}
      onLink={link}
      onUnlink={unlink}
      explain={empty ? EXPLAIN_EMPTY : EXPLAIN}
      tokens={empty ? [] : TOKENS}
    />
  );
}

/** The profile page redrawn, with account linking: one account linked, one not. */
const meta: Meta<typeof ProfileView> = {
  title: 'Pages/Profile (proposed)',
  component: ProfileView,
  decorators: [dashboardPage()],
  parameters: {
    layout: 'fullscreen',
    nextjs: { appDirectory: true, navigation: { pathname: '/profile' } },
  },
  args: { accounts: ACCOUNTS },
};

export default meta;
type Story = StoryObj<typeof ProfileView>;

export const Default: Story = {};

/** The Slack sign-in is open in another tab. */
export const Linking: Story = { args: { initialPending: 'slack-engineering' } };

/** Slack matches the person by email until they link. */
export const MatchedByEmail: Story = {
  args: {
    accounts: ACCOUNTS.map((a) =>
      a.provider === 'slack' ? { ...a, state: 'email', handle: 'Dev Operator' } : a,
    ),
  },
};

/** A new person: nothing linked, no permissions, no API keys. */
export const Empty: Story = {
  args: {
    accounts: ACCOUNTS.map((a) => ({ ...a, state: 'none', handle: undefined })),
    empty: true,
  },
};

/** No integration in the tenant supports linking. */
export const NoIntegrations: Story = { args: { accounts: [] } };
