'use client';

import { useState, useEffect } from 'react';
import {
  Alert,
  Badge,
  Button,
  Field,
  Grid,
  Heading,
  Input,
  Label,
  Select,
  Output,
  Separator,
  SidePanel,
  SidePanelAccessibleTitle,
  SidePanelBody,
  SidePanelFooter,
  Stack,
  Text,
  Toggle,
  Icon,
  ConfirmDialog,
} from '@runkora/hades';
import type { VirtualModel, ProviderModel, Provider } from '../_types/catalog';
import type { VirtualModel as ApiVirtualModel } from '../../_services/catalog-server';
import { vmFullId, vmPolicyScope, vmToApiPayload, toVirtualModel } from '../_utils/catalog-api';
import { CATALOG_WRITE_SCOPE } from '../_utils/catalog-constants';
import { RoutesTab } from './routes-tab';
import { useHasScope } from '../../../_components/permissions-provider';
import { managedInGit as isManagedInGit, writeErrorMessage } from '@runkora/lib/declarative';
import { ManagedInGitBadge, ManagedInGitNotice, PermissionHint } from '@runkora/components';

interface EditorPanelProps {
  model: VirtualModel | null;
  onClose: () => void;
  onSaved: (vm: VirtualModel) => void;
  onDeleted: (id: string) => void;
  /** False when the platform takes virtual models from the configuration repository only. */
  apiAuthoring?: boolean;
  providerModels: ProviderModel[];
  providers: Provider[];
}

export function EditorPanel({
  model,
  onClose,
  onSaved,
  onDeleted,
  providerModels,
  providers,
  apiAuthoring = true,
}: EditorPanelProps) {
  const canWrite = useHasScope(CATALOG_WRITE_SCOPE);
  const [draft, setDraft] = useState<VirtualModel | null>(model);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);

  const knownFamilies = Array.from(new Set(providerModels.map((m) => m.family)))
    .filter(Boolean)
    .sort();

  // Sync draft when the parent swaps to a different model (e.g. user clicks a
  // different row while the panel is open). Must be in useEffect — calling
  // setState during render triggers React warnings and potential render loops.
  useEffect(() => {
    if (model) setDraft(model);
  }, [model?.id]); // eslint-disable-line react-hooks/exhaustive-deps

  if (!draft) return null;

  const isNew = draft.id === '__new__';
  // A declared model, or any model with the platform switch off, changes only in the configuration repository.
  const managedInGit = isManagedInGit(draft.declared, !apiAuthoring);
  const fullId = draft.family && draft.name ? vmFullId(draft) : null;

  async function handleSave() {
    if (!draft) return;
    setSaving(true);
    setError(null);
    try {
      const payload = vmToApiPayload(draft);
      const url = isNew
        ? '/api/catalog/virtual-models'
        : `/api/catalog/virtual-models/${encodeURIComponent(draft.id)}`;
      const method = isNew ? 'POST' : 'PUT';
      const res = await fetch(url, {
        method,
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      });
      if (!res.ok) {
        setError(
          writeErrorMessage(res.status, await res.json().catch(() => ({})), { platform: true }),
        );
        return;
      }
      const body = (await res.json()) as { data: ApiVirtualModel };
      onSaved(toVirtualModel(body.data));
      onClose();
    } catch {
      setError('Network error');
    } finally {
      setSaving(false);
    }
  }

  async function handleDelete() {
    if (!draft) return;
    setDeleting(true);
    setDeleteError(null);
    try {
      const res = await fetch(`/api/catalog/virtual-models/${encodeURIComponent(draft.id)}`, {
        method: 'DELETE',
      });
      if (res.status === 204 || res.ok) {
        onDeleted(draft.id);
        onClose();
        return;
      }
      setDeleteError(
        writeErrorMessage(res.status, await res.json().catch(() => ({})), { platform: true }),
      );
    } catch {
      setDeleteError('Network error');
    } finally {
      setDeleting(false);
    }
  }

  return (
    <SidePanel open size="md" onClose={onClose}>
      <SidePanelAccessibleTitle>
        {isNew ? 'Create a virtual model' : `Edit virtual model ${draft.displayName}`}
      </SidePanelAccessibleTitle>
      <Stack
        direction="horizontal"
        align="center"
        justify="between"
        paddingBlock="comfortable"
        paddingInline="comfortable"
      >
        <Stack gap="tight">
          <Stack direction="horizontal" align="center" gap="snug">
            <Heading variant="section">{isNew ? 'New Virtual Model' : draft.displayName}</Heading>
            {!isNew && (
              <Badge variant={draft.enabled ? 'healthy' : 'muted'} shape="pill" size="sm">
                {draft.enabled ? 'Enabled' : 'Disabled'}
              </Badge>
            )}
            {draft.declared && <ManagedInGitBadge repository={draft.repository} />}
          </Stack>
          {fullId && (
            <Text size="caption" color="muted" mono>
              {fullId}
            </Text>
          )}
        </Stack>
        <Button variant="ghost" size="icon-sm" onClick={onClose} aria-label="Close panel">
          <Icon name="close" />
        </Button>
      </Stack>
      <Separator />

      <SidePanelBody>
        <Stack gap="comfortable">
          {managedInGit && (
            <ManagedInGitNotice declared={draft.declared} repository={draft.repository} platform />
          )}
          {/* Identity fields */}
          <Stack paddingBottom="comfortable">
            <Grid cols={2} gap="snug">
              <Field>
                <Label>Family</Label>
                {knownFamilies.length > 0 ? (
                  <Select
                    disabled={managedInGit}
                    value={draft.family}
                    onValueChange={(next) => setDraft({ ...draft, family: next })}
                    mono
                    aria-label="Family"
                    options={[
                      { value: '', label: 'Select…' },
                      ...knownFamilies.map((value) => ({ value, label: value })),
                    ]}
                  />
                ) : (
                  <Input
                    mono
                    disabled={managedInGit}
                    value={draft.family}
                    onChange={(e) => setDraft({ ...draft, family: e.target.value })}
                    placeholder="e.g. anthropic"
                  />
                )}
              </Field>

              <Field>
                <Label>Model name</Label>
                <Input
                  mono
                  disabled={managedInGit}
                  value={draft.name}
                  onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                  placeholder="e.g. claude-sonnet-4-6"
                />
              </Field>

              <Field>
                <Label>Display name</Label>
                <Input
                  disabled={managedInGit}
                  value={draft.displayName}
                  onChange={(e) => setDraft({ ...draft, displayName: e.target.value })}
                  placeholder="e.g. Claude Sonnet 4.6"
                />
              </Field>

              <Field>
                <Label>Scope (derived)</Label>
                <Output field>
                  <Text size="caption" color="muted" mono>
                    {fullId ? vmPolicyScope(draft) : '—'}
                  </Text>
                </Output>
              </Field>
            </Grid>

            {/* Description spans full width — outside the 2-col grid */}
            <Field>
              <Label>Description</Label>
              <Input
                disabled={managedInGit}
                value={draft.description}
                onChange={(e) => setDraft({ ...draft, description: e.target.value })}
                placeholder="Optional description"
              />
            </Field>
          </Stack>
          <Separator />

          {/* Routes content */}
          <RoutesTab
            model={draft}
            onChange={setDraft}
            providerModels={providerModels}
            providers={providers}
            disabled={managedInGit}
          />
        </Stack>
      </SidePanelBody>

      {error && (
        <Stack paddingInline="comfortable" paddingBlock="snug">
          <Alert variant="error">
            <Icon name="alert-circle" size="2xs" color="status-error" />
            <Text size="caption" color="muted">
              {error}
            </Text>
          </Alert>
        </Stack>
      )}

      <SidePanelFooter justify="between">
        <Stack direction="horizontal" align="center" gap="snug">
          {!isNew && !managedInGit && (
            <PermissionHint
              allowed={canWrite}
              scope={CATALOG_WRITE_SCOPE}
              action="change the model catalog"
            >
              <Button
                variant="ghost"
                size="sm"
                onClick={() => setDeleteOpen(true)}
                disabled={!canWrite || saving || deleting}
              >
                <Icon name="trash" size="2xs" color="subtle" />
                Delete
              </Button>
            </PermissionHint>
          )}
          <PermissionHint
            allowed={canWrite}
            scope={CATALOG_WRITE_SCOPE}
            action="change the model catalog"
          >
            <Toggle
              checked={draft.enabled}
              onChange={(v) => setDraft({ ...draft, enabled: v })}
              disabled={!canWrite || managedInGit}
              aria-label={`Enable ${draft.displayName || draft.name || 'model'}`}
            />
          </PermissionHint>
          <Text size="supporting" color={draft.enabled ? 'foreground' : 'muted'}>
            {draft.enabled ? 'Enabled' : 'Disabled'}
          </Text>
        </Stack>
        <Stack direction="horizontal" gap="snug">
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          {!managedInGit && (
            <PermissionHint
              allowed={canWrite}
              scope={CATALOG_WRITE_SCOPE}
              action="change the model catalog"
            >
              <Button onClick={() => void handleSave()} disabled={!canWrite || saving}>
                {saving ? 'Saving…' : 'Save Changes'}
              </Button>
            </PermissionHint>
          )}
        </Stack>
      </SidePanelFooter>

      <ConfirmDialog
        open={deleteOpen}
        title="Delete Virtual Model"
        description={`Remove "${draft.displayName || draft.name}" and all its routes? This cannot be undone.`}
        confirmLabel="Delete"
        confirming={deleting}
        error={deleteError}
        onConfirm={() => void handleDelete()}
        onClose={() => {
          setDeleteOpen(false);
          setDeleteError(null);
        }}
      />
    </SidePanel>
  );
}
