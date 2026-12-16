import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';

import TunnelMonitor from '@/pages/tunnel/TunnelMonitor';
import { HttpUtil, Msg } from '@/utils';
import { renderWithProviders } from './test-utils';

vi.mock('react-i18next', () => ({ useTranslation: () => ({ t: (key: string) => key }) }));

const HOST = {
  cpuPercent: 10,
  peakCpuPercent: 20,
  cpuCores: 4,
  load1: 0.5,
  load5: 0.3,
  load15: 0.1,
  memTotal: 4000,
  memUsed: 2000,
  memPercent: 50,
  peakMemPercent: 60,
  diskTotal: 10000,
  diskUsed: 2500,
  diskPercent: 25,
  peakDiskPercent: 25,
  rxSpeed: 100,
  txSpeed: 50,
  peakRxSpeed: 100,
  peakTxSpeed: 50,
  rxTotal: 1000,
  txTotal: 500,
  interface: 'eth0',
  uptimeSeconds: 3600,
};

function metrics(iran: Record<string, unknown>) {
  return {
    available: true,
    sampledAt: 1_760_000_000_000,
    since: 1_759_990_000_000,
    iran,
    host: HOST,
    tunnels: [],
  };
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('tunnel monitor Iran connection', () => {
  it('asks for the Iran SSH login when monitoring is not configured', async () => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue(
      new Msg(true, '', metrics({ configured: false, reachable: false })),
    );
    renderWithProviders(<TunnelMonitor enabled />);

    expect(await screen.findByText('pages.tunnel.iranMonitorTitle')).not.toBeNull();
    expect(screen.queryByText('pages.tunnel.hostTitle')).toBeNull();
    expect(screen.getByText('pages.tunnel.monitorNotConfigured')).not.toBeNull();
    expect(screen.getByText('pages.tunnel.monitorConnect')).not.toBeNull();
    expect(screen.getByLabelText('pages.tunnel.iranIp')).not.toBeNull();
    expect(screen.getByLabelText('pages.tunnel.sshPass')).not.toBeNull();
  });

  it('installs the monitoring key and then samples the configured Iran server', async () => {
    let current = metrics({ configured: false, reachable: false });
    vi.spyOn(HttpUtil, 'get').mockImplementation(async () => new Msg(true, '', current));
    const post = vi.spyOn(HttpUtil, 'post').mockImplementation(async () => {
      current = metrics({
        configured: true,
        reachable: true,
        ip: '198.51.100.7',
        sshPort: 22,
        sshUser: 'root',
      });
      return new Msg(true, '', {
        ok: true,
        message: 'installed',
        iran: current.iran,
      });
    });
    renderWithProviders(<TunnelMonitor enabled />);
    await screen.findByText('pages.tunnel.monitorNotConfigured');

    fireEvent.change(screen.getByLabelText('pages.tunnel.iranIp'), {
      target: { value: '198.51.100.7' },
    });
    fireEvent.change(screen.getByLabelText('pages.tunnel.sshPass'), {
      target: { value: 'iran-secret' },
    });
    fireEvent.click(screen.getByText('pages.tunnel.monitorConnect'));

    await waitFor(() => expect(post).toHaveBeenCalledTimes(1));
    expect(post.mock.calls[0][0]).toBe('/panel/api/tunnel/monitor/connect');
    expect(post.mock.calls[0][1]).toEqual({
      iranIp: '198.51.100.7',
      sshPort: 22,
      sshUser: 'root',
      sshPass: 'iran-secret',
    });
    expect(await screen.findByText('root@198.51.100.7:22')).not.toBeNull();
    expect(screen.getByText('pages.tunnel.hostTitle')).not.toBeNull();
    expect(screen.queryByText('pages.tunnel.monitorNotConfigured')).toBeNull();
  });

  it('reports an unreachable Iran server without showing stale host metrics', async () => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue(
      new Msg(
        true,
        '',
        metrics({
          configured: true,
          reachable: false,
          ip: '198.51.100.7',
          sshPort: 2222,
          sshUser: 'monitor',
          error: 'ssh: connect to host 198.51.100.7 port 2222: Connection timed out',
        }),
      ),
    );
    renderWithProviders(<TunnelMonitor enabled />);

    expect(await screen.findByText('pages.tunnel.iranUnreachable')).not.toBeNull();
    expect(
      screen.getByText('ssh: connect to host 198.51.100.7 port 2222: Connection timed out'),
    ).not.toBeNull();
    expect(screen.getByText('pages.tunnel.monitorReconnect')).not.toBeNull();
    expect(screen.queryByText('pages.tunnel.hostTitle')).toBeNull();
  });
});
