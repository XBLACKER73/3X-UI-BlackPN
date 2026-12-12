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
import { ShopConfigSchema, ShopPlanSchema } from '@/schemas/shop';
import type { ShopConfigInput } from '@/schemas/shop';
import AppSidebar from '@/layouts/AppSidebar';

interface ShopPlanForm {
  category?: string;
  trafficGb: number;
  days: number;
  price: number;
}

const emptyPlan: ShopPlanForm = { trafficGb: 30, days: 30, price: 100000 };
const emptyShopConfig: ShopConfigInput = {
  enable: false,
  cardNumber: '',
  cardHolder: '',
  inboundIds: [],
  plans: [],
};

const shopKeys = {
  config: ['shop', 'config'] as const,
  orders: ['shop', 'orders'] as const,
};

async function fetchConfig() {
  const msg = await HttpUtil.get('/panel/api/shop/config', undefined, { silent: true });
  if (!msg.success || !msg.obj) {
    throw new Error(msg.msg || 'Failed to load the shop settings');
  }
  return ShopConfigSchema.parse({
    ...msg.obj,
    inboundIds: msg.obj.inboundIds ?? [],
    plans: msg.obj.plans ?? [],
  });
}

async function fetchOrders() {
  const msg = await HttpUtil.get('/panel/api/shop/orders', undefined, {
    silent: true,
  });
  if (!msg.success || !Array.isArray(msg.obj)) {
    throw new Error(msg.msg || 'Failed to load the shop orders');
  }
  return msg.obj;
}

function planId(plan, index) {
  const category = (plan.category ?? '').trim().toLowerCase().replace(/\s+/g, '-');
  return `${category ? `${category}-` : ''}${plan.trafficGb}gb-${plan.days}d-${index}`;
}

function statusColor(status) {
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

  const [draft, setDraft] = useState<ShopConfigInput | null>(null);
  const config = draft ?? configQuery.data ?? emptyShopConfig;
  const orders = ordersQuery.data ?? [];
  const [saving, setSaving] = useState(false);
  const [busyId, setBusyId] = useState<number | null>(null);
  const [formErrors, setFormErrors] = useState<Record<string, string>>({});

  const onSave = useCallback(
    async (values) => {
      setSaving(true);
      try {
        // Validate with zod
        const result = ShopConfigSchema.safeParse(values);
        if (!result.success) {
          const errors: Record<string, string> = {};
          result.error.issues.forEach((issue) => {
            errors[issue.path.join('.')] = issue.message;
          });
          setFormErrors(errors);
          messageApi.error(t('pages.shop.validation_error'));
          return;
        }

        const payload = {
          ...values,
          plans: values.plans.map((plan, index) => ({ ...plan, id: planId(plan, index) })),
        };
        const msg = await HttpUtil.post('/panel/api/shop/config', payload, {
          silent: true,
          'Content-Type': 'application/json',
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
    },
    [messageApi, queryClient, t],
  );

  const validateForm = useCallback((values) => {
    const result = ShopConfigSchema.safeParse(values);
    if (!result.success) {
      const errors: Record<string, string> = {};
      result.error.issues.forEach((issue) => {
        errors[issue.path.join('.')] = issue.message;
      });
      setFormErrors(errors);
      return false;
    }
    setFormErrors({});
    return true;
  }, []);

  const addPlan = useCallback(() => {
    setDraft((prev) => ({
      ...(prev ?? config),
      plans: [...(prev ?? config).plans, { ...emptyPlan }],
    }));
  }, [config]);

  const removePlan = useCallback(
    (index) => {
      setDraft((prev) => ({
        ...(prev ?? config),
        plans: (prev ?? config).plans.filter((_, i) => i !== index),
      }));
    },
    [config],
  );

  const act = useCallback(
    async (order, action) => {
      setBusyId(order.id);
      try {
        const msg = await HttpUtil.post(`/panel/api/shop/orders/${order.id}/${action}`, undefined, {
          silent: true,
          'Content-Type': 'application/json',
        } as const);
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

  const planColumns = useMemo(
    () => [
      {
        title: t('pages.shop.planCategory'),
        dataIndex: 'category',
        width: 180,
        render: (_value, _record, index) => (
          <Input
            aria-label={t('pages.shop.planCategory')}
            value={config.plans[index]?.category ?? ''}
            onChange={(event) =>
              setDraft((prev) => {
                const base = prev ?? config;
                return {
                  ...base,
                  plans: base.plans.map((p, i) =>
                    i === index ? { ...p, category: event.target.value } : p,
                  ),
                };
              })
            }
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
            onChange={(value) =>
              setDraft((prev) => {
                const base = prev ?? config;
                return {
                  ...base,
                  plans: base.plans.map((p, i) =>
                    i === index ? { ...p, trafficGb: Number(value ?? 0) } : p,
                  ),
                };
              })
            }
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
            onChange={(value) =>
              setDraft((prev) => {
                const base = prev ?? config;
                return {
                  ...base,
                  plans: base.plans.map((p, i) =>
                    i === index ? { ...p, days: Number(value ?? 0) } : p,
                  ),
                };
              })
            }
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
            onChange={(value) =>
              setDraft((prev) => {
                const base = prev ?? config;
                return {
                  ...base,
                  plans: base.plans.map((p, i) =>
                    i === index ? { ...p, price: Number(value ?? 0) } : p,
                  ),
                };
              })
            }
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
    [config, removePlan, t],
  );

  const orderColumns = useMemo(
    () => [
      { title: t('pages.shop.orderId'), dataIndex: 'id', width: 80 },
      { title: t('pages.shop.orderUser'), dataIndex: 'tgUserId', width: 150 },
      { title: t('pages.shop.orderPlan'), dataIndex: 'planTitle', width: 140 },
      { title: t('pages.shop.orderPrice'), dataIndex: 'price', width: 130 },
      {
        title: t('pages.shop.orderEmail'),
        dataIndex: 'email',
        render: (value) => value || '-',
      },
      {
        title: t('pages.shop.orderDate'),
        dataIndex: 'createdAt',
        width: 180,
        render: (value) => (value ? new Date(value).toLocaleString() : '-'),
      },
      {
        title: t('pages.shop.orderStatus'),
        dataIndex: 'status',
        width: 150,
        render: (value) => {
          const color = statusColor(value);
          return (
            <Tag color={color}>
              {t(`pages.shop.status${value.charAt(0).toUpperCase()}${value.slice(1)}`, {
                defaultValue: value,
              })}
            </Tag>
          );
        },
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
                onClick={() => act(record, 'approve')}
              >
                {t('pages.shop.approve')}
              </Button>
              <Popconfirm
                title={t('pages.shop.reject')}
                okText={t('pages.shop.reject')}
                cancelText={t('cancel')}
                okButtonProps={{ danger: true }}
                onConfirm={() => act(record, 'reject')}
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
                      <Form
                        layout="vertical"
                        style={{ marginTop: 16 }}
                        onFinish={onSave}
                        initialValues={config}
                      >
                        <Row gutter={[16, 0]}>
                          <Col xs={24} md={6}>
                            <Form.Item
                              label={t('pages.shop.enable')}
                              htmlFor="shop-enable"
                              rules={[{ required: true, message: t('pages.shop.enable_required') }]}
                            >
                              <Switch
                                id="shop-enable"
                                checked={config.enable}
                                onChange={(checked) =>
                                  setDraft((prev) => ({
                                    ...(prev ?? config),
                                    enable: checked,
                                  }))
                                }
                              />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={9}>
                            <Form.Item
                              label={t('pages.shop.cardNumber')}
                              htmlFor="shop-card-number"
                              rules={[
                                { required: true, message: t('pages.shop.cardNumber_required') },
                              ]}
                            >
                              <Input
                                id="shop-card-number"
                                value={config.cardNumber}
                                onChange={(event) =>
                                  setDraft((prev) => ({
                                    ...(prev ?? config),
                                    cardNumber: event.target.value,
                                  }))
                                }
                              />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={9}>
                            <Form.Item
                              label={t('pages.shop.cardHolder')}
                              htmlFor="shop-card-holder"
                              rules={[
                                { required: true, message: t('pages.shop.cardHolder_required') },
                              ]}
                            >
                              <Input
                                id="shop-card-holder"
                                value={config.cardHolder}
                                onChange={(event) =>
                                  setDraft((prev) => ({
                                    ...(prev ?? config),
                                    cardHolder: event.target.value,
                                  }))
                                }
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
                                onChange={(value) =>
                                  setDraft((prev) => ({
                                    ...(prev ?? config),
                                    inboundIds: value,
                                  }))
                                }
                              />
                            </Form.Item>
                          </Col>
                        </Row>
                        {Object.keys(formErrors).length > 0 && (
                          <div style={{ color: 'red', marginTop: 8 }}>
                            {t('pages.shop.validation_error')}
                          </div>
                        )}
                        <Row gutter={[16, 0]}>
                          <Col xs={24} md={12} style={{ textAlign: 'right' }}>
                            <Button
                              type="primary"
                              icon={<SaveOutlined aria-hidden />}
                              loading={saving}
                              disabled={!saving && Object.keys(formErrors).length > 0}
                              onClick={() => onSave(draft ?? config)}
                            >
                              {t('pages.shop.save')}
                            </Button>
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
                            onClick={() => onSave(draft ?? config)}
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
