import { useMemo, useState } from 'react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { Alert, Button, Card, Skeleton, Space, Tag, Typography, theme } from 'antd';
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  DashboardOutlined,
  ReloadOutlined,
  WarningOutlined,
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
const EMPTY_HISTORY: SpeedSample[] = [];

async function apiGet<T>(url: string): Promise<T> {
  const msg = await HttpUtil.get<T>(url, undefined, { silent: true });
  if (!msg.success) throw new Error(msg.msg || 'Request failed');
  return msg.obj as T;
}

function formatPercent(value: number): string {
  if (!Number.isFinite(value)) return '0%';
  return `${value.toFixed(2)}%`;
}

function Ltr({ children }: { children: ReactNode }) {
  return (
    <span className="tunnel-ltr" dir="ltr">
      {children}
    </span>
  );
}

function Peak({ label }: { label: string }) {
  const { t } = useTranslation();
  return <span className="tunnel-peak">{t('pages.tunnel.peakValue', { value: label })}</span>;
}

function StatTile({ label, value, sub }: { label: string; value: ReactNode; sub?: ReactNode }) {
  return (
    <div className="tunnel-stat-tile">
      <div className="tunnel-stat-label" title={label}>
        {label}
      </div>
      <div className="tunnel-stat-value">
        <Ltr>{value}</Ltr>
      </div>
      {sub != null && <div className="tunnel-stat-sub">{sub}</div>}
    </div>
  );
}

function MetaItem({ label, value }: { label: string; value: ReactNode }) {
  return (
    <span className="tunnel-meta-item">
      <span className="tunnel-meta-label">{label}</span>
      <Ltr>
        <span className="tunnel-meta-value">{value}</span>
      </Ltr>
    </span>
  );
}

function HostMonitor({ host }: { host: HostMetrics }) {
  const { t } = useTranslation();
  const formatSpeed = useSpeedFormatter();
  const netSub = (
    <>
      {host.interface && (
        <>
          <Ltr>{host.interface}</Ltr>
          <span className="tunnel-sep" aria-hidden>
            ·
          </span>
        </>
      )}
      <Peak label={`${formatSpeed(host.peakRxSpeed)} / ${formatSpeed(host.peakTxSpeed)}`} />
    </>
  );
  return (
    <div className="tunnel-host-card">
      <div className="tunnel-section-title">{t('pages.tunnel.hostTitle')}</div>
      <div className="tunnel-host-grid">
        <StatTile
          label={t('pages.tunnel.hostCpu')}
          value={formatPercent(host.cpuPercent)}
          sub={<Peak label={formatPercent(host.peakCpuPercent)} />}
        />
        <StatTile
          label={t('pages.tunnel.hostMem')}
          value={`${SizeFormatter.sizeFormat(host.memUsed)} / ${SizeFormatter.sizeFormat(host.memTotal)}`}
          sub={<Peak label={formatPercent(host.peakMemPercent)} />}
        />
        <StatTile
          label={t('pages.tunnel.hostDisk')}
          value={`${SizeFormatter.sizeFormat(host.diskUsed)} / ${SizeFormatter.sizeFormat(host.diskTotal)}`}
          sub={<Peak label={formatPercent(host.peakDiskPercent)} />}
        />
        <StatTile
          label={t('pages.tunnel.hostNet')}
          value={
            <span className="tunnel-net">
              <span className="tunnel-net-part">
                <ArrowDownOutlined aria-hidden />
                {formatSpeed(host.rxSpeed)}
              </span>
              <span className="tunnel-net-part">
                <ArrowUpOutlined aria-hidden />
                {formatSpeed(host.txSpeed)}
              </span>
            </span>
          }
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
  const trafficKnown = tun.trafficAvailable || tun.trafficTotal > 0;
  const trafficValue = (value: number) => (trafficKnown ? SizeFormatter.sizeFormat(value) : '—');
  const speedValue = (value: number) =>
    tun.trafficAvailable || value > 0 ? formatSpeed(value) : '—';
  const downData = useMemo(() => history.map((sample) => sample.down), [history]);
  const upData = useMemo(() => history.map((sample) => sample.up), [history]);
  const labels = useMemo(
    () => history.map((sample) => dayjs(sample.t).format('HH:mm:ss')),
    [history],
  );
  const state = tun.state || (tun.active ? 'active' : 'inactive');
  const rawState = tun.rawState || (tun.rawActive ? 'active' : 'inactive');
  const ramPercent =
    host.memTotal > 0 ? `${((tun.memoryBytes / host.memTotal) * 100).toFixed(2)}%` : '';

  return (
    <div className="tunnel-monitor-card">
      <div className="tunnel-monitor-head">
        <div className="tunnel-identity">
          <span className="tunnel-name">{tun.name || tun.id}</span>
          {tun.name && <span className="tunnel-mono tunnel-id">{tun.id}</span>}
          {tun.role && <Tag className="tunnel-tag">{tun.role}</Tag>}
          {tun.transport && (
            <Tag color="blue" className="tunnel-tag">
              {tun.transport}
            </Tag>
          )}
          <Tag color={tun.active ? 'green' : 'default'} className="tunnel-tag">
            {state}
          </Tag>
          {tun.hasRaw && (
            <Tag color={tun.rawActive ? 'green' : 'default'} className="tunnel-tag">
              {`${t('pages.tunnel.rawService')}: ${rawState}`}
            </Tag>
          )}
        </div>
        <div className="tunnel-monitor-meta">
          <MetaItem
            label={t('pages.tunnel.tunnelUptime')}
            value={TimeFormatter.formatSecond(tun.uptimeSeconds)}
          />
          <MetaItem label={t('pages.tunnel.tunnelRestarts')} value={String(tun.restarts)} />
          <MetaItem label={t('pages.tunnel.tunnelTasks')} value={String(tun.tasks)} />
          {tun.proxiesKnown && (
            <MetaItem
              label={t('pages.tunnel.tunnelProxies')}
              value={`${tun.proxiesOnline}/${tun.proxiesTotal}`}
            />
          )}
        </div>
      </div>

      {tun.trafficAvailable ? (
        <div className="tunnel-chart-block">
          <div className="tunnel-chart-head">
            <div className="tunnel-chart-title">{t('pages.tunnel.speedChart')}</div>
            <div className="tunnel-chart-legend">
              <span className="tunnel-legend-item">
                <span
                  className="tunnel-legend-swatch"
                  style={{ background: downColor }}
                  aria-hidden
                />
                <span className="tunnel-legend-label">{t('pages.tunnel.liveDownload')}</span>
                <Ltr>
                  <span className="tunnel-legend-value">{speedValue(tun.downloadSpeed)}</span>
                </Ltr>
              </span>
              <span className="tunnel-legend-item">
                <span
                  className="tunnel-legend-swatch"
                  style={{ background: upColor }}
                  aria-hidden
                />
                <span className="tunnel-legend-label">{t('pages.tunnel.liveUpload')}</span>
                <Ltr>
                  <span className="tunnel-legend-value">{speedValue(tun.uploadSpeed)}</span>
                </Ltr>
              </span>
            </div>
          </div>
          <Sparkline
            data={downData}
            data2={upData}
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
      ) : (
        <div className="tunnel-chart-unavailable">
          <WarningOutlined aria-hidden />
          <span>{t('pages.tunnel.trafficUnavailable')}</span>
        </div>
      )}

      <div className="tunnel-stat-groups">
        <div className="tunnel-speed-grid">
          <StatTile label={t('pages.tunnel.liveDownload')} value={speedValue(tun.downloadSpeed)} />
          <StatTile label={t('pages.tunnel.liveUpload')} value={speedValue(tun.uploadSpeed)} />
          <StatTile
            label={t('pages.tunnel.peakDownload')}
            value={speedValue(tun.peakDownloadSpeed)}
          />
          <StatTile label={t('pages.tunnel.peakUpload')} value={speedValue(tun.peakUploadSpeed)} />
        </div>
        <div className="tunnel-stat-grid">
          <StatTile label={t('pages.tunnel.trafficIn')} value={trafficValue(tun.trafficIn)} />
          <StatTile label={t('pages.tunnel.trafficOut')} value={trafficValue(tun.trafficOut)} />
          <StatTile label={t('pages.tunnel.trafficTotal')} value={trafficValue(tun.trafficTotal)} />
          <StatTile
            label={t('pages.tunnel.cpuUsage')}
            value={formatPercent(tun.cpuPercent)}
            sub={<Peak label={formatPercent(tun.peakCpuPercent)} />}
          />
          <StatTile
            label={t('pages.tunnel.ramUsage')}
            value={SizeFormatter.sizeFormat(tun.memoryBytes)}
            sub={
              <>
                {ramPercent && (
                  <>
                    <Ltr>{ramPercent}</Ltr>
                    <span className="tunnel-sep" aria-hidden>
                      ·
                    </span>
                  </>
                )}
                <Peak label={SizeFormatter.sizeFormat(tun.peakMemoryBytes)} />
              </>
            }
          />
          <StatTile
            label={t('pages.tunnel.diskUsage')}
            value={SizeFormatter.sizeFormat(tun.diskBytes)}
            sub={<Peak label={SizeFormatter.sizeFormat(tun.peakDiskBytes)} />}
          />
        </div>
      </div>
    </div>
  );
}

function appendHistory(
  prev: Record<string, SpeedSample[]>,
  response: TunnelMetricsResponse,
): Record<string, SpeedSample[]> {
  if (!response.available) return prev;
  let changed = false;
  const next: Record<string, SpeedSample[]> = {};
  for (const tun of response.tunnels) {
    const old = prev[tun.id] ?? EMPTY_HISTORY;
    const last = old[old.length - 1];
    if (last && last.t >= response.sampledAt) {
      next[tun.id] = old;
      continue;
    }
    next[tun.id] = [
      ...old,
      { t: response.sampledAt, down: tun.downloadSpeed || 0, up: tun.uploadSpeed || 0 },
    ].slice(-SPEED_HISTORY_POINTS);
    changed = true;
  }
  if (Object.keys(prev).length !== Object.keys(next).length) changed = true;
  return changed ? next : prev;
}

export default function TunnelMonitor({ enabled }: { enabled: boolean }) {
  const { t } = useTranslation();
  const [history, setHistory] = useState<Record<string, SpeedSample[]>>({});
  const [refreshing, setRefreshing] = useState(false);

  const metricsQuery = useQuery({
    queryKey: METRICS_KEY,
    queryFn: async () => {
      const next = await apiGet<TunnelMetricsResponse>('/panel/api/tunnel/metrics');
      setHistory((prev) => appendHistory(prev, next));
      return next;
    },
    enabled,
    refetchInterval: enabled ? 2000 : false,
    refetchIntervalInBackground: false,
  });

  const data = metricsQuery.data;

  const refresh = async () => {
    setRefreshing(true);
    try {
      await metricsQuery.refetch();
    } finally {
      setRefreshing(false);
    }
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
            loading={refreshing}
            disabled={!enabled}
            aria-label={t('pages.tunnel.refresh')}
            title={t('pages.tunnel.refresh')}
            onClick={() => void refresh()}
          />
        </Space>
      }
    >
      <div className="tunnel-monitor-body">
        {metricsQuery.isError && (
          <Alert
            type="error"
            showIcon
            title={
              metricsQuery.error instanceof Error && metricsQuery.error.message
                ? metricsQuery.error.message
                : t('somethingWentWrong')
            }
          />
        )}
        {!data && metricsQuery.isLoading && <Skeleton active paragraph={{ rows: 3 }} />}
        {data && !data.available && (
          <Alert
            type="warning"
            showIcon
            title={t('pages.tunnel.unavailable')}
            description={data.reason}
          />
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
              <div className="tunnel-monitor-list">
                {data.tunnels.map((tun) => (
                  <TunnelMonitorCard
                    key={tun.id}
                    tun={tun}
                    host={data.host}
                    history={history[tun.id] ?? EMPTY_HISTORY}
                  />
                ))}
              </div>
            )}
          </>
        )}
      </div>
    </Card>
  );
}
