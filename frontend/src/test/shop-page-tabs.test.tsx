import { act, fireEvent, screen } from '@testing-library/react';
import { MemoryRouter, useLocation } from 'react-router';
import { afterEach, describe, expect, it, vi } from 'vitest';

import ShopPage, { emptySettings } from '@/pages/shop/ShopPage';
import { HttpUtil, Msg } from '@/utils';
import { renderWithProviders } from './test-utils';

// The shop page reads five endpoints, so the mock is keyed on the URL instead
// of trying to stub the query layer.
function mockShop(settings: Partial<typeof emptySettings> = {}) {
  vi.spyOn(HttpUtil, 'get').mockImplementation(async (url: string) => {
    if (url.includes('/panel/api/shop/config')) {
      return new Msg(true, '', { ...emptySettings, enable: true, walletEnable: true, ...settings });
    }
    if (url.includes('/panel/api/shop/plans')) {
      return new Msg(true, '', [
        {
          id: 'plan-1',
          category: '',
          trafficGb: 30,
          days: 30,
          price: 120_000,
          disabled: false,
          stock: 0,
          perBuyer: 0,
        },
      ]);
    }
    if (url.includes('/panel/api/shop/orders')) {
      return new Msg(true, '', [
        {
          id: 7,
          tgUserId: 4242,
          planId: 'plan-1',
          planTitle: '30 GB',
          trafficGb: 30,
          days: 30,
          price: 120_000,
          status: 'pending',
          createdAt: 1_700_000_000_000,
        },
      ]);
    }
    if (url.includes('/panel/api/shop/stats')) {
      return new Msg(true, '', {
        orders: 1,
        pending: 1,
        approved: 0,
        rejected: 0,
        revenue: 0,
        plans: 1,
        activePlans: 1,
        categories: 0,
      });
    }
    if (url.includes('/panel/api/shop/discounts')) return new Msg(true, '', []);
    if (url.includes('/panel/api/inbounds/options')) return new Msg(true, '', []);
    return new Msg(true, '', null);
  });
  vi.spyOn(HttpUtil, 'post').mockImplementation(async () => new Msg(true, '', null));
}

function LocationProbe() {
  const location = useLocation();
  return <output data-testid="location">{location.search}</output>;
}

async function renderShop(entry = '/panel/shop') {
  renderWithProviders(
    <MemoryRouter initialEntries={[entry]}>
      <ShopPage />
      <LocationProbe />
    </MemoryRouter>,
  );
  await screen.findByRole('tab', { name: /Orders/ }, { timeout: 4000 });
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('shop page tabs', () => {
  it('offers one tab per section and opens the orders by default', async () => {
    mockShop();
    await renderShop();

    for (const name of ['Orders', 'Plans', 'Coupons', 'Wallet', 'Settings']) {
      expect(screen.getByRole('tab', { name: new RegExp(name) })).toBeTruthy();
    }
    expect(screen.getByRole('tab', { name: /Orders/ }).getAttribute('aria-selected')).toBe('true');
    // The orders section is the one on screen, so its table row is rendered and
    // the settings form is not.
    expect(screen.getByText('30 GB')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /save/i })).toBeNull();
  });

  it('switches section and keeps the choice in the address', async () => {
    mockShop();
    await renderShop();

    fireEvent.click(screen.getByRole('tab', { name: /Plans/ }));
    await act(async () => {});

    expect(screen.getByRole('tab', { name: /Plans/ }).getAttribute('aria-selected')).toBe('true');
    expect(screen.getByTestId('location').textContent).toContain('tab=plans');
    expect(screen.getByRole('button', { name: /add plan/i })).toBeTruthy();
    expect(screen.queryByRole('button', { name: /save/i })).toBeNull();
  });

  it('opens the section a link names', async () => {
    mockShop();
    await renderShop('/panel/shop?tab=settings');

    expect(screen.getByRole('button', { name: /save/i })).toBeTruthy();
  });

  it('drops the wallet tab while the wallet is off', async () => {
    mockShop({ walletEnable: false });
    await renderShop('/panel/shop?tab=wallet');

    expect(screen.queryByRole('tab', { name: /Wallet/ })).toBeNull();
    // A saved link falls back to the default section instead of an empty one.
    expect(screen.getByRole('tab', { name: /Orders/ }).getAttribute('aria-selected')).toBe('true');
    expect(screen.getByText('30 GB')).toBeTruthy();
  });
});
