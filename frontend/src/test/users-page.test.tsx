import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router';

import { ThemeProvider } from '@/hooks/useTheme';
import { AntdRootConfig } from '@/i18n/AntdRootConfig';
import { HttpUtil, Msg } from '@/utils';
import UsersPage from '@/pages/users/UsersPage';
import { makeTestQueryClient } from './test-utils';

const post = vi.mocked(HttpUtil.post);
const get = vi.mocked(HttpUtil.get);

function renderUsers() {
  const qc = makeTestQueryClient();
  render(
    <QueryClientProvider client={qc}>
      <AntdRootConfig>
        <ThemeProvider>
          <MemoryRouter>
            <UsersPage />
          </MemoryRouter>
        </ThemeProvider>
      </AntdRootConfig>
    </QueryClientProvider>,
  );
  return qc;
}

function openRoleSelectAndPick(optionText: string): void {
  const selector = document.querySelector('.ant-select');
  if (!selector) throw new Error('role select not rendered');
  // antd v6 Select: mouseDown on the root opens the dropdown.
  fireEvent.mouseDown(selector);
  const option = Array.from(document.querySelectorAll('.ant-select-item-option')).find(
    (o) => (o.textContent ?? '').trim() === optionText,
  );
  if (!option) throw new Error(`option '${optionText}' not found`);
  fireEvent.click(option);
}

describe('UsersPage — create panel user', () => {
  beforeEach(() => {
    post.mockClear();
    get.mockClear();
    // Keep the users table empty so it renders without crashing.
    get.mockImplementation(async (url: string) => {
      if (url === '/panel/api/users') return new Msg(true, '', []);
      if (url.includes('/panel/api/users/me')) {
        return new Msg(true, '', {
          id: 1,
          username: 'admin',
          role: 'owner',
          permissions: [],
          isOwner: true,
        });
      }
      return new Msg(true, '', {});
    });
  });

  it('posts the new user as JSON with application/json content type', async () => {
    post.mockResolvedValue(new Msg(true, 'User saved', { id: 9 }));

    renderUsers();

    // Open the create modal.
    fireEvent.click(screen.getByRole('button', { name: 'Add User' }));

    // Fill the form.
    const username = screen.getByLabelText('Username') as HTMLInputElement;
    fireEvent.change(username, { target: { value: 'testuser' } });

    const password = screen.getByLabelText('Password') as HTMLInputElement;
    fireEvent.change(password, { target: { value: 'TestPass123' } });

    // Pick the Support role from the AntD Select.
    openRoleSelectAndPick('Support');

    // Save.
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(post).toHaveBeenCalled());

    expect(post).toHaveBeenCalledWith(
      '/panel/api/users',
      {
        username: 'testuser',
        password: 'TestPass123',
        role: 'support',
        permissions: [],
        disabled: false,
      },
      { headers: { 'Content-Type': 'application/json' } },
    );
  });
});
