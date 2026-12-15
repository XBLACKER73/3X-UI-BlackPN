import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { Alert, Button, Card, Skeleton, Space, Tag, Typography, theme } from 'antd';
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  DashboardOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import dayjs from 'dayjs';

import { Sparkline } from '@/components/viz';
import { useSpeedFormatter } from '@/hooks/useSpeedUnit';
import { HttpUtil, SizeFormatter, TimeFormatter } from '@/utils';

export interface HostMetrics {
  cpuPercent: number;
  peakCpuPercent: number;
  cpuCores: number;
  load1: number;
  load5: number;
  load15: number;
  memTotal: number;
  memUsed: number;
  memPercent: number;
  peakMemPercent: number;
  diskTotal: number;
  diskUsed: number;
  diskPercent: number;
  peakDiskPercent: number;
  rxSpeed: number;
  txSpeed: number;
  peakRxSpeed: number;
  peakTxSpeed: number;
  rxTotal: number;
  txTotal: number;
  interface?: string;
  uptimeSeconds: number;
}

export interface TunnelMetrics {
  id: string;
  name?: string;
  role?: string;
  transport?: string;
  port?: string;
  ports?: string;
  state?: string;
  active: boolean;
  hasRaw: boolean;
  rawState?: string;
  rawActive: boolean;
  mainPid: number;
  uptimeSeconds: number;
  restarts: number;
  tasks: number;
  downloadSpeed: number;
  uploadSpeed: number;
  peakDownloadSpeed: number;
  peakUploadSpeed: number;
  trafficIn: number;
  trafficOut: number;
  trafficTotal: number;
  trafficAvailable: boolean;
  cpuPercent: number;
  peakCpuPercent: number;
  memoryBytes: number;
  peakMemoryBytes: number;
  diskBytes: number;
  peakDiskBytes: number;
  proxiesKnown: boolean;
  proxiesOnline: number;
  proxiesTotal: number;
}

interface TunnelMetricsResponse {
  available: boolean;
  reason?: string;
  sampledAt: number;
  since?: number;
  host: HostMetrics;
  tunnels: TunnelMetrics[];
}

interface SpeedSample {
  t: number;
  down: number;
  up: number;
}

const METRICS_KEY = ['panel', 'tunnel', 'metrics'] as const;
const SPEED_HISTORY_POINTS = 90;

async function apiGet<T>(url: string): Promise<T> {
  const msg = await HttpUtil.get<T>(url, undefined, { silent: true });
  if (!msg.success) throw new Error(msg.msg || 'Request failed');
  return msg.obj as T;
}

function formatPercent(value: number): string {
  if (!Number.isFinite(value)) return '0%';
  return `${value.toFixed(2)}%`;
}

function StatTile({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <div className="tunnel-stat-tile">
      <div className="tunnel-stat-label">{label}</div>
      <div className="tunnel-stat-value">{value}</div>
      {sub && <div className="tunnel-stat-sub">{sub}</div>}
    </div>
  );
}

function HostMonitor({ host }: { host: HostMetrics }) {
  const { t } = useTranslation();
  const formatSpeed = useSpeedFormatter();
  const peak = (value: string) => t('pages.tunnel.peakValue', { value });
  const netSub = host.interface
    ? `${host.interface} · ${peak(`${formatSpeed(host.peakRxSpeed)} / ${formatSpeed(host.peakTxSpeed)}`)}`
    : peak(`${formatSpeed(host.peakRxSpeed)} / ${formatSpeed(host.peakTxSpeed)}`);
  return (
    <div className="tunnel-host-card">
      <Typography.Text strong className="tunnel-host-title">
        {t('pages.tunnel.hostTitle')}
      </Typography.Text>
      <div className="tunnel-host-grid">
        <StatTile
          label={t('pages.tunnel.hostCpu')}
          value={formatPercent(host.cpuPercent)}
          sub={peak(formatPercent(host.peakCpuPercent))}
        />
        <StatTile
          label={t('pages.tunnel.hostMem')}
          value={`${SizeFormatter.sizeFormat(host.memUsed)} / ${SizeFormatter.sizeFormat(host.memTotal)}`}
          sub={peak(formatPercent(host.peakMemPercent))}
        />
        <StatTile
          label={t('pages.tunnel.hostDisk')}
          value={`${SizeFormatter.sizeFormat(host.diskUsed)} / ${SizeFormatter.sizeFormat(host.diskTotal)}`}
          sub={peak(formatPercent(host.peakDiskPercent))}
        />
        <StatTile
          label={t('pages.tunnel.hostNet')}
          value={`↓ ${formatSpeed(host.rxSpeed)} · ↑ ${formatSpeed(host.txSpeed)}`}
          sub={netSub}
        />
        <StatTile
          label={t('pages.tunnel.hostLoad')}
          value={`${host.load1.toFixed(2)} / ${host.load5.toFixed(2)} / ${host.load15.toFixed(2)}`}
        />
        <StatTile
          label={t('pages.tunnel.hostUptime')}
          value={TimeFormatter.formatSecond(host.uptimeSeconds)}
        />
      </div>
    </div>
  );
}

function TunnelMonitorCard({
  tun,
  history,
  host,
}: {
  tun: TunnelMetrics;
  history: SpeedSample[];
  host: HostMetrics;
}) {
  const { t } = useTranslation();
  const { token } = theme.useToken();
  const formatSpeed = useSpeedFormatter();
  const downColor = token.colorInfo;
  const upColor = token.colorWarning;
  const peak = (value: string) => t('pages.tunnel.peakValue', { value });
  const trafficKnown = tun.trafficAvailable || tun.trafficTotal > 0;
  const trafficValue = (value: number) =>
    trafficKnown ? SizeFormatter.sizeFormat(value) : '—';
  const speedValue = (value: number) =>
    tun.trafficAvailable || value > 0 ? formatSpeed(value) : '—';
  const labels = history.map((sample) => dayjs(sample.t).format('HH:mm:ss'));
  const showChart = history.length > 0;

  return (
    <div className="tunnel-monitor-card">
      <div className="tunnel-monitor-head">
        <Space wrap size="small">
          <Typography.Text strong>{tun.name || tun.id}</Typography.Text>
          <Typography.Text type="secondary" className="tunnel-mono">
            {tun.id}
          </Typography.Text>
          {tun.role && <Tag>{tun.role}</Tag>}
          {tun.transport && <Tag color="blue">{tun.transport}</Tag>}
          <Tag color={tun.active ? 'green' : 'default'}>
            {tun.state || (tun.active ? 'active' : 'inactive')}
          </Tag>
          {tun.hasRaw && (
            <Tag color={tun.rawActive ? 'green' : 'default'}>
              {`${t('pages.tunnel.rawService')}: ${tun.rawState || (tun.rawActive ? 'active' : 'inactive')}`}
            </Tag>
          )}
        </Space>
        <Space wrap size="small" className="tunnel-monitor-meta">
          <Typography.Text type="secondary">
            {`${t('pages.tunnel.tunnelUptime')}: ${TimeFormatter.formatSecond(tun.uptimeSeconds)}`}
          </Typography.Text>
          <Typography.Text type="secondary">
            {`${t('pages.tunnel.tunnelRestarts')}: ${tun.restarts}`}
          </Typography.Text>
          <Typography.Text type="secondary">
            {`${t('pages.tunnel.tunnelTasks')}: ${tun.tasks}`}
          </Typography.Text>
          {tun.proxiesKnown && (
            <Typography.Text type="secondary">
              {`${t('pages.tunnel.tunnelProxies')}: ${tun.proxiesOnline}/${tun.proxiesTotal}`}
            </Typography.Text>
          )}
        </Space>
      </div>

      {!tun.trafficAvailable && (
        <Typography.Text type="warning" className="tunnel-traffic-warning">
          {t('pages.tunnel.trafficUnavailable')}
        </Typography.Text>
      )}

      {showChart && (
        <div className="tunnel-chart-block">
          <div className="tunnel-chart-title">{t('pages.tunnel.speedChart')}</div>
          <div className="tunnel-chart-head">
            <span style={{ color: downColor }}>
              <ArrowDownOutlined aria-hidden /> {t('pages.tunnel.liveDownload')}:{' '}
              {speedValue(tun.downloadSpeed)}
            </span>
            <span style={{ color: upColor }}>
              <ArrowUpOutlined aria-hidden /> {t('pages.tunnel.liveUpload')}:{' '}
              {speedValue(tun.uploadSpeed)}
            </span>
          </div>
          <Sparkline
            data={history.map((sample) => sample.down)}
            data2={history.map((sample) => sample.up)}
            labels={labels}
            height={96}
            strokeWidth={1.75}
            fillOpacity={0.2}
            showTooltip
            showLegend={false}
            valueMax={null}
            stroke={downColor}
            stroke2={upColor}
            name1={t('pages.tunnel.liveDownload')}
            name2={t('pages.tunnel.liveUpload')}
            yFormatter={formatSpeed}
            tooltipFormatter={formatSpeed}
            maxPoints={SPEED_HISTORY_POINTS}
          />
        </div>
      )}

      <div className="tunnel-stat-grid">
        <StatTile
          label={t('pages.tunnel.liveDownload')}
          value={speedValue(tun.downloadSpeed)}
        />
        <StatTile label={t('pages.tunnel.liveUpload')} value={speedValue(tun.uploadSpeed)} />
        <StatTile
          label={t('pages.tunnel.peakDownload')}
          value={speedValue(tun.peakDownloadSpeed)}
        />
        <StatTile label={t('pages.tunnel.peakUpload')} value={speedValue(tun.peakUploadSpeed)} />
        <StatTile
          label={t('pages.tunnel.trafficIn')}
          value={trafficValue(tun.trafficIn)}
        />
        <StatTile
          label={t('pages.tunnel.trafficOut')}
          value={trafficValue(tun.trafficOut)}
        />
        <StatTile
          label={t('pages.tunnel.trafficTotal')}
          value={trafficValue(tun.trafficTotal)}
        />
        <StatTile
          label={t('pages.tunnel.cpuUsage')}
          value={formatPercent(tun.cpuPercent)}
          sub={peak(formatPercent(tun.peakCpuPercent))}
        />
        <StatTile
          label={t('pages.tunnel.ramUsage')}
          value={SizeFormatter.sizeFormat(tun.memoryBytes)}
          sub={`${host.memTotal > 0 ? `${((tun.memoryBytes / host.memTotal) * 100).toFixed(2)}% · ` : ''}${peak(SizeFormatter.sizeFormat(tun.peakMemoryBytes))}`}
        />
        <StatTile
          label={t('pages.tunnel.diskUsage')}
          value={SizeFormatter.sizeFormat(tun.diskBytes)}
          sub={peak(SizeFormatter.sizeFormat(tun.peakDiskBytes))}
        />
      </div>
    </div>
  );
}

export default function TunnelMonitor({ enabled }: { enabled: boolean }) {
  const { t } = useTranslation();
  const [history, setHistory] = useState<Record<string, SpeedSample[]>>({});

  const metricsQuery = useQuery({
    queryKey: METRICS_KEY,
    queryFn: () => apiGet<TunnelMetricsResponse>('/panel/api/tunnel/metrics'),
    enabled,
    refetchInterval: enabled ? 2000 : false,
    refetchIntervalInBackground: false,
  });

  const data = metricsQuery.data;

  useEffect(() => {
    if (!data?.available) return;
    setHistory((prev) => {
      let changed = false;
      const next: Record<string, SpeedSample[]> = {};
      for (const tun of data.tunnels) {
        const old = prev[tun.id] ?? [];
        const last = old[old.length - 1];
        if (last && last.t >= data.sampledAt) {
          next[tun.id] = old;
          continue;
        }
        next[tun.id] = [
          ...old,
          { t: data.sampledAt, down: tun.downloadSpeed || 0, up: tun.uploadSpeed || 0 },
        ].slice(-SPEED_HISTORY_POINTS);
        changed = true;
      }
      if (Object.keys(prev).length !== Object.keys(next).length) changed = true;
      return changed ? next : prev;
    });
  }, [data]);

  const refresh = () => {
    void metricsQuery.refetch();
  };

  return (
    <Card
      size="small"
      title={
        <Space>
          <DashboardOutlined aria-hidden />
          {t('pages.tunnel.monitorTitle')}
        </Space>
      }
      extra={
        <Space size="small">
          {data && (
            <Typography.Text type="secondary" className="tunnel-last-update">
              {t('pages.tunnel.lastUpdate', {
                time: dayjs(data.sampledAt).format('HH:mm:ss'),
              })}
            </Typography.Text>
          )}
          <Button
            icon={<ReloadOutlined aria-hidden />}
            loading={metricsQuery.isFetching}
            disabled={!enabled}
            aria-label={t('pages.tunnel.refresh')}
            title={t('pages.tunnel.refresh')}
            onClick={refresh}
          />
        </Space>
      }
    >
      <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
        {metricsQuery.isError && (
          <Alert
            type="error"
            showIcon
            message={
              metricsQuery.error instanceof Error && metricsQuery.error.message
                ? metricsQuery.error.message
                : t('somethingWentWrong')
            }
          />
        )}
        {!data && metricsQuery.isLoading && <Skeleton active paragraph={{ rows: 3 }} />}
        {data && !data.available && (
          <Alert type="warning" showIcon message={t('pages.tunnel.unavailable')} description={data.reason} />
        )}
        {data?.available && (
          <>
            <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
              {t('pages.tunnel.monitorHint')}
            </Typography.Paragraph>
            <HostMonitor host={data.host} />
            {data.tunnels.length === 0 ? (
              <Typography.Text type="secondary">{t('pages.tunnel.noTunnels')}</Typography.Text>
            ) : (
              <div className="tunnel-monitor-grid">
                {data.tunnels.map((tun) => (
                  <TunnelMonitorCard
                    key={tun.id}
                    tun={tun}
                    host={data.host}
                    history={history[tun.id] ?? []}
                  />
                ))}
              </div>
            )}
          </>
        )}
      </Space>
    </Card>
  );
}
