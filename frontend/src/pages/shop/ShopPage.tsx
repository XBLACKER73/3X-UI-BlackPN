import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  Button,
  Card,
  Col,
  ConfigProvider,
  Form,
  Input,
  InputNumber,
  Layout,
  Popconfirm,
  Result,
  Row,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { DeleteOutlined, PlusOutlined, ReloadOutlined, SaveOutlined } from '@ant-design/icons';

import { HttpUtil } from '@/utils';
import { setMessageInstance } from '@/utils/messageBus';
import { useTheme } from '@/hooks/useTheme';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { usePageTitle } from '@/hooks/usePageTitle';
import { useInboundOptions } from '@/api/queries/useInboundOptions';
import { selectTagRender } from '@/components/form/SelectTag';
import AppSidebar from '@/layouts/AppSidebar';

interface ShopPlan {
  id: string;
  category?: string;
  trafficGb: number;
  days: number;
  price: number;
}

interface ShopConfig {
  enable: boolean;
  cardNumber: string;
  cardHolder: string;
  inboundIds: number[];
  plans: ShopPlan[];
}

interface ShopOrder {
  id: number;
  tgUserId: number;
  planTitle: string;
  price: number;
  status: string;
  email?: string;
  createdAt: number;
}

const emptyConfig: ShopConfig = {
  enable: false,
  cardNumber: '',
  cardHolder: '',
  inboundIds: [],
  plans: [],
};

const JSON_HEADERS = { headers: { 'Content-Type': 'application/json' } } as const;

const shopKeys = {
  config: ['shop', 'config'] as const,
  orders: ['shop', 'orders'] as const,
};

async function fetchConfig(): Promise<ShopConfig> {
  const msg = await HttpUtil.get<ShopConfig>('/panel/api/shop/config', undefined, { silent: true });
  if (!msg.success || !msg.obj) {
    throw new Error(msg.msg || 'Failed to load the shop settings');
  }
  return {
    ...emptyConfig,
    ...msg.obj,
    inboundIds: msg.obj.inboundIds ?? [],
    plans: msg.obj.plans ?? [],
  };
}

async function fetchOrders(): Promise<ShopOrder[]> {
  const msg = await HttpUtil.get<ShopOrder[]>('/panel/api/shop/orders', undefined, {
    silent: true,
  });
  if (!msg.success || !Array.isArray(msg.obj)) {
    throw new Error(msg.msg || 'Failed to load the shop orders');
  }
  return msg.obj;
}

function planId(plan: ShopPlan, index: number): string {
  const category = (plan.category ?? '').trim().toLowerCase().replace(/\s+/g, '-');
  return `${category ? `${category}-` : ''}${plan.trafficGb}gb-${plan.days}d-${index}`;
}

function statusColor(status: string): string {
  if (status === 'approved') return 'green';
  if (status === 'rejected') return 'red';
  return 'gold';
}

export default function ShopPage() {
  usePageTitle();
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const { isMobile } = useMediaQuery();
  const [messageApi, messageContextHolder] = message.useMessage();
  const queryClient = useQueryClient();

  useEffect(() => {
    setMessageInstance(messageApi);
  }, [messageApi]);

  const configQuery = useQuery({ queryKey: shopKeys.config, queryFn: fetchConfig });
  const ordersQuery = useQuery({ queryKey: shopKeys.orders, queryFn: fetchOrders });
  const { data: inbounds = [] } = useInboundOptions();

  const [draft, setDraft] = useState<ShopConfig | null>(null);
  const config = draft ?? configQuery.data ?? emptyConfig;
  const orders = ordersQuery.data ?? [];
  const [saving, setSaving] = useState(false);
  const [busyId, setBusyId] = useState<number | null>(null);

  const edit = useCallback(
    (patch: Partial<ShopConfig>) => {
      setDraft((prev) => ({ ...(prev ?? configQuery.data ?? emptyConfig), ...patch }));
    },
    [configQuery.data],
  );

  const updatePlan = useCallback(
    (index: number, patch: Partial<ShopPlan>) => {
      const base = configQuery.data ?? emptyConfig;
      setDraft((prev) => {
        const current = prev ?? base;
        return {
          ...current,
          plans: current.plans.map((plan, i) => (i === index ? { ...plan, ...patch } : plan)),
        };
      });
    },
    [configQuery.data],
  );

  const addPlan = useCallback(() => {
    const base = configQuery.data ?? emptyConfig;
    setDraft((prev) => {
      const current = prev ?? base;
      return {
        ...current,
        plans: [...current.plans, { id: '', category: '', trafficGb: 30, days: 30, price: 100000 }],
      };
    });
  }, [configQuery.data]);

  const removePlan = useCallback(
    (index: number) => {
      const base = configQuery.data ?? emptyConfig;
      setDraft((prev) => {
        const current = prev ?? base;
        return { ...current, plans: current.plans.filter((_, i) => i !== index) };
      });
    },
    [configQuery.data],
  );

  const onSave = useCallback(async () => {
    setSaving(true);
    try {
      const payload = {
        ...config,
        plans: config.plans.map((plan, index) => ({ ...plan, id: planId(plan, index) })),
      };
      const msg = await HttpUtil.post<ShopConfig>('/panel/api/shop/config', payload, {
        silent: true,
        ...JSON_HEADERS,
      });
      if (msg.success) {
        messageApi.success(t('pages.shop.toasts.save'));
        setDraft(null);
        await queryClient.invalidateQueries({ queryKey: shopKeys.config });
      } else {
        messageApi.error(msg.msg || t('somethingWentWrong'));
      }
    } finally {
      setSaving(false);
    }
  }, [config, messageApi, queryClient, t]);

  const act = useCallback(
    async (order: ShopOrder, action: 'approve' | 'reject') => {
      setBusyId(order.id);
      try {
        const msg = await HttpUtil.post(`/panel/api/shop/orders/${order.id}/${action}`, undefined, {
          silent: true,
          ...JSON_HEADERS,
        });
        if (msg.success) {
          messageApi.success(t(`pages.shop.toasts.${action}`));
          await queryClient.invalidateQueries({ queryKey: shopKeys.orders });
        } else {
          messageApi.error(msg.msg || t('somethingWentWrong'));
        }
      } finally {
        setBusyId(null);
      }
    },
    [messageApi, queryClient, t],
  );

  const planColumns: ColumnsType<ShopPlan> = useMemo(
    () => [
      {
        title: t('pages.shop.planCategory'),
        dataIndex: 'category',
        width: 180,
        render: (_value, _record, index) => (
          <Input
            aria-label={t('pages.shop.planCategory')}
            value={config.plans[index]?.category ?? ''}
            onChange={(event) => updatePlan(index, { category: event.target.value })}
          />
        ),
      },
      {
        title: t('pages.shop.planTraffic'),
        dataIndex: 'trafficGb',
        width: 140,
        render: (_value, _record, index) => (
          <InputNumber
            aria-label={t('pages.shop.planTraffic')}
            min={1}
            style={{ width: '100%' }}
            value={config.plans[index]?.trafficGb ?? 0}
            onChange={(value) => updatePlan(index, { trafficGb: Number(value ?? 0) })}
          />
        ),
      },
      {
        title: t('pages.shop.planDays'),
        dataIndex: 'days',
        width: 120,
        render: (_value, _record, index) => (
          <InputNumber
            aria-label={t('pages.shop.planDays')}
            min={1}
            style={{ width: '100%' }}
            value={config.plans[index]?.days ?? 0}
            onChange={(value) => updatePlan(index, { days: Number(value ?? 0) })}
          />
        ),
      },
      {
        title: t('pages.shop.planPrice'),
        dataIndex: 'price',
        width: 160,
        render: (_value, _record, index) => (
          <InputNumber
            aria-label={t('pages.shop.planPrice')}
            min={0}
            style={{ width: '100%' }}
            value={config.plans[index]?.price ?? 0}
            onChange={(value) => updatePlan(index, { price: Number(value ?? 0) })}
          />
        ),
      },
      {
        title: '',
        width: 70,
        render: (_value, _record, index) => (
          <Button
            danger
            type="text"
            icon={<DeleteOutlined aria-hidden />}
            aria-label={t('pages.shop.removePlan')}
            onClick={() => removePlan(index)}
          />
        ),
      },
    ],
    [config.plans, removePlan, t, updatePlan],
  );

  const orderColumns: ColumnsType<ShopOrder> = useMemo(
    () => [
      { title: t('pages.shop.orderId'), dataIndex: 'id', width: 80 },
      { title: t('pages.shop.orderUser'), dataIndex: 'tgUserId', width: 150 },
      { title: t('pages.shop.orderPlan'), dataIndex: 'planTitle', width: 140 },
      { title: t('pages.shop.orderPrice'), dataIndex: 'price', width: 130 },
      {
        title: t('pages.shop.orderEmail'),
        dataIndex: 'email',
        render: (value?: string) => value || '-',
      },
      {
        title: t('pages.shop.orderDate'),
        dataIndex: 'createdAt',
        width: 180,
        render: (value: number) => (value ? new Date(value).toLocaleString() : '-'),
      },
      {
        title: t('pages.shop.orderStatus'),
        dataIndex: 'status',
        width: 150,
        render: (value: string) => (
          <Tag color={statusColor(value)}>
            {t(`pages.shop.status${value.charAt(0).toUpperCase()}${value.slice(1)}`, {
              defaultValue: value,
            })}
          </Tag>
        ),
      },
      {
        title: '',
        width: 240,
        render: (_value, record) =>
          record.status === 'pending' ? (
            <Space size="small">
              <Button
                type="primary"
                size="small"
                loading={busyId === record.id}
                onClick={() => void act(record, 'approve')}
              >
                {t('pages.shop.approve')}
              </Button>
              <Popconfirm
                title={t('pages.shop.reject')}
                okText={t('pages.shop.reject')}
                cancelText={t('cancel')}
                okButtonProps={{ danger: true }}
                onConfirm={() => void act(record, 'reject')}
              >
                <Button danger size="small" disabled={busyId === record.id}>
                  {t('pages.shop.reject')}
                </Button>
              </Popconfirm>
            </Space>
          ) : null,
      },
    ],
    [act, busyId, t],
  );

  const pageClass = useMemo(() => {
    const classes = ['settings-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const inboundOptions = useMemo(
    () =>
      inbounds.map((inbound) => ({
        value: inbound.id,
        label: `${inbound.remark || `#${inbound.id}`} · ${inbound.protocol}:${inbound.port}`,
      })),
    [inbounds],
  );

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Spin
              aria-live="off"
              spinning={!configQuery.isSuccess && !configQuery.isError}
              delay={200}
              description={t('loading')}
              size="large"
            >
              {!configQuery.isSuccess && !configQuery.isError ? (
                <div className="loading-spacer" />
              ) : configQuery.isError ? (
                <Result
                  status="error"
                  title={t('somethingWentWrong')}
                  subTitle={configQuery.error instanceof Error ? configQuery.error.message : ''}
                  extra={
                    <Button
                      type="primary"
                      loading={configQuery.isFetching}
                      onClick={() => configQuery.refetch()}
                    >
                      {t('refresh')}
                    </Button>
                  }
                />
              ) : (
                <Row gutter={[isMobile ? 8 : 16, 12]}>
                  <Col span={24}>
                    <Card hoverable>
                      <Typography.Title level={4} style={{ marginTop: 0 }}>
                        {t('pages.shop.title')}
                      </Typography.Title>
                      <Alert type="info" showIcon title={t('pages.shop.desc')} />
                      <Form layout="vertical" style={{ marginTop: 16 }}>
                        <Row gutter={[16, 0]}>
                          <Col xs={24} md={6}>
                            <Form.Item label={t('pages.shop.enable')} htmlFor="shop-enable">
                              <Switch
                                id="shop-enable"
                                checked={config.enable}
                                onChange={(checked) => edit({ enable: checked })}
                              />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={9}>
                            <Form.Item
                              label={t('pages.shop.cardNumber')}
                              htmlFor="shop-card-number"
                            >
                              <Input
                                id="shop-card-number"
                                value={config.cardNumber}
                                onChange={(event) => edit({ cardNumber: event.target.value })}
                              />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={9}>
                            <Form.Item
                              label={t('pages.shop.cardHolder')}
                              htmlFor="shop-card-holder"
                            >
                              <Input
                                id="shop-card-holder"
                                value={config.cardHolder}
                                onChange={(event) => edit({ cardHolder: event.target.value })}
                              />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={12}>
                            <Form.Item
                              label={t('pages.shop.inbound')}
                              htmlFor="shop-inbound"
                              help={t('pages.shop.inboundHint')}
                            >
                              <Select
                                id="shop-inbound"
                                mode="multiple"
                                showSearch
                                aria-label={t('pages.shop.inbound')}
                                optionFilterProp="label"
                                tagRender={selectTagRender}
                                value={config.inboundIds}
                                options={inboundOptions}
                                onChange={(value: number[]) => edit({ inboundIds: value })}
                              />
                            </Form.Item>
                          </Col>
                        </Row>
                      </Form>
                    </Card>
                  </Col>

                  <Col span={24}>
                    <Card
                      hoverable
                      title={t('pages.shop.plans')}
                      extra={
                        <Space>
                          <Button icon={<PlusOutlined aria-hidden />} onClick={addPlan}>
                            {t('pages.shop.addPlan')}
                          </Button>
                          <Button
                            type="primary"
                            icon={<SaveOutlined aria-hidden />}
                            loading={saving}
                            onClick={() => void onSave()}
                          >
                            {t('pages.shop.save')}
                          </Button>
                        </Space>
                      }
                    >
                      <Table<ShopPlan>
                        rowKey={(_record, index) => String(index)}
                        columns={planColumns}
                        dataSource={config.plans}
                        pagination={false}
                        size="small"
                        scroll={{ x: 700 }}
                      />
                    </Card>
                  </Col>

                  <Col span={24}>
                    <Card
                      hoverable
                      title={t('pages.shop.orders')}
                      extra={
                        <Button
                          icon={<ReloadOutlined aria-hidden />}
                          loading={ordersQuery.isFetching}
                          onClick={() =>
                            void queryClient.invalidateQueries({ queryKey: shopKeys.orders })
                          }
                        >
                          {t('pages.shop.refresh')}
                        </Button>
                      }
                    >
                      <Table<ShopOrder>
                        rowKey="id"
                        columns={orderColumns}
                        dataSource={orders}
                        size="small"
                        pagination={{ pageSize: 10 }}
                        scroll={{ x: 900 }}
                        locale={{ emptyText: t('pages.shop.noOrders') }}
                      />
                    </Card>
                  </Col>
                </Row>
              )}
            </Spin>
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}
