import { fireEvent, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { expect, it, vi } from 'vitest';

import ShopPage from '@/pages/shop/ShopPage';
import type { ShopConfig } from '@/schemas/shop';
import { HttpUtil, Msg } from '@/utils';
import { renderWithProviders } from './test-utils';

vi.mock('@/layouts/AppSidebar', () => ({ default: () => null }));

it('keeps a new plan distinct from a saved plan after another plan was removed', async () => {
  const config: ShopConfig = {
    enable: false,
    cardNumber: '',
    cardHolder: '',
    inboundIds: [],
    plans: [
      { id: 'first', trafficGb: 60, days: 30, price: 200000 },
      { id: 'second', trafficGb: 100, days: 60, price: 350000 },
      { id: '30gb-30d-3', trafficGb: 30, days: 30, price: 100000 },
    ],
  };
  vi.mocked(HttpUtil.get).mockImplementation(
    async (url) => new Msg(true, '', url === '/panel/api/shop/config' ? config : []),
  );
  const post = vi.mocked(HttpUtil.post).mockResolvedValue(new Msg(true, 'Saved'));
  post.mockClear();
  renderWithProviders(
    <MemoryRouter>
      <ShopPage />
    </MemoryRouter>,
  );

  fireEvent.click(await screen.findByRole('button', { name: 'Add plan' }));
  fireEvent.click(screen.getAllByRole('button', { name: 'Save settings' })[1]);
  await waitFor(() => expect(post).toHaveBeenCalled());
  const saved = post.mock.calls[0][1] as ShopConfig;
  const ids = saved.plans.map((plan) => plan.id);
  expect(ids.slice(0, 3)).toEqual(['first', 'second', '30gb-30d-3']);
  expect(new Set(ids).size).toBe(4);
});

it('repairs duplicate saved IDs while preserving the first plan identity', async () => {
  const config: ShopConfig = {
    enable: false,
    cardNumber: '',
    cardHolder: '',
    inboundIds: [],
    plans: [
      { id: 'duplicate', trafficGb: 30, days: 30, price: 100000 },
      { id: 'duplicate', trafficGb: 60, days: 30, price: 200000 },
    ],
  };
  vi.mocked(HttpUtil.get).mockImplementation(
    async (url) => new Msg(true, '', url === '/panel/api/shop/config' ? config : []),
  );
  const post = vi.mocked(HttpUtil.post).mockResolvedValue(new Msg(true, 'Saved'));
  post.mockClear();
  renderWithProviders(
    <MemoryRouter>
      <ShopPage />
    </MemoryRouter>,
  );

  await screen.findByRole('button', { name: 'Add plan' });
  fireEvent.click(screen.getAllByRole('button', { name: 'Save settings' })[1]);
  await waitFor(() => expect(post).toHaveBeenCalled());
  const saved = post.mock.calls[0][1] as ShopConfig;
  expect(saved.plans[0].id).toBe('duplicate');
  expect(saved.plans[1].id).not.toBe('duplicate');
});

it('lets an administrator repair a previously saved out-of-range plan', async () => {
  const config: ShopConfig = {
    enable: false,
    cardNumber: '',
    cardHolder: '',
    inboundIds: [],
    plans: [{ id: 'old', trafficGb: 10001, days: 30, price: 120000 }],
  };
  vi.mocked(HttpUtil.get).mockImplementation(
    async (url) => new Msg(true, '', url === '/panel/api/shop/config' ? config : []),
  );
  const post = vi.mocked(HttpUtil.post).mockResolvedValue(new Msg(true, 'Saved'));
  post.mockClear();
  renderWithProviders(
    <MemoryRouter>
      <ShopPage />
    </MemoryRouter>,
  );

  const traffic = await screen.findByRole('spinbutton', { name: 'Traffic (GB)' });
  expect(traffic.getAttribute('aria-invalid')).toBe('true');
  fireEvent.change(traffic, { target: { value: '50' } });
  fireEvent.blur(traffic);
  const save = screen.getAllByRole('button', { name: 'Save settings' })[1];
  await waitFor(() => expect(save.hasAttribute('disabled')).toBe(false));
  fireEvent.click(save);
  await waitFor(() => expect(post).toHaveBeenCalled());
  expect((post.mock.calls[0][1] as ShopConfig).plans[0].trafficGb).toBe(50);
});

it('prevents changes from being lost while settings are being saved', async () => {
  const config: ShopConfig = {
    enable: false,
    cardNumber: '1111',
    cardHolder: '',
    inboundIds: [],
    plans: [{ id: 'plan', trafficGb: 30, days: 30, price: 120000 }],
  };
  vi.mocked(HttpUtil.get).mockImplementation(
    async (url) => new Msg(true, '', url === '/panel/api/shop/config' ? config : []),
  );
  let finishSave!: (result: Msg) => void;
  vi.mocked(HttpUtil.post).mockImplementation(
    () =>
      new Promise((resolve) => {
        finishSave = resolve;
      }),
  );
  renderWithProviders(
    <MemoryRouter>
      <ShopPage />
    </MemoryRouter>,
  );
  const card = await screen.findByRole('textbox', { name: 'Card number' });
  fireEvent.change(card, { target: { value: '2222' } });
  fireEvent.click(screen.getAllByRole('button', { name: 'Save settings' })[1]);
  await waitFor(() => expect(card.hasAttribute('disabled')).toBe(true));
  expect(screen.getByRole('button', { name: 'Add plan' }).hasAttribute('disabled')).toBe(true);
  expect(screen.getByRole('button', { name: 'Remove' }).hasAttribute('disabled')).toBe(true);
  expect(screen.getByRole('spinbutton', { name: 'Traffic (GB)' }).hasAttribute('disabled')).toBe(
    true,
  );
  finishSave(new Msg(true, 'Saved'));
  await waitFor(() => expect(card.hasAttribute('disabled')).toBe(false));
});
