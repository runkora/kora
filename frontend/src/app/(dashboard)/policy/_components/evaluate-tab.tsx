'use client';

/** @tier 3 — Settings access lookup and hypothetical policy checks. */
import { useMemo, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  Grid,
  Icon,
  Input,
  Modal,
  ModalBody,
  ModalHeader,
  PageSectionHeader,
  Select,
  Separator,
  Stack,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Text,
  type SelectOption,
} from '@runkora/hades';
import {
  EventHistoryLink,
  PrincipalBadge,
  ScopeChip,
  ScopeChipList,
  principalLabel,
} from '@runkora/components';
import { permissionGroups } from '@runkora/components/permissions/permission-model';
import type { ScopeOption } from '@runkora/components/scope-option';
import { scopeCovers } from '@runkora/lib/permissions';
import { useHasScope } from '../../_components/permissions-provider';
import type { CheckResponse, PrincipalType, ScopesExplainResponse } from '../_types';
import { fetchPolicyScopesExplain, simulatePolicyCheck } from '../_services/policy-client';
import { UserPicker } from './user-picker';

interface Principal {
  type: Exclude<PrincipalType, 'PAT'>;
  id: string;
  label?: string;
}

interface EvaluateTabProps {
  callerId: string;
  target: Principal;
  principals: Principal[];
  principalHint?: string;
  initialScope?: string;
  initialExplain: ScopesExplainResponse | null;
  availableScopes: ScopeOption[];
  availableRoles: string[];
  initialError: string | null;
  rolesError?: string;
  scopesError?: string;
}

function identity({ type, id }: Principal) {
  return type + ':' + id;
}

function permissionChoices(options: ScopeOption[]) {
  const choices: SelectOption[] = [];
  for (const group of permissionGroups(options)) {
    for (const section of group.sections) {
      for (const table of section.tables) {
        for (const row of table.rows) {
          for (const [action, entry] of Object.entries(row.cells)) {
            const context =
              group.id === 'integrations' && section.id !== 'mcp' ? section.label + ' · ' : '';
            const task = action + ' · ' + context + row.label;
            let label = task;
            if (action === 'Allow') {
              label =
                row.label === entry.scope && entry.description && entry.description.length <= 60
                  ? entry.description
                  : row.label;
            }
            choices.push({
              value: entry.scope,
              label,
              group: group.label,
              description: entry.scope,
              keywords: [task, section.label, entry.description ?? ''],
            });
          }
        }
      }
    }
  }
  return choices;
}

function PrincipalPicker({
  value,
  callerId,
  principals,
  onChange,
  disabled,
}: {
  value: Principal;
  callerId: string;
  principals: Principal[];
  onChange: (next: Principal) => void;
  disabled: boolean;
}) {
  const directory = useHasScope('identity:users:read');
  const [manual, setManual] = useState(false);
  const [picking, setPicking] = useState(false);
  const choices = new Map(principals.map((person) => [identity(person), person]));
  if (value.id && !choices.has(identity(value))) choices.set(identity(value), value);
  const self: Principal = { type: 'HUMAN', id: callerId, label: 'My session' };
  choices.set(identity(self), self);
  const options: SelectOption[] = Array.from(choices.values())
    .sort(
      (a, b) =>
        Number(b === self) - Number(a === self) ||
        a.type.localeCompare(b.type) ||
        (a.label || a.id).localeCompare(b.label || b.id),
    )
    .map((p) => ({
      value: identity(p),
      label: p.label || p.id,
      description: p.label && p.label !== p.id ? p.id : undefined,
      group: p === self ? 'You' : principalLabel(p.type),
      icon: p.type === 'AGENT' ? 'bot' : p.type === 'SERVICE' ? 'zap' : 'user',
    }));
  return (
    <Stack gap="snug" grow minWidth="none">
      <Stack direction="horizontal" align="center" justify="between" wrap gap="tight">
        <Text size="caption" weight="emphasis">
          Who
        </Text>
        <Stack direction="horizontal" gap="tight">
          {directory && (
            <Button variant="ghost" size="sm" disabled={disabled} onClick={() => setPicking(true)}>
              Find person
            </Button>
          )}
          <Button
            variant="ghost"
            size="sm"
            disabled={disabled}
            onClick={() => {
              setManual(!manual);
              onChange(manual ? self : { type: value.type, id: '' });
            }}
          >
            {manual ? 'Choose by name' : 'Enter ID'}
          </Button>
        </Stack>
      </Stack>
      {manual ? (
        <Grid cols={{ base: 1, sm: 2 }} gap="snug">
          <Select
            value={value.type}
            onValueChange={(type) => onChange({ type: type as Principal['type'], id: '' })}
            disabled={disabled}
            aria-label="Principal type"
            options={(['HUMAN', 'AGENT', 'SERVICE'] as const).map((type) => ({
              value: type,
              label: principalLabel(type),
            }))}
          />
          <Input
            value={value.id}
            aria-label="Principal ID"
            placeholder="Principal ID"
            disabled={disabled}
            onChange={(event) => onChange({ type: value.type, id: event.target.value })}
          />
        </Grid>
      ) : (
        <Select
          aria-label="Who"
          value={identity(value)}
          searchPlaceholder="Search names or IDs…"
          onValueChange={(next) => onChange(choices.get(next)!)}
          options={options}
          disabled={disabled}
        />
      )}
      {directory && picking && (
        <Modal open onClose={() => setPicking(false)} size="lg">
          <ModalHeader title="Find a person" />
          <ModalBody>
            <UserPicker
              value={value.type === 'HUMAN' ? value.id : ''}
              onChange={(id, user) => {
                onChange({ type: 'HUMAN', id, label: user.display_name || user.email || id });
                setPicking(false);
                setManual(false);
              }}
            />
          </ModalBody>
        </Modal>
      )}
    </Stack>
  );
}

function AccessEvidence({
  data,
  callerId,
  scope,
  name,
}: {
  name: string;
  data: ScopesExplainResponse;
  callerId: string;
  scope: string;
}) {
  const human = data.principal_type === 'HUMAN';
  const partial = human && data.principal_id !== callerId;
  const effective = data.effective_scopes ?? [];
  const matches = effective.filter((s) => !scope || scopeCovers(s, scope));
  const limited = !!scope && !matches.length && effective.some((s) => scopeCovers(scope, s));
  const sources = [
    ...(data.from_roles ?? []).map((r) => ({
      kind: 'role' as const,
      id: r.role,
      scopes: r.scopes,
    })),
    ...(data.from_grants ?? []).map((g) => ({
      kind: 'grant' as const,
      id: g.grant_id,
      scopes: g.scopes,
    })),
  ]
    .map((source) => ({
      ...source,
      scopes: (source.scopes ?? []).filter(
        (s) => !scope || (limited ? scopeCovers(scope, s) : scopeCovers(s, scope)),
      ),
    }))
    .filter((source) => source.scopes.length);
  let heading = partial || !human ? 'Direct permissions' : 'Session permissions';
  if (scope) {
    if (matches.length) heading = 'Permission found';
    else if (limited) heading = 'Limited access';
    else heading = partial ? 'No direct match' : 'No match';
  }
  return (
    <Card column>
      <CardHeader
        leadingIcon="shield-check"
        title={heading}
        action={<EventHistoryLink kind="principal" id={data.principal_id} />}
      />
      <CardContent>
        <Stack gap="comfortable" minWidth="none" style={{ overflowWrap: 'anywhere' }}>
          <Stack direction="horizontal" align="center" gap="snug" wrap>
            <PrincipalBadge type={data.principal_type} />
            <Text size="supporting" weight="emphasis" title={data.principal_id}>
              {name}
            </Text>
            {scope ? (
              <ScopeChip scope={scope} />
            ) : (
              <Badge variant="secondary" size="sm">
                {effective.length} {effective.length === 1 ? 'scope' : 'scopes'}
              </Badge>
            )}
          </Stack>
          {partial && (
            <Alert variant="info">
              Only direct grants are visible. Role access is unknown. Check the person’s sign-in
              roles with your identity provider or simulate an assumed role.
            </Alert>
          )}
          {!human && (
            <Text size="supporting" color="muted">
              Delegated runs also depend on the person who started them.
            </Text>
          )}
          {!matches.length && (
            <Text size="supporting" color="muted">
              {limited
                ? 'Only specific resources match. Choose a narrower permission to check an individual resource.'
                : !scope
                  ? 'No permissions found in this lookup.'
                  : partial
                    ? 'No direct grant covers this permission.'
                    : human
                      ? 'Review the role mappings and direct grants for your account.'
                      : data.principal_type === 'AGENT'
                        ? 'Review permissions on the agent.'
                        : 'Review permissions on the trigger or its source.'}
            </Text>
          )}
          {sources.map(({ kind, id, scopes }) => (
            <Stack key={kind + id} gap="snug">
              <Separator />
              <Stack direction="horizontal" align="center" gap="snug" wrap>
                <Icon
                  name={kind === 'role' ? 'user-check' : 'shield-check'}
                  size="sm"
                  color="muted"
                />
                <Text size="supporting" weight="emphasis">
                  {kind === 'role' ? 'Role' : 'Direct grant'} · {id}
                </Text>
                <EventHistoryLink kind={kind} id={id} iconLabel={'Find events for ' + id} />
              </Stack>
              <ScopeChipList scopes={scopes} maxRows={1} />
            </Stack>
          ))}
          {matches.length > 0 && !sources.length && <ScopeChipList scopes={matches} maxRows={1} />}
        </Stack>
      </CardContent>
    </Card>
  );
}

function accessHint(actor: Principal, callerId: string, simulate: boolean, role: string) {
  if (actor.type !== 'HUMAN') {
    if (simulate) return 'Delegated runs also depend on the person who started them.';
    return actor.type === 'AGENT'
      ? 'Shows direct grants for this agent.'
      : 'Shows direct grants for this service.';
  }
  if (simulate && role)
    return 'This role replaces sign-in roles for the test. Direct grants still apply. The result cannot confirm membership.';
  if (actor.id.trim() === callerId) return 'Includes your sign-in roles and direct grants.';
  return 'Only direct grants are included. Sign-in roles are unknown.';
}

function decisionReason(reason: string) {
  if (reason.startsWith('role:')) return 'Matched role · ' + reason.slice('role:'.length);
  if (reason.startsWith('grant:')) return 'Matched direct grant · ' + reason.slice('grant:'.length);
  if (reason === 'deny:no_matching_grant')
    return 'No grant or role in this simulation covers the permission.';
  if (reason === 'deny:delegation_required')
    return 'This action requires delegation. A simulation has no initiating user.';
  return reason;
}

export function EvaluateTab({
  target,
  callerId,
  principals,
  principalHint,
  initialScope = '',
  initialExplain,
  availableScopes,
  availableRoles,
  initialError,
  rolesError,
  scopesError,
}: EvaluateTabProps) {
  const choices = useMemo(() => permissionChoices(availableScopes), [availableScopes]);
  const [actor, setActor] = useState(target);
  const [scope, setScope] = useState(initialScope);
  const [role, setRole] = useState('');
  const [mode, setMode] = useState('lookup');
  const [explain, setExplain] = useState(initialExplain);
  const [simulation, setSimulation] = useState<CheckResponse | null>(null);
  const [error, setError] = useState(initialError);
  const [busy, setBusy] = useState(false);
  const simulate = mode === 'simulate';
  const id = actor.id.trim();
  const human = actor.type === 'HUMAN';
  const permission = choices.find((c) => c.value === scope);
  const name =
    human && id === callerId
      ? 'My session'
      : actor.label || principals.find((p) => identity(p) === identity(actor))?.label || id;
  function switchMode(next: string) {
    setMode(next);
    clear();
    setRole('');
  }

  function clear() {
    setSimulation(null);
    setError(null);
  }
  async function run(checkSimulation: boolean) {
    clear();
    setBusy(true);
    try {
      if (checkSimulation) {
        const parts = scope.split(':');
        const result = await simulatePolicyCheck({
          principal_type: actor.type,
          principal_id: id,
          roles: human && role ? [role] : undefined,
          resource: { type: parts[0], path: parts.length > 2 ? parts.slice(1, -1) : undefined },
          action: parts[parts.length - 1],
        });
        setSimulation(result.data);
        setError(result.error);
      } else {
        setExplain(null);
        const result = await fetchPolicyScopesExplain(actor.type, id);
        setExplain(result.data);
        setError(result.error);
      }
    } catch {
      setError('Could not check access. Try again.');
    } finally {
      setBusy(false);
    }
  }
  return (
    <Stack gap="comfortable">
      <PageSectionHeader
        title="Check access"
        description={
          simulate
            ? 'Test one permission without changing access. The result reflects the current policy.'
            : 'See which roles and direct grants give someone access.'
        }
      />
      <Tabs value={mode} onValueChange={switchMode}>
        <TabsList>
          <TabsTrigger value="lookup" disabled={busy}>
            Permission lookup
          </TabsTrigger>
          <TabsTrigger value="simulate" disabled={busy}>
            Simulation
          </TabsTrigger>
        </TabsList>
        <TabsContent value={mode}>
          <Stack gap="comfortable">
            <Card column>
              <CardContent padded>
                <Stack gap="comfortable">
                  <Grid cols={{ base: 1, lg: 2 }} gap="comfortable" style={{ alignItems: 'end' }}>
                    <PrincipalPicker
                      callerId={callerId}
                      principals={principals}
                      value={actor}
                      disabled={busy}
                      onChange={(next) => {
                        setActor(next);
                        setRole('');
                        setExplain(null);
                        clear();
                      }}
                    />
                    <Stack gap="snug" grow minWidth="none">
                      <Text size="caption" weight="emphasis" style={{ lineHeight: '2rem' }}>
                        Permission
                      </Text>
                      <Select
                        aria-label="Permission"
                        searchPlaceholder="Search actions, resources or scopes…"
                        value={scope}
                        placeholder={simulate ? 'Choose a permission…' : 'All permissions'}
                        onValueChange={(next) => {
                          setScope(next);
                          clear();
                        }}
                        disabled={busy || !!scopesError}
                        options={
                          simulate ? choices : [{ value: '', label: 'All permissions' }, ...choices]
                        }
                      />
                    </Stack>
                  </Grid>
                  {principalHint && (
                    <Text size="caption" color="muted">
                      {principalHint}
                    </Text>
                  )}
                  {scopesError && <Alert variant="error">{scopesError}</Alert>}
                  {scope && !permission && !scopesError && (
                    <Text size="caption" color="muted">
                      This permission is missing from the scope reference. Only lookup is available
                      for this scope.
                    </Text>
                  )}
                  {simulate && human && rolesError && (
                    <Text size="caption" color="muted">
                      {rolesError} You can still check a permission without assuming a role.
                    </Text>
                  )}
                  <Separator />
                  <Stack
                    direction="horizontal"
                    align="end"
                    justify="between"
                    wrap
                    gap="comfortable"
                  >
                    {simulate && human && (
                      <Stack
                        gap="snug"
                        minWidth="none"
                        style={{ flex: '1 1 14rem', maxWidth: '100%' }}
                      >
                        <Text size="caption" weight="emphasis">
                          Assumed role
                        </Text>
                        <Select
                          aria-label="Assumed role"
                          value={role}
                          onValueChange={(next) => {
                            setRole(next);
                            clear();
                          }}
                          disabled={busy || !!rolesError}
                          options={[
                            {
                              value: '',
                              label: id === callerId ? 'My session roles' : 'No assumed role',
                            },
                            ...availableRoles.map((value) => ({ value, label: value })),
                          ]}
                        />
                      </Stack>
                    )}

                    <Stack
                      gap="snug"
                      minWidth="none"
                      style={{ flex: '2 1 16rem', alignSelf: 'center' }}
                    >
                      <Text size="caption" color="muted" style={{ lineHeight: 1.5 }}>
                        {accessHint(actor, callerId, simulate, role)}
                      </Text>
                    </Stack>
                    <Button
                      disabled={busy || !id || (simulate && (!permission || !!scopesError))}
                      onClick={() => run(simulate)}
                    >
                      {busy
                        ? 'Checking…'
                        : simulate
                          ? 'Run simulation'
                          : explain
                            ? 'Refresh'
                            : 'Look up'}
                    </Button>
                  </Stack>
                </Stack>
              </CardContent>
            </Card>
            {error && <Alert variant="error">{error}</Alert>}
            {!simulate && explain && (
              <AccessEvidence name={name} data={explain} callerId={callerId} scope={scope} />
            )}
            {simulate && simulation && (
              <Card column>
                <CardHeader
                  title={simulation.allow ? 'Allowed in simulation' : 'Denied in simulation'}
                  action={
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => {
                        switchMode('lookup');
                        void run(false);
                      }}
                    >
                      View sources
                      <Icon name="arrow-right" size="xs" />
                    </Button>
                  }
                  leadingIcon={simulation.allow ? 'check-circle' : 'x-circle'}
                />
                <CardContent>
                  <Stack gap="snug" style={{ overflowWrap: 'anywhere' }}>
                    <Stack direction="horizontal" gap="snug" align="center" wrap>
                      <PrincipalBadge type={actor.type} />
                      <Text size="supporting" weight="emphasis" title={id}>
                        {name}
                      </Text>
                      {role && (
                        <Badge variant="secondary" size="sm">
                          Assuming {role}
                        </Badge>
                      )}
                      <ScopeChip scope={scope} />
                    </Stack>
                    <Text size="supporting" color="muted">
                      {decisionReason(simulation.reason)}
                    </Text>
                  </Stack>
                </CardContent>
              </Card>
            )}
          </Stack>
        </TabsContent>
      </Tabs>
    </Stack>
  );
}
