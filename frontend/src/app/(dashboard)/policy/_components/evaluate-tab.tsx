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
import { PrincipalBadge, ScopeChip, ScopeChipList, principalLabel } from '@runkora/components';
import { permissionGroups } from '@runkora/components/permissions/permission-model';
import type { ScopeOption } from '@runkora/components/scope-option';
import { scopeCovers } from '@runkora/lib/permissions';
import { EventHistoryLink } from '../../_components/event-history-link';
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
            const context = group.id === 'integrations' ? section.label + ' · ' : '';
            const task = action + ' · ' + context + row.label;
            choices.push({
              value: entry.scope,
              label: table.id === 'agents' ? task : entry.description || task,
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
    <Stack gap="snug" grow minWidth="form-field">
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
        <Stack direction="horizontal" gap="snug">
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
        </Stack>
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
}: {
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
            <Text size="caption" mono color="muted">
              {data.principal_id}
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
  const known = choices.some((c) => c.value === scope);

  function clear() {
    setSimulation(null);
    setError(null);
  }
  async function run() {
    clear();
    setBusy(true);
    try {
      if (simulate) {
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
        description="Find where a permission comes from or test a policy without changing access."
      />
      <Tabs
        value={mode}
        onValueChange={(next) => {
          setMode(next);
          clear();
          setRole('');
        }}
      >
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
                  <Stack direction="horizontal" gap="comfortable" align="end" wrap>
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
                    <Stack gap="snug" grow minWidth="form-field">
                      <Text size="caption" weight="emphasis">
                        Action and resource
                      </Text>
                      <Select
                        aria-label="Action and resource"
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
                    {simulate && human && (
                      <Stack gap="snug" grow minWidth="form-field-sm">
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
                    <Button
                      disabled={busy || !id || (simulate && (!known || !!scopesError))}
                      onClick={run}
                    >
                      {busy ? 'Checking…' : simulate ? 'Run simulation' : 'Look up'}
                    </Button>
                  </Stack>
                  {principalHint && (
                    <Text size="caption" color="muted">
                      {principalHint}
                    </Text>
                  )}
                  {scopesError && <Alert variant="error">{scopesError}</Alert>}
                  {scope && !known && !scopesError && (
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
                  {simulate && (
                    <Text size="supporting" color="muted">
                      {human
                        ? role
                          ? 'This uses the selected role in place of sign-in roles. It cannot confirm membership.'
                          : id === callerId
                            ? 'This uses your current sign-in roles and direct grants.'
                            : 'Only direct grants are included. Sign-in roles are unknown.'
                        : 'Delegated runs also depend on the person who started them.'}{' '}
                      A simulation cannot explain a past decision.
                    </Text>
                  )}
                </Stack>
              </CardContent>
            </Card>
            {error && <Alert variant="error">{error}</Alert>}
            {!simulate && explain && (
              <AccessEvidence data={explain} callerId={callerId} scope={scope} />
            )}
            {simulate && simulation && (
              <Card column>
                <CardHeader
                  title={simulation.allow ? 'Allowed in simulation' : 'Denied in simulation'}
                  leadingIcon={simulation.allow ? 'check-circle' : 'x-circle'}
                />
                <CardContent>
                  <Stack gap="snug" style={{ overflowWrap: 'anywhere' }}>
                    <Stack direction="horizontal" gap="snug" align="center" wrap>
                      <PrincipalBadge type={actor.type} />
                      <Text size="caption" mono>
                        {id}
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
                    {!simulation.allow && (
                      <Text size="supporting">
                        Use Permission lookup to review the available sources for this permission.
                      </Text>
                    )}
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
