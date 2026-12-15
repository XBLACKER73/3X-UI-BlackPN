import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  Button,
  Card,
  Col,
  Divider,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Row,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import {
  DeleteOutlined,
  HistoryOutlined,
  PlusOutlined,
  ReloadOutlined,
  SaveOutlined,
} from '@ant-design/icons';

import { HttpUtil } from '@/utils';
import {
  parseUsagePaygInvoices,
  parseUsagePaygSettings,
  parseUsagePaygSubscriptions,
  type PaygRate,
  type UsagePaygInvoice,
  type UsagePaygSettings,
  type UsagePaygSubscription,
} from '@/schemas/shop';

const paygUsageKeys = {
  settings: ['shop', 'paygUsage', 'settings'] as const,
  services: ['shop', 'paygUsage', 'services'] as const,
};

async function fetchPaygUsageSettings(): Promise<UsagePaygSettings> {
  const msg = await HttpUtil.get('/panel/api/shop/payg-usage', undefined, { silent: true });
  if (!msg.success) throw new Error(msg.msg || 'Failed to load usage PayG settings');
  return parseUsagePaygSettings(msg.obj);
}

async function fetchPaygUsageServices(): Promise<UsagePaygSubscription[]> {
  const msg = await HttpUtil.get('/panel/api/shop/payg-usage/subscriptions', undefined, {
    silent: true,
  });
  if (!msg.success) throw new Error(msg.msg || 'Failed to load usage PayG services');
  return parseUsagePaygSubscriptions(msg.obj);
}

async function fetchPaygUsageInvoices(serviceId: number): Promise<UsagePaygInvoice[]> {
  const msg = await HttpUtil.get(
    `/panel/api/shop/payg-usage/invoices?serviceId=${serviceId}`,
    undefined,
    { silent: true },
  );
  if (!msg.success) throw new Error(msg.msg || 'Failed to load usage PayG invoices');
  return parseUsagePaygInvoices(msg.obj);
}

function formatPrice(value: number): string {
  return new Intl.NumberFormat().format(value || 0);
}

function formatDate(value?: number): string {
  if (!value) return '';
  return new Date(value).toLocaleString();
}

function formatBytes(value: number): string {
  const bytes = Math.max(0, value || 0);
  if (bytes < 1024) return `${bytes} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let size = bytes / 1024;
  let unit = 0;
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024;
    unit += 1;
  }
  return `${size.toFixed(size >= 100 ? 0 : 2)} ${units[unit]}`;
}

const emptyRate = (): PaygRate => ({
  key: '',
  pricePerGb: 0,
  pricePerDay: 0,
  pricePerExtraUser: 0,
});

export default function ShopUsagePayg() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const [messageApi, contextHolder] = message.useMessage();
  const [editedDraft, setEditedDraft] = useState<UsagePaygSettings | null>(null);
  const [saving, setSaving] = useState(false);
  const [busyId, setBusyId] = useState<number | null>(null);
  const [invoiceService, setInvoiceService] = useState<UsagePaygSubscription | null>(null);
  const [invoices, setInvoices] = useState<UsagePaygInvoice[]>([]);
  const [invoicesLoading, setInvoicesLoading] = useState(false);

  const settingsQuery = useQuery({
    queryKey: paygUsageKeys.settings,
    queryFn: fetchPaygUsageSettings,
  });
  const servicesQuery = useQuery({
    queryKey: paygUsageKeys.services,
    queryFn: fetchPaygUsageServices,
  });

  const draft = editedDraft ?? settingsQuery.data ?? null;

  const patch = (changes: Partial<UsagePaygSettings>) => {
    setEditedDraft((prev) => {
      const base = prev ?? settingsQuery.data;
      return base ? { ...base, ...changes } : prev;
    });
  };

  const patchRate = (index: number, changes: Partial<PaygRate>) => {
    setEditedDraft((prev) => {
      const base = prev ?? settingsQuery.data;
      if (!base) return prev;
      const rates = base.rates.map((rate, i) => (i === index ? { ...rate, ...changes } : rate));
      return { ...base, rates };
    });
  };

  const addRate = () => {
    setEditedDraft((prev) => {
      const base = prev ?? settingsQuery.data;
      return base ? { ...base, rates: [...base.rates, emptyRate()] } : prev;
    });
  };

  const removeRate = (index: number) => {
    setEditedDraft((prev) => {
      const base = prev ?? settingsQuery.data;
      return base ? { ...base, rates: base.rates.filter((_, i) => i !== index) } : prev;
    });
  };

  const save = async () => {
    if (!draft) return;
    const invalid =
      !Number.isInteger(draft.maxServicesPerUser) ||
      draft.maxServicesPerUser < 1 ||
      draft.maxServicesPerUser > 1000 ||
      !Number.isInteger(draft.cycleSeconds) ||
      draft.cycleSeconds < 1 ||
      draft.cycleSeconds > 86400 ||
      !Number.isFinite(draft.lowBalanceThreshold) ||
      draft.lowBalanceThreshold < 0 ||
      draft.rates.some(
        (rate) =>
          !Number.isFinite(rate.pricePerGb) ||
          rate.pricePerGb < 0 ||
          !Number.isFinite(rate.pricePerDay) ||
          rate.pricePerDay < 0 ||
          !Number.isFinite(rate.pricePerExtraUser) ||
          rate.pricePerExtraUser < 0,
      );
    if (invalid) {
      messageApi.error(t('pages.shop.paygUsageInvalid'));
      return;
    }
    setSaving(true);
    try {
      const payload: UsagePaygSettings = {
        ...draft,
        panelServerId: draft.panelServerId.trim(),
        rates: draft.rates.map((rate) => ({
          ...rate,
          key: rate.key.trim(),
          title: rate.title?.trim() || undefined,
          panelServerId: rate.panelServerId?.trim() || undefined,
          groupName: rate.groupName?.trim() || undefined,
          inboundId: rate.inboundId && rate.inboundId > 0 ? rate.inboundId : undefined,
          pricePerGb: Math.trunc(rate.pricePerGb || 0),
          pricePerDay: Math.trunc(rate.pricePerDay || 0),
          pricePerExtraUser: Math.trunc(rate.pricePerExtraUser || 0),
        })),
      };
      const msg = await HttpUtil.post('/panel/api/shop/payg-usage', payload, {
        silent: true,
        headers: { 'Content-Type': 'application/json' },
      });
      if (!msg.success) {
        messageApi.error(msg.msg || t('somethingWentWrong'));
        return;
      }
      messageApi.success(t('pages.shop.paygUsageSaved'));
      setEditedDraft(null);
      await queryClient.invalidateQueries({ queryKey: paygUsageKeys.settings });
    } finally {
      setSaving(false);
    }
  };

  const setServiceStatus = async (service: UsagePaygSubscription, action: 'suspend' | 'resume') => {
    setBusyId(service.id);
    try {
      const msg = await HttpUtil.post(
        `/panel/api/shop/payg-usage/subscriptions/${service.id}/${action}`,
      );
      if (msg.success) {
        messageApi.success(msg.msg || t('pages.shop.toasts.save'));
        await queryClient.invalidateQueries({ queryKey: paygUsageKeys.services });
      } else {
        messageApi.error(msg.msg || t('somethingWentWrong'));
      }
    } finally {
      setBusyId(null);
    }
  };

  const openInvoices = async (service: UsagePaygSubscription) => {
    setInvoiceService(service);
    setInvoices([]);
    setInvoicesLoading(true);
    try {
      setInvoices(await fetchPaygUsageInvoices(service.id));
    } catch {
      messageApi.error(t('somethingWentWrong'));
    } finally {
      setInvoicesLoading(false);
    }
  };

  const settings = draft;
  const services = servicesQuery.data ?? [];

  const rateColumns = [
    {
      title: t('pages.shop.paygUsageRateKey'),
      dataIndex: 'key',
      width: 140,
      render: (value: string, _: PaygRate, index: number) => (
        <Input
          aria-label={t('pages.shop.paygUsageRateKey')}
          value={value}
          placeholder={index === 0 ? 'default' : 'rate-1'}
          onChange={(event) => patchRate(index, { key: event.target.value })}
        />
      ),
    },
    {
      title: t('pages.shop.paygUsageRateTitle'),
      dataIndex: 'title',
      width: 150,
      render: (value: string | undefined, _: PaygRate, index: number) => (
        <Input
          aria-label={t('pages.shop.paygUsageRateTitle')}
          value={value ?? ''}
          onChange={(event) => patchRate(index, { title: event.target.value })}
        />
      ),
    },
    {
      title: t('pages.shop.paygUsageRatePanel'),
      dataIndex: 'panelServerId',
      width: 140,
      render: (value: string | undefined, _: PaygRate, index: number) => (
        <Input
          aria-label={t('pages.shop.paygUsageRatePanel')}
          value={value ?? ''}
          onChange={(event) => patchRate(index, { panelServerId: event.target.value })}
        />
      ),
    },
    {
      title: t('pages.shop.paygUsageRateGroup'),
      dataIndex: 'groupName',
      width: 140,
      render: (value: string | undefined, _: PaygRate, index: number) => (
        <Input
          aria-label={t('pages.shop.paygUsageRateGroup')}
          value={value ?? ''}
          onChange={(event) => patchRate(index, { groupName: event.target.value })}
        />
      ),
    },
    {
      title: t('pages.shop.paygUsageRateInbound'),
      dataIndex: 'inboundId',
      width: 120,
      render: (value: number | undefined, _: PaygRate, index: number) => (
        <InputNumber
          aria-label={t('pages.shop.paygUsageRateInbound')}
          min={0}
          precision={0}
          style={{ width: '100%' }}
          value={value ?? 0}
          onChange={(next) => patchRate(index, { inboundId: Number(next ?? 0) })}
        />
      ),
    },
    {
      title: t('pages.shop.paygUsagePricePerGb'),
      dataIndex: 'pricePerGb',
      width: 140,
      render: (value: number, _: PaygRate, index: number) => (
        <InputNumber
          aria-label={t('pages.shop.paygUsagePricePerGb')}
          min={0}
          precision={0}
          style={{ width: '100%' }}
          value={value}
          onChange={(next) => patchRate(index, { pricePerGb: Number(next ?? 0) })}
        />
      ),
    },
    {
      title: t('pages.shop.paygUsagePricePerDay'),
      dataIndex: 'pricePerDay',
      width: 140,
      render: (value: number, _: PaygRate, index: number) => (
        <InputNumber
          aria-label={t('pages.shop.paygUsagePricePerDay')}
          min={0}
          precision={0}
          style={{ width: '100%' }}
          value={value}
          onChange={(next) => patchRate(index, { pricePerDay: Number(next ?? 0) })}
        />
      ),
    },
    {
      title: t('pages.shop.paygUsagePricePerExtraUser'),
      dataIndex: 'pricePerExtraUser',
      width: 140,
      render: (value: number, _: PaygRate, index: number) => (
        <InputNumber
          aria-label={t('pages.shop.paygUsagePricePerExtraUser')}
          min={0}
          precision={0}
          style={{ width: '100%' }}
          value={value}
          onChange={(next) => patchRate(index, { pricePerExtraUser: Number(next ?? 0) })}
        />
      ),
    },
    {
      title: '',
      key: 'actions',
      width: 80,
      render: (_: unknown, __: PaygRate, index: number) => (
        <Button
          danger
          size="small"
          aria-label={t('pages.shop.paygUsageRemoveRate')}
          icon={<DeleteOutlined aria-hidden />}
          onClick={() => removeRate(index)}
        />
      ),
    },
  ];

  const serviceColumns = [
    {
      title: t('pages.shop.paygUsageServiceId'),
      dataIndex: 'id',
      width: 80,
      render: (id: number) => `#${id}`,
    },
    {
      title: t('pages.shop.paygUsageServiceUser'),
      dataIndex: 'tgUserId',
      width: 150,
      render: (id: number) => <code>{id}</code>,
    },
    {
      title: t('pages.shop.paygUsageServiceEmail'),
      dataIndex: 'email',
      width: 180,
    },
    {
      title: t('pages.shop.paygUsageServiceRate'),
      dataIndex: 'rateKey',
      width: 130,
      render: (value?: string) => value || '—',
    },
    {
      title: t('pages.shop.paygUsageServiceStatus'),
      dataIndex: 'status',
      width: 120,
      render: (status: string) =>
        status === 'suspended' ? (
          <Tag color="red">{t('pages.shop.paygUsageStatusSuspended')}</Tag>
        ) : (
          <Tag color="green">{t('pages.shop.paygUsageStatusActive')}</Tag>
        ),
    },
    {
      title: t('pages.shop.paygUsageUsage'),
      dataIndex: 'lastTrafficBytes',
      width: 120,
      render: (value?: number) => formatBytes(Number(value ?? 0)),
    },
    {
      title: t('pages.shop.paygUsageServiceLastBilled'),
      dataIndex: 'lastBilledAt',
      width: 180,
      render: (value?: number) => formatDate(value),
    },
    {
      title: t('pages.shop.paygUsageServiceActions'),
      key: 'actions',
      width: 220,
      render: (_: unknown, service: UsagePaygSubscription) => (
        <Space size="small">
          {service.status === 'suspended' ? (
            <Button
              size="small"
              loading={busyId === service.id}
              onClick={() => void setServiceStatus(service, 'resume')}
            >
              {t('pages.shop.paygUsageResume')}
            </Button>
          ) : (
            <Popconfirm
              title={t('pages.shop.paygUsageSuspend')}
              okText={t('pages.shop.paygUsageSuspend')}
              cancelText={t('pages.shop.paygUsageResume')}
              onConfirm={() => void setServiceStatus(service, 'suspend')}
            >
              <Button size="small" danger loading={busyId === service.id}>
                {t('pages.shop.paygUsageSuspend')}
              </Button>
            </Popconfirm>
          )}
          <Button
            size="small"
            icon={<HistoryOutlined aria-hidden />}
            onClick={() => void openInvoices(service)}
          >
            {t('pages.shop.paygUsageInvoices')}
          </Button>
        </Space>
      ),
    },
  ];

  const invoiceColumns = [
    {
      title: t('pages.shop.paygUsageInvoiceDate'),
      dataIndex: 'createdAt',
      width: 180,
      render: (value?: number) => formatDate(value),
    },
    {
      title: t('pages.shop.paygUsageInvoiceTraffic'),
      dataIndex: 'trafficBytes',
      width: 120,
      render: (value?: number) => formatBytes(Number(value ?? 0)),
    },
    {
      title: t('pages.shop.paygUsageInvoiceAmount'),
      dataIndex: 'amount',
      width: 140,
      render: (value?: number) => `${formatPrice(Number(value ?? 0))} ${t('pages.shop.currency')}`,
    },
    {
      title: t('pages.shop.paygUsageInvoiceBalance'),
      dataIndex: 'balanceAfter',
      width: 140,
      render: (value?: number) => `${formatPrice(Number(value ?? 0))} ${t('pages.shop.currency')}`,
    },
  ];

  if (settingsQuery.isError) {
    return (
      <Card size="small">
        <Alert
          type="error"
          showIcon
          title={t('somethingWentWrong')}
          description={
            settingsQuery.error instanceof Error ? settingsQuery.error.message : undefined
          }
          action={
            <Button
              size="small"
              icon={<ReloadOutlined aria-hidden />}
              onClick={() => void settingsQuery.refetch()}
            >
              {t('refresh')}
            </Button>
          }
        />
      </Card>
    );
  }

  if (!settings) {
    return (
      <Card size="small" loading>
        <Typography.Text>{t('loading')}</Typography.Text>
      </Card>
    );
  }

  return (
    <>
      {contextHolder}
      <Space direction="vertical" size="middle" style={{ width: '100%' }}>
        <Card
          size="small"
          title={t('pages.shop.tabUsagePayg')}
          extra={
            <Button
              type="primary"
              icon={<SaveOutlined aria-hidden />}
              loading={saving}
              onClick={() => void save()}
            >
              {t('pages.shop.paygUsageSave')}
            </Button>
          }
        >
          <Alert type="info" showIcon title={t('pages.shop.paygUsageDesc')} />
          <Form layout="vertical" style={{ marginTop: 12 }}>
            <Row gutter={[16, 0]}>
              <Col xs={24} md={6}>
                <Form.Item label={t('pages.shop.paygUsageEnabled')}>
                  <Switch
                    aria-label={t('pages.shop.paygUsageEnabled')}
                    checked={settings.enabled}
                    onChange={(checked) => patch({ enabled: checked })}
                  />
                </Form.Item>
              </Col>
              <Col xs={12} md={6}>
                <Form.Item label={t('pages.shop.paygUsageMaxServices')}>
                  <InputNumber
                    aria-label={t('pages.shop.paygUsageMaxServices')}
                    min={1}
                    max={1000}
                    precision={0}
                    style={{ width: '100%' }}
                    value={settings.maxServicesPerUser}
                    onChange={(value) => patch({ maxServicesPerUser: Number(value ?? 0) })}
                  />
                </Form.Item>
              </Col>
              <Col xs={12} md={6}>
                <Form.Item
                  label={t('pages.shop.paygUsageCycle')}
                  help={t('pages.shop.paygUsageCycleHint')}
                >
                  <InputNumber
                    aria-label={t('pages.shop.paygUsageCycle')}
                    min={1}
                    max={86400}
                    precision={0}
                    style={{ width: '100%' }}
                    value={settings.cycleSeconds}
                    onChange={(value) => patch({ cycleSeconds: Number(value ?? 0) })}
                  />
                </Form.Item>
              </Col>
              <Col xs={24} md={6}>
                <Form.Item
                  label={t('pages.shop.paygUsageLowBalance')}
                  help={t('pages.shop.paygUsageLowBalanceHint')}
                >
                  <InputNumber
                    aria-label={t('pages.shop.paygUsageLowBalance')}
                    min={0}
                    precision={0}
                    style={{ width: '100%' }}
                    addonAfter={t('pages.shop.currency')}
                    value={settings.lowBalanceThreshold}
                    onChange={(value) => patch({ lowBalanceThreshold: Number(value ?? 0) })}
                  />
                </Form.Item>
              </Col>
              <Col xs={24} md={12}>
                <Form.Item
                  label={t('pages.shop.paygUsagePanelServer')}
                  help={t('pages.shop.paygUsagePanelServerHint')}
                >
                  <Input
                    aria-label={t('pages.shop.paygUsagePanelServer')}
                    value={settings.panelServerId}
                    onChange={(event) => patch({ panelServerId: event.target.value })}
                  />
                </Form.Item>
              </Col>
            </Row>
            <Divider titlePlacement="start" plain>
              {t('pages.shop.paygUsageRates')}
            </Divider>
            <Typography.Paragraph type="secondary" style={{ marginBottom: 8 }}>
              {t('pages.shop.paygUsageRatesHint')}
            </Typography.Paragraph>
            <Table<PaygRate>
              rowKey={(_, index) => String(index ?? 0)}
              columns={rateColumns}
              dataSource={settings.rates}
              pagination={false}
              size="small"
              scroll={{ x: 1100 }}
              locale={{ emptyText: t('pages.shop.paygUsageRatesHint') }}
            />
            <Button
              style={{ marginTop: 8 }}
              icon={<PlusOutlined aria-hidden />}
              onClick={addRate}
            >
              {t('pages.shop.paygUsageAddRate')}
            </Button>
          </Form>
        </Card>

        <Card
          size="small"
          title={t('pages.shop.paygUsageServices')}
          extra={
            <Button
              size="small"
              icon={<ReloadOutlined aria-hidden />}
              loading={servicesQuery.isFetching}
              onClick={() => void servicesQuery.refetch()}
            >
              {t('refresh')}
            </Button>
          }
        >
          <Table<UsagePaygSubscription>
            rowKey="id"
            columns={serviceColumns}
            dataSource={services}
            loading={servicesQuery.isFetching}
            pagination={false}
            size="small"
            scroll={{ x: 1100 }}
            locale={{ emptyText: t('pages.shop.paygUsageNoServices') }}
          />
        </Card>
      </Space>

      <Modal
        open={invoiceService !== null}
        title={`${t('pages.shop.paygUsageInvoices')} #${invoiceService?.id ?? ''}`}
        footer={null}
        onCancel={() => setInvoiceService(null)}
      >
        <Table<UsagePaygInvoice>
          rowKey="id"
          columns={invoiceColumns}
          dataSource={invoices}
          loading={invoicesLoading}
          pagination={false}
          size="small"
          locale={{ emptyText: t('pages.shop.paygUsageNoInvoices') }}
        />
      </Modal>
    </>
  );
}
