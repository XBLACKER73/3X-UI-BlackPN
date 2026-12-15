import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  Button,
  Card,
  ConfigProvider,
  Form,
  Input,
  InputNumber,
  Layout,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import {
  ApiOutlined,
  DeleteOutlined,
  LinkOutlined,
  PlayCircleOutlined,
  PoweroffOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SyncOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';

import AppSidebar from '@/layouts/AppSidebar';
import { useTheme } from '@/hooks/useTheme';
import { HttpUtil } from '@/utils';
import TunnelMonitor from './TunnelMonitor';
import './TunnelPage.css';

interface TunnelJob {
  id: string;
  action: string;
  running: boolean;
  success: boolean;
  message: string;
  log: string;
  startedAt: number;
  finishedAt?: number;
}

interface TunnelStatus {
  available: boolean;
  reason?: string;
  installed: boolean;
  engineReady: boolean;
  localIp?: string;
  busy: boolean;
  activeJob?: TunnelJob | null;
}

interface TunnelRow {
  id: string;
  name: string;
  role: string;
  transport: string;
  port: string;
  ports: string;
  active: string;
}

interface SSHTestResult {
  ok: boolean;
  output: string;
  arch?: string;
  cores?: number;
  ramMb?: number;
  os?: string;
  hasOvertun: boolean;
}

interface ActionResult {
  success: boolean;
  output: string;
}

interface DeployFormValues {
  iranIp: string;
  kharejIp?: string;
  sshPort?: number;
  sshUser?: string;
  sshPass: string;
  name?: string;
  method: string;
  mode: string;
  tport?: string;
  ports: string;
  udp?: boolean;
  domain?: string;
  autoShield?: boolean;
  autoIpLock?: boolean;
}

const TUNNEL_KEY = ['panel', 'tunnel'] as const;
const JSON_HEADERS = { 'Content-Type': 'application/json' };

async function apiGet<T>(url: string): Promise<T> {
  const msg = await HttpUtil.get<T>(url, undefined, { silent: true });
  if (!msg.success) throw new Error(msg.msg || 'Request failed');
  return msg.obj as T;
}

async function apiPost<T>(url: string, body?: unknown): Promise<T> {
  const msg = await HttpUtil.post<T>(url, body, { silent: true, headers: JSON_HEADERS });
  if (!msg.success) throw new Error(msg.msg || 'Request failed');
  return msg.obj as T;
}

function errorText(error: unknown, fallback: string): string {
  return error instanceof Error && error.message ? error.message : fallback;
}

export default function TunnelPage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const queryClient = useQueryClient();
  const [messageApi, contextHolder] = message.useMessage();
  const [form] = Form.useForm<DeployFormValues>();
  const [testing, setTesting] = useState(false);
  const [deploying, setDeploying] = useState(false);
  const [installing, setInstalling] = useState(false);
  const [sshResult, setSshResult] = useState<SSHTestResult | null>(null);
  const [sshError, setSshError] = useState('');
  const [actionBusy, setActionBusy] = useState<string | null>(null);
  const [jobId, setJobId] = useState<string | null>(null);
  const [modeValue, setModeValue] = useState<'medium' | 'turbo' | 'advanced'>('advanced');
  const [spoofSni, setSpoofSni] = useState('www.aparat.com');

  const statusQuery = useQuery({
    queryKey: [...TUNNEL_KEY, 'status'],
    queryFn: () => apiGet<TunnelStatus>('/panel/api/tunnel/status'),
  });

  const status = statusQuery.data;
  const available = status?.available === true;

  const listQuery = useQuery({
    queryKey: [...TUNNEL_KEY, 'list'],
    queryFn: () => apiGet<TunnelRow[]>('/panel/api/tunnel/list'),
    enabled: available,
  });

  const activeJobId = jobId ?? (status?.activeJob?.running ? status.activeJob.id : null);

  const jobQuery = useQuery({
    queryKey: [...TUNNEL_KEY, 'job', activeJobId],
    queryFn: () =>
      apiGet<TunnelJob>(`/panel/api/tunnel/job/${encodeURIComponent(activeJobId as string)}`),
    enabled: activeJobId !== null,
    refetchInterval: (query) => (query.state.data?.running ? 1500 : false),
  });

  const job = jobQuery.data;

  const jobRunning = job?.running ?? false;
  const jobFinishedAt = job?.finishedAt ?? 0;
  useEffect(() => {
    if (!jobRunning && jobFinishedAt) {
      void queryClient.invalidateQueries({ queryKey: TUNNEL_KEY });
    }
  }, [jobRunning, jobFinishedAt, queryClient]);

  const pageClass = useMemo(() => {
    const classes = ['tunnel-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const methodOptions = useMemo(
    () => [
      { value: 'auto', label: t('pages.tunnel.methodAuto') },
      { value: 'spoof-auto', label: t('pages.tunnel.methodSpoofAuto') },
      { value: 'faketcp', label: t('pages.tunnel.methodFakeTcp') },
      { value: 'icmp', label: t('pages.tunnel.methodIcmp') },
      { value: 'wss', label: t('pages.tunnel.methodWss') },
      { value: 'tls', label: t('pages.tunnel.methodTls') },
      { value: 'stealth', label: t('pages.tunnel.methodStealth') },
    ],
    [t],
  );

  const modeOptions = useMemo(
    () => [
      { value: 'medium', label: t('pages.tunnel.modeMedium') },
      { value: 'turbo', label: t('pages.tunnel.modeTurbo') },
      { value: 'advanced', label: t('pages.tunnel.modeAdvanced') },
    ],
    [t],
  );

  const installEngine = async () => {
    setInstalling(true);
    try {
      await apiPost('/panel/api/tunnel/install');
      messageApi.success(t('pages.tunnel.installDone'));
      await queryClient.invalidateQueries({ queryKey: TUNNEL_KEY });
    } catch (error) {
      messageApi.error(errorText(error, t('pages.tunnel.actionFailed')));
    } finally {
      setInstalling(false);
    }
  };

  const testSsh = async () => {
    setSshError('');
    setSshResult(null);
    let values: Partial<DeployFormValues>;
    try {
      values = await form.validateFields(['iranIp', 'sshPort', 'sshUser', 'sshPass']);
    } catch {
      return;
    }
    setTesting(true);
    try {
      const result = await apiPost<SSHTestResult>('/panel/api/tunnel/test-ssh', {
        remoteIp: values.iranIp,
        sshPort: values.sshPort || 22,
        sshUser: values.sshUser || 'root',
        sshPass: values.sshPass,
      });
      setSshResult(result);
      if (result.ok) messageApi.success(t('pages.tunnel.sshOk'));
      else messageApi.error(result.output || t('pages.tunnel.actionFailed'));
    } catch (error) {
      const text = errorText(error, t('somethingWentWrong'));
      setSshError(text);
      messageApi.error(text);
    } finally {
      setTesting(false);
    }
  };

  const deploy = async () => {
    let values: DeployFormValues;
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    setDeploying(true);
    try {
      const created = await apiPost<TunnelJob>('/panel/api/tunnel/deploy', {
        iranIp: values.iranIp,
        kharejIp: values.kharejIp || '',
        sshPort: values.sshPort || 22,
        sshUser: values.sshUser || 'root',
        sshPass: values.sshPass,
        name: values.name || '',
        method: values.method,
        mode: values.mode,
        tport: values.tport || 'auto',
        ports: values.ports,
        udp: Boolean(values.udp),
        domain: values.domain || '',
        autoShield: values.autoShield !== false,
        autoIpLock: Boolean(values.autoIpLock),
      });
      setJobId(created.id);
      messageApi.success(t('pages.tunnel.deployStarted'));
      await queryClient.invalidateQueries({ queryKey: TUNNEL_KEY });
    } catch (error) {
      messageApi.error(errorText(error, t('somethingWentWrong')));
    } finally {
      setDeploying(false);
    }
  };

  const runAction = async (body: { id?: string; action: string; value?: string }) => {
    setActionBusy(`${body.action}:${body.id ?? ''}`);
    try {
      const result = await apiPost<ActionResult>('/panel/api/tunnel/action', body);
      if (result.success) {
        messageApi.success(result.output || t('pages.tunnel.actionDone'));
        await queryClient.invalidateQueries({ queryKey: [...TUNNEL_KEY, 'list'] });
        await queryClient.invalidateQueries({ queryKey: [...TUNNEL_KEY, 'status'] });
      } else {
        messageApi.error(result.output || t('pages.tunnel.actionFailed'));
      }
    } catch (error) {
      messageApi.error(errorText(error, t('pages.tunnel.actionFailed')));
    } finally {
      setActionBusy(null);
    }
  };

  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: TUNNEL_KEY });
  };

  const columns = [
    {
      title: t('pages.tunnel.colName'),
      key: 'name',
      render: (_: unknown, row: TunnelRow) => (
        <Space orientation="vertical" size={0}>
          <Typography.Text strong>{row.name || row.id}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {row.id}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: t('pages.tunnel.colRole'),
      dataIndex: 'role',
      width: 100,
      render: (value: string) => <Tag>{value}</Tag>,
    },
    {
      title: t('pages.tunnel.colTransport'),
      dataIndex: 'transport',
      width: 110,
      render: (value: string) => <Tag color="blue">{value}</Tag>,
    },
    {
      title: t('pages.tunnel.colPort'),
      dataIndex: 'port',
      width: 80,
    },
    {
      title: t('pages.tunnel.colPorts'),
      dataIndex: 'ports',
      width: 150,
    },
    {
      title: t('pages.tunnel.colStatus'),
      dataIndex: 'active',
      width: 100,
      render: (value: string) => (
        <Tag color={value === 'active' ? 'green' : 'default'}>{value}</Tag>
      ),
    },
    {
      title: t('pages.tunnel.colActions'),
      key: 'actions',
      width: 300,
      render: (_: unknown, row: TunnelRow) => (
        <Space size="small" wrap>
          <Button
            size="small"
            icon={<PlayCircleOutlined aria-hidden />}
            loading={actionBusy === `start:${row.id}`}
            onClick={() => void runAction({ id: row.id, action: 'start' })}
          >
            {t('pages.tunnel.start')}
          </Button>
          <Button
            size="small"
            icon={<PoweroffOutlined aria-hidden />}
            loading={actionBusy === `stop:${row.id}`}
            onClick={() => void runAction({ id: row.id, action: 'stop' })}
          >
            {t('pages.tunnel.stop')}
          </Button>
          <Button
            size="small"
            icon={<SyncOutlined aria-hidden />}
            loading={actionBusy === `restart:${row.id}`}
            onClick={() => void runAction({ id: row.id, action: 'restart' })}
          >
            {t('pages.tunnel.restart')}
          </Button>
          <Popconfirm
            title={t('pages.tunnel.removeConfirm')}
            okText={t('pages.tunnel.remove')}
            cancelText={t('cancel')}
            onConfirm={() => void runAction({ id: row.id, action: 'remove' })}
          >
            <Button
              size="small"
              danger
              icon={<DeleteOutlined aria-hidden />}
              loading={actionBusy === `remove:${row.id}`}
            >
              {t('pages.tunnel.remove')}
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {contextHolder}
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
              <Card
                size="small"
                title={
                  <Space>
                    <LinkOutlined aria-hidden />
                    {t('pages.tunnel.title')}
                  </Space>
                }
                extra={
                  <Button
                    icon={<ReloadOutlined aria-hidden />}
                    loading={statusQuery.isFetching}
                    aria-label={t('pages.tunnel.refresh')}
                    title={t('pages.tunnel.refresh')}
                    onClick={refresh}
                  />
                }
              >
                <Space orientation="vertical" size="small" style={{ width: '100%' }}>
                  <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
                    {t('pages.tunnel.hint')}
                  </Typography.Paragraph>
                  {statusQuery.isError && (
                    <Alert
                      type="error"
                      showIcon
                      message={errorText(statusQuery.error, t('somethingWentWrong'))}
                    />
                  )}
                  {status && !status.available && (
                    <Alert
                      type="warning"
                      showIcon
                      message={t('pages.tunnel.unavailable')}
                      description={status.reason}
                    />
                  )}
                  {status && status.available && (
                    <Alert
                      type={status.installed && status.engineReady ? 'success' : 'info'}
                      showIcon
                      message={
                        status.installed && status.engineReady
                          ? t('pages.tunnel.engineInstalled')
                          : t('pages.tunnel.engineMissing')
                      }
                      description={
                        status.localIp
                          ? `${t('pages.tunnel.localIp')}: ${status.localIp}`
                          : undefined
                      }
                      action={
                        !status.installed || !status.engineReady ? (
                          <Button
                            size="small"
                            loading={installing}
                            onClick={() => void installEngine()}
                          >
                            {t('pages.tunnel.installEngine')}
                          </Button>
                        ) : undefined
                      }
                    />
                  )}
                </Space>
              </Card>

              <Card size="small" title={t('pages.tunnel.newTunnel')}>
                <Form<DeployFormValues>
                  form={form}
                  layout="vertical"
                  disabled={!available}
                  initialValues={{
                    method: 'auto',
                    mode: 'advanced',
                    sshPort: 22,
                    sshUser: 'root',
                    tport: 'auto',
                    udp: false,
                    autoShield: true,
                    autoIpLock: false,
                  }}
                >
                  <div className="tunnel-grid">
                    <Form.Item name="iranIp" label={t('pages.tunnel.iranIp')} required>
                      <Input placeholder="1.2.3.4" autoComplete="off" />
                    </Form.Item>
                    <Form.Item
                      name="kharejIp"
                      label={t('pages.tunnel.kharejIp')}
                      extra={t('pages.tunnel.kharejIpHelp')}
                    >
                      <Input placeholder={status?.localIp || ''} autoComplete="off" />
                    </Form.Item>
                    <Form.Item name="sshPort" label={t('pages.tunnel.sshPort')}>
                      <InputNumber min={1} max={65535} style={{ width: '100%' }} />
                    </Form.Item>
                    <Form.Item name="sshUser" label={t('pages.tunnel.sshUser')}>
                      <Input autoComplete="off" />
                    </Form.Item>
                    <Form.Item name="sshPass" label={t('pages.tunnel.sshPass')} required>
                      <Input.Password autoComplete="new-password" />
                    </Form.Item>
                    <Form.Item name="name" label={t('pages.tunnel.name')}>
                      <Input maxLength={24} placeholder="bpn-tunnel" autoComplete="off" />
                    </Form.Item>
                    <Form.Item name="method" label={t('pages.tunnel.method')}>
                      <Select options={methodOptions} />
                    </Form.Item>
                    <Form.Item name="mode" label={t('pages.tunnel.mode')}>
                      <Select options={modeOptions} />
                    </Form.Item>
                    <Form.Item
                      name="tport"
                      label={t('pages.tunnel.tunnelPort')}
                      extra={t('pages.tunnel.tunnelPortHelp')}
                    >
                      <Input placeholder="auto" autoComplete="off" />
                    </Form.Item>
                    <Form.Item
                      name="ports"
                      label={t('pages.tunnel.ports')}
                      extra={t('pages.tunnel.portsHelp')}
                      required
                    >
                      <Input placeholder="2022,2053" autoComplete="off" />
                    </Form.Item>
                    <Form.Item
                      name="domain"
                      label={t('pages.tunnel.domain')}
                      extra={t('pages.tunnel.domainHelp')}
                    >
                      <Input placeholder="tunnel.example.com" autoComplete="off" />
                    </Form.Item>
                    <Form.Item name="udp" label={t('pages.tunnel.udp')} valuePropName="checked">
                      <Switch />
                    </Form.Item>
                    <Form.Item
                      name="autoShield"
                      label={t('pages.tunnel.autoShield')}
                      valuePropName="checked"
                    >
                      <Switch />
                    </Form.Item>
                    <Form.Item
                      name="autoIpLock"
                      label={t('pages.tunnel.autoIpLock')}
                      valuePropName="checked"
                    >
                      <Switch />
                    </Form.Item>
                  </div>

                  <Space orientation="vertical" size="small" style={{ width: '100%' }}>
                    <Space wrap>
                      <Button
                        icon={<ApiOutlined aria-hidden />}
                        loading={testing}
                        disabled={!available}
                        onClick={() => void testSsh()}
                      >
                        {t('pages.tunnel.testSsh')}
                      </Button>
                      <Button
                        type="primary"
                        icon={<ThunderboltOutlined aria-hidden />}
                        loading={deploying}
                        disabled={!available || status?.busy}
                        onClick={() => void deploy()}
                      >
                        {t('pages.tunnel.deploy')}
                      </Button>
                    </Space>
                    {sshError && <Alert type="error" showIcon message={sshError} />}
                    {sshResult && (
                      <Alert
                        type={sshResult.ok ? 'success' : 'error'}
                        showIcon
                        message={
                          sshResult.ok ? t('pages.tunnel.sshOk') : t('pages.tunnel.actionFailed')
                        }
                        description={
                          <span style={{ whiteSpace: 'pre-wrap' }}>{sshResult.output}</span>
                        }
                      />
                    )}
                  </Space>
                </Form>
              </Card>

              {job && (
                <Card
                  size="small"
                  title={t('pages.tunnel.jobLog')}
                  extra={
                    <Tag color={job.running ? 'processing' : job.success ? 'success' : 'error'}>
                      {job.running
                        ? t('pages.tunnel.deploying')
                        : job.success
                          ? t('pages.tunnel.jobDone')
                          : t('pages.tunnel.jobFailed')}
                    </Tag>
                  }
                >
                  <Space orientation="vertical" size="small" style={{ width: '100%' }}>
                    <Typography.Text
                      type={job.running ? undefined : job.success ? 'success' : 'danger'}
                    >
                      {job.message}
                    </Typography.Text>
                    {job.log && <pre className="tunnel-log">{job.log}</pre>}
                  </Space>
                </Card>
              )}

              <Card
                size="small"
                title={
                  <Space>
                    <SafetyCertificateOutlined aria-hidden />
                    {t('pages.tunnel.tunnelsTitle')}
                  </Space>
                }
                extra={
                  <Button
                    icon={<ReloadOutlined aria-hidden />}
                    loading={listQuery.isFetching}
                    aria-label={t('pages.tunnel.refresh')}
                    title={t('pages.tunnel.refresh')}
                    onClick={refresh}
                  />
                }
              >
                <Space wrap style={{ marginBottom: 12 }}>
                  <Select
                    aria-label={t('pages.tunnel.speedMode')}
                    value={modeValue}
                    onChange={setModeValue}
                    style={{ width: 150 }}
                    options={modeOptions}
                  />
                  <Button
                    loading={actionBusy === 'mode:'}
                    disabled={!available}
                    onClick={() => void runAction({ action: 'mode', value: modeValue })}
                  >
                    {t('pages.tunnel.applyMode')}
                  </Button>
                  <Input
                    aria-label={t('pages.tunnel.spoofSni')}
                    placeholder={t('pages.tunnel.spoofSni')}
                    value={spoofSni}
                    onChange={(event) => setSpoofSni(event.target.value)}
                    style={{ width: 190 }}
                  />
                  <Button
                    loading={actionBusy === 'spoofOn:'}
                    disabled={!available}
                    onClick={() => void runAction({ action: 'spoofOn', value: spoofSni })}
                  >
                    {t('pages.tunnel.spoofOn')}
                  </Button>
                  <Button
                    loading={actionBusy === 'spoofOff:'}
                    disabled={!available}
                    onClick={() => void runAction({ action: 'spoofOff' })}
                  >
                    {t('pages.tunnel.spoofOff')}
                  </Button>
                </Space>
                {listQuery.isError && (
                  <Alert
                    type="error"
                    showIcon
                    style={{ marginBottom: 12 }}
                    message={errorText(listQuery.error, t('somethingWentWrong'))}
                  />
                )}
                <Table<TunnelRow>
                  rowKey="id"
                  size="small"
                  columns={columns}
                  dataSource={listQuery.data ?? []}
                  loading={available && listQuery.isFetching}
                  pagination={false}
                  scroll={{ x: 1020 }}
                  locale={{ emptyText: t('pages.tunnel.noTunnels') }}
                />
              </Card>

              {available && status?.installed && <TunnelMonitor enabled />}
            </Space>
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}
