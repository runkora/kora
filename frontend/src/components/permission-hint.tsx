/** @tier 2 — kora-domain-aware: explains a missing permission. Used by: agents, chat, environments, integrations, triggers, model gateway, policy, API keys. */
'use client';

import type { ReactNode } from 'react';
import Link from 'next/link';
import {
  Alert,
  Anchor,
  Button,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Stack,
  Text,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@runkora/hades';
import { APP_ROUTES } from '@runkora/lib/routing';

export interface PermissionHintProps {
  /** Whether the caller may perform the action. When true the control renders as it is. */
  allowed: boolean;
  /** What the control does, completing "You don't have permission to …", e.g. "start runs of this agent". */
  action: string;
  /** A specific permission to inspect. Leave unset for checks with multiple alternatives. */
  scope?: string;
  /** The control, already disabled by the caller when `allowed` is false. */
  children: ReactNode;
}

/** The reason a permission-gated action is unavailable. */
export function permissionHintText(action: string): string {
  return `You don't have permission to ${action}.`;
}

/** Open My access with the relevant scope when a single permission explains the denial. */
export function ReviewAccessLink({ scope }: { scope?: string }) {
  return (
    <Anchor asChild size="sm">
      <Link href={scope ? APP_ROUTES.accessForScope(scope) : APP_ROUTES.myAccess}>
        Review my access
      </Link>
    </Anchor>
  );
}

/** Keep the recovery link on its own line, including in narrow panels. */
export function PermissionNotice({ children, scope }: { children: ReactNode; scope?: string }) {
  return (
    <Alert variant="info">
      <Stack gap="snug" align="start">
        <Text size="caption">{children}</Text>
        <ReviewAccessLink scope={scope} />
      </Stack>
    </Alert>
  );
}

/** The help trigger covers the disabled control without nesting buttons or widening table rows. */
export function PermissionHint({ allowed, action, scope, children }: PermissionHintProps) {
  if (allowed) return <>{children}</>;
  const hint = permissionHintText(action);
  const label = `Permission needed to ${action}`;
  return (
    <Stack
      direction="horizontal"
      position="relative"
      style={{ width: 'fit-content' }}
      role="group"
      aria-label={hint}
      data-permission-hint=""
    >
      {children}
      <Popover>
        <Tooltip>
          <TooltipTrigger asChild>
            <PopoverTrigger asChild>
              <Button
                type="button"
                variant="ghost"
                aria-label={label}
                style={{
                  position: 'absolute',
                  inset: 0,
                  height: '100%',
                  width: '100%',
                  padding: 0,
                  background: 'transparent',
                }}
                onClick={(event) => event.stopPropagation()}
              />
            </PopoverTrigger>
          </TooltipTrigger>
          <TooltipContent>{hint} Select for details.</TooltipContent>
        </Tooltip>
        <PopoverContent
          variant="select"
          aria-label={label}
          onClick={(event) => event.stopPropagation()}
        >
          <Stack gap="snug" padding="snug" maxWidth="compact" style={{ overflowWrap: 'anywhere' }}>
            <Text size="supporting">{hint}</Text>
            {scope && (
              <Text size="caption" color="muted" mono>
                {scope}
              </Text>
            )}
            <ReviewAccessLink scope={scope} />
          </Stack>
        </PopoverContent>
      </Popover>
    </Stack>
  );
}
