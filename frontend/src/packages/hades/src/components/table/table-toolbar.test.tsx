import { describe, it, expect, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { TableToolbar } from './table-toolbar';

describe('TableToolbar', () => {
  it('search input is at least 16px on phones, so iOS Safari does not zoom on focus', () => {
    render(<TableToolbar search={{ value: '', onChange: vi.fn(), placeholder: 'Search…' }} />);
    expect(screen.getByPlaceholderText('Search…').className).toContain('text-base');
  });
});
