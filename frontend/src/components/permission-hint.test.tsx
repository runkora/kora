import { describe, expect, it } from 'vitest';
import { fireEvent, screen } from '@testing-library/react';
import { renderWithProviders } from '@runkora/test-utils';
import { Button, Stack } from '@runkora/hades';
import { PermissionHint, permissionHintText } from './permission-hint';

describe('PermissionHint', () => {
  it('renders the control alone when allowed', () => {
    renderWithProviders(
      <PermissionHint allowed action="start runs of this agent">
        <Button>Run</Button>
      </PermissionHint>,
    );
    expect(screen.getByRole('button', { name: 'Run' })).toBeEnabled();
    expect(screen.queryByLabelText(permissionHintText('start runs of this agent'))).toBeNull();
  });

  it('opens help while the action stays disabled', () => {
    renderWithProviders(
      <PermissionHint allowed={false} action="start runs of this agent">
        <Button disabled>Run</Button>
      </PermissionHint>,
    );
    const wrapper = screen.getByLabelText("You don't have permission to start runs of this agent.");
    expect(wrapper).toBeVisible();
    fireEvent.click(
      screen.getByRole('button', { name: 'Permission needed to start runs of this agent' }),
    );
    expect(screen.getByRole('link', { name: 'Review my access' })).toHaveAttribute(
      'href',
      '/settings/my-access',
    );
    expect(screen.getByRole('button', { name: 'Run' })).toBeDisabled();
  });

  it('links to the requested permission without activating the surrounding row', () => {
    let selected = false;
    renderWithProviders(
      <Stack
        onClick={() => {
          selected = true;
        }}
      >
        <PermissionHint allowed={false} action="edit roles" scope="platform:roles:write">
          <Button disabled>Edit role</Button>
        </PermissionHint>
      </Stack>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Permission needed to edit roles' }));
    expect(screen.getByText('platform:roles:write')).toBeVisible();
    expect(screen.getByRole('link', { name: 'Review my access' })).toHaveAttribute(
      'href',
      '/settings/my-access?scope=platform%3Aroles%3Awrite',
    );
    expect(selected).toBe(false);
  });
});
