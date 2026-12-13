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
import {
  parseShopConfig,
  ShopConfigInputSchema,
  ShopOrderSchema,
  type ShopConfig,
  type ShopOrder,
  type ShopPlan,
} from '@/schemas/shop';
import AppSidebar from '@/layouts/AppSidebar';

const emptyConfig: ShopConfig = {
  enable: false,
  cardNumber: '',
  cardHolder: '',
  inboundIds: [],
  plans: [],
};

const emptyPlan: ShopPlan = { category: '', trafficGb: 30, days: 30, price: 100000 };

const shopKeys = {
  config: ['shop', 'config'] as const,
  orders: ['shop', 'orders'] as const,
};

async function fetchConfig(): Promise<ShopConfig> {
  const msg = await HttpUtil.get('/panel/api/shop/config', undefined, { silent: true });
  if (!msg.success || !msg.obj) {
    throw new Error(msg.msg || 'Failed to load the shop settings');
  }
  return parseShopConfig(msg.obj);
}

async function fetchOrders(): Promise<ShopOrder[]> {
  const msg = await HttpUtil.get('/panel/api/shop/orders', undefined, { silent: true });
  if (!msg.success || !Array.isArray(msg.obj)) {
    throw new Error(msg.msg || 'Failed to load the shop orders');
  }
  const rows = msg.obj as Record<string, unknown>[];
  return rows.flatMap((row) => {
    const parsed = ShopOrderSchema.safeParse({
      ...row,
      price: Number(row.price ?? 0),
      tgUserId: Number(row.tgUserId ?? 0),
    });
    return parsed.success ? [parsed.data] : [];
  });
}

function plansWithUniqueIds(plans: ShopPlan[]): ShopPlan[] {
  const reserved = new Set(plans.flatMap((plan) => (plan.id?.trim() ? [plan.id.trim()] : [])));
  const used = new Set<string>();
  return plans.map((plan) => {
    let id = plan.id?.trim() ?? '';
    if (!id || used.has(id)) {
      do {
        const bytes = crypto.getRandomValues(new Uint8Array(16));
        id = `p-${Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('')}`;
      } while (reserved.has(id) || used.has(id));
    }
    used.add(id);
    return { ...plan, category: (plan.category ?? '').trim(), id };
  });
}

function statusColor(status: string): string {
  if (status === 'processing') return 'blue';
  if (status === 'approved') return 'green';
  if (status === 'rejected') return 'red';
  return 'gold';
}

function RequiredLabel({ text, required }: { text: string; required?: boolean }) {
  return (
    <>
      {text}
      {required && (
        <span aria-hidden style={{ color: '#ff4d4f', marginInlineStart: 4 }}>
          *
        </span>
      )}
    </>
  );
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

  const saved = configQuery.data ?? emptyConfig;
  const [draft, setDraft] = useState<ShopConfig | null>(null);
  const config = draft ?? saved;

  const [saving, setSaving] = useState(false);
  const [busyId, setBusyId] = useState<number | null>(null);

  const validation = useMemo(() => ShopConfigInputSchema.safeParse(config), [config]);

  const errors = useMemo(() => {
    const out: Record<string, string> = {};
    if (validation.success) return out;
    for (const issue of validation.error.issues) {
      const key = issue.path.join('.');
      if (out[key] === undefined) out[key] = t(issue.message);
    }
    return out;
  }, [t, validation]);

  const planErrors = useMemo(
    () =>
      Object.entries(errors)
        .filter(([key]) => key.startsWith('plans'))
        .map(([, value]) => value),
    [errors],
  );

  const patch = useCallback(
    (changes: Partial<ShopConfig>) => {
      setDraft((prev) => ({ ...(prev ?? saved), ...changes }));
    },
    [saved],
  );

  const updatePlan = useCallback(
    (index: number, changes: Partial<ShopPlan>) => {
      setDraft((prev) => {
        const base = prev ?? saved;
        return {
          ...base,
          plans: base.plans.map((plan, i) => (i === index ? { ...plan, ...changes } : plan)),
        };
      });
    },
    [saved],
  );

  const addPlan = useCallback(() => {
    setDraft((prev) => {
      const base = prev ?? saved;
      return { ...base, plans: [...base.plans, { ...emptyPlan }] };
    });
  }, [saved]);

  const removePlan = useCallback(
    (index: number) => {
      setDraft((prev) => {
        const base = prev ?? saved;
        return { ...base, plans: base.plans.filter((_, i) => i !== index) };
      });
    },
    [saved],
  );

  const onSave = useCallback(async () => {
    if (!validation.success) {
      messageApi.error(t('pages.shop.validation_error'));
      return;
    }
    setSaving(true);
    try {
      const payload: ShopConfig = {
        ...validation.data,
        cardNumber: validation.data.cardNumber.trim(),
        cardHolder: validation.data.cardHolder.trim(),
        plans: plansWithUniqueIds(validation.data.plans),
      };
      const msg = await HttpUtil.post('/panel/api/shop/config', payload, {
        silent: true,
        headers: { 'Content-Type': 'application/json' },
      });
      if (!msg.success) {
        messageApi.error(msg.msg || t('somethingWentWrong'));
        return;
      }
      messageApi.success(msg.msg || t('pages.shop.toasts.save'));
      queryClient.setQueryData(shopKeys.config, payload);
      setDraft(null);
      await queryClient.invalidateQueries({ queryKey: shopKeys.config });
    } catch (error) {
      messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
    } finally {
      setSaving(false);
    }
  }, [messageApi, queryClient, t, validation]);

  const act = useCallback(
    async (order: ShopOrder, action: 'approve' | 'reject') => {
      setBusyId(order.id);
      try {
        const msg = await HttpUtil.post(`/panel/api/shop/orders/${order.id}/${action}`, undefined, {
          silent: true,
        });
        if (!msg.success) {
          messageApi.error(msg.msg || t('somethingWentWrong'));
          return;
        }
        messageApi.success(msg.msg || t(`pages.shop.toasts.${action}`));
        await queryClient.invalidateQueries({ queryKey: shopKeys.orders });
      } catch (error) {
        messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
      } finally {
        setBusyId(null);
      }
    },
    [messageApi, queryClient, t],
  );

  const planColumns = useMemo<ColumnsType<ShopPlan>>(
    () => [
      {
        title: t('pages.shop.planCategory'),
        dataIndex: 'category',
        width: 180,
        render: (_value, _record, index) => (
          <Input
            aria-label={t('pages.shop.planCategory')}
            disabled={saving}
            value={config.plans[index]?.category ?? ''}
            onChange={(event) => updatePlan(index, { category: event.target.value })}
          />
        ),
      },
      {
        title: t('pages.shop.planTraffic'),
        dataIndex: 'trafficGb',
        width: 150,
        render: (_value, _record, index) => {
          const help = errors[`plans.${index}.trafficGb`];
          return (
            <InputNumber
              aria-label={t('pages.shop.planTraffic')}
              disabled={saving}
              aria-invalid={Boolean(help)}
              title={help}
              status={help ? 'error' : undefined}
              min={1}
              style={{ width: '100%' }}
              value={config.plans[index]?.trafficGb ?? 0}
              onChange={(value) => {
                updatePlan(index, { trafficGb: Number(value ?? 0) });
              }}
            />
          );
        },
      },
      {
        title: t('pages.shop.planDays'),
        dataIndex: 'days',
        width: 130,
        render: (_value, _record, index) => {
          const help = errors[`plans.${index}.days`];
          return (
            <InputNumber
              aria-label={t('pages.shop.planDays')}
              disabled={saving}
              aria-invalid={Boolean(help)}
              title={help}
              status={help ? 'error' : undefined}
              min={1}
              style={{ width: '100%' }}
              value={config.plans[index]?.days ?? 0}
              onChange={(value) => {
                updatePlan(index, { days: Number(value ?? 0) });
              }}
            />
          );
        },
      },
      {
        title: t('pages.shop.planPrice'),
        dataIndex: 'price',
        width: 170,
        render: (_value, _record, index) => {
          const help = errors[`plans.${index}.price`];
          return (
            <InputNumber
              aria-label={t('pages.shop.planPrice')}
              disabled={saving}
              aria-invalid={Boolean(help)}
              title={help}
              status={help ? 'error' : undefined}
              min={0}
              style={{ width: '100%' }}
              value={config.plans[index]?.price ?? 0}
              onChange={(value) => {
                updatePlan(index, { price: Number(value ?? 0) });
              }}
            />
          );
        },
      },
      {
        title: '',
        width: 70,
        render: (_value, _record, index) => (
          <Button
            danger
            disabled={saving}
            type="text"
            icon={<DeleteOutlined aria-hidden />}
            aria-label={t('pages.shop.removePlan')}
            onClick={() => {
              removePlan(index);
            }}
          />
        ),
      },
    ],
    [config.plans, errors, removePlan, saving, t, updatePlan],
  );

  const orderColumns = useMemo<ColumnsType<ShopOrder>>(
    () => [
      { title: t('pages.shop.orderId'), dataIndex: 'id', width: 80 },
      { title: t('pages.shop.orderUser'), dataIndex: 'tgUserId', width: 150 },
      {
        title: t('pages.shop.orderPlan'),
        dataIndex: 'planTitle',
        width: 140,
        render: (value: string | undefined) => value || '-',
      },
      { title: t('pages.shop.orderPrice'), dataIndex: 'price', width: 130 },
      {
        title: t('pages.shop.cardNumber'),
        dataIndex: 'cardNumber',
        width: 200,
        render: (value: string | undefined, order) =>
          value ? (
            <span>
              <span dir="ltr">{value}</span>
              {order.cardHolder ? ` · ${order.cardHolder}` : ''}
            </span>
          ) : (
            '-'
          ),
      },
      {
        title: t('pages.shop.orderEmail'),
        dataIndex: 'email',
        render: (value: string | undefined) => value || '-',
      },
      {
        title: t('pages.shop.orderDate'),
        dataIndex: 'createdAt',
        width: 180,
        render: (value: number | undefined) => (value ? new Date(value).toLocaleString() : '-'),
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

  const inboundOptions = useMemo(
    () =>
      inbounds.map((inbound) => ({
        value: inbound.id,
        label: `${inbound.remark || `#${inbound.id}`} · ${inbound.protocol}:${inbound.port}`,
      })),
    [inbounds],
  );

  const pageClass = useMemo(() => {
    const classes = ['settings-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const saveDisabled = saving || !validation.success;

  const errorText = useCallback(
    (key: string) =>
      errors[key] ? (
        <Typography.Text type="danger" role="alert">
          {errors[key]}
        </Typography.Text>
      ) : undefined,
    [errors],
  );

  const planActions = (
    <Space wrap>
      <Button icon={<PlusOutlined aria-hidden />} onClick={addPlan} disabled={saving}>
        {t('pages.shop.addPlan')}
      </Button>
      <Button
        type="primary"
        icon={<SaveOutlined aria-hidden />}
        loading={saving}
        disabled={saveDisabled}
        onClick={() => void onSave()}
      >
        {t('pages.shop.save')}
      </Button>
    </Space>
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
                      onClick={() => void configQuery.refetch()}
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
                        disabled={saving}
                        style={{ marginTop: 16 }}
                        onFinish={() => void onSave()}
                      >
                        <Row gutter={[16, 0]}>
                          <Col xs={24} md={6}>
                            <Form.Item label={t('pages.shop.enable')} htmlFor="shop-enable">
                              <Switch
                                id="shop-enable"
                                checked={config.enable}
                                onChange={(checked) => patch({ enable: checked })}
                              />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={9}>
                            <Form.Item
                              label={
                                <RequiredLabel
                                  text={t('pages.shop.cardNumber')}
                                  required={config.enable}
                                />
                              }
                              htmlFor="shop-card-number"
                              validateStatus={errors.cardNumber ? 'error' : undefined}
                              help={errorText('cardNumber')}
                            >
                              <Input
                                id="shop-card-number"
                                aria-required={config.enable}
                                aria-invalid={Boolean(errors.cardNumber)}
                                value={config.cardNumber}
                                onChange={(event) => patch({ cardNumber: event.target.value })}
                              />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={9}>
                            <Form.Item
                              label={
                                <RequiredLabel
                                  text={t('pages.shop.cardHolder')}
                                  required={config.enable}
                                />
                              }
                              htmlFor="shop-card-holder"
                              validateStatus={errors.cardHolder ? 'error' : undefined}
                              help={errorText('cardHolder')}
                            >
                              <Input
                                id="shop-card-holder"
                                aria-required={config.enable}
                                aria-invalid={Boolean(errors.cardHolder)}
                                value={config.cardHolder}
                                onChange={(event) => patch({ cardHolder: event.target.value })}
                              />
                            </Form.Item>
                          </Col>
                          <Col xs={24} md={12}>
                            <Form.Item
                              label={
                                <RequiredLabel
                                  text={t('pages.shop.inbound')}
                                  required={config.enable}
                                />
                              }
                              htmlFor="shop-inbound"
                              validateStatus={errors.inboundIds ? 'error' : undefined}
                              help={errors.inboundIds ?? t('pages.shop.inboundHint')}
                            >
                              <Select
                                id="shop-inbound"
                                mode="multiple"
                                showSearch
                                aria-label={t('pages.shop.inbound')}
                                aria-invalid={Boolean(errors.inboundIds)}
                                optionFilterProp="label"
                                tagRender={selectTagRender}
                                value={config.inboundIds}
                                options={inboundOptions}
                                onChange={(value: number[]) => patch({ inboundIds: value })}
                              />
                            </Form.Item>
                          </Col>
                        </Row>
                        <Row gutter={[16, 0]}>
                          <Col span={24} style={{ textAlign: 'right' }}>
                            <Space>
                              <Button
                                onClick={() => {
                                  setDraft(null);
                                }}
                                disabled={saving || draft === null}
                              >
                                {t('pages.shop.reset')}
                              </Button>
                              <Button
                                type="primary"
                                htmlType="submit"
                                icon={<SaveOutlined aria-hidden />}
                                loading={saving}
                                disabled={saveDisabled}
                              >
                                {t('pages.shop.save')}
                              </Button>
                            </Space>
                          </Col>
                        </Row>
                      </Form>
                    </Card>
                  </Col>

                  <Col span={24}>
                    <Card
                      hoverable
                      title={t('pages.shop.plans')}
                      extra={isMobile ? undefined : planActions}
                    >
                      {isMobile && <div style={{ marginBottom: 16 }}>{planActions}</div>}
                      <Table<ShopPlan>
                        rowKey={(_record, index) => String(index)}
                        columns={planColumns}
                        dataSource={config.plans}
                        pagination={false}
                        size="small"
                        scroll={{ x: 700 }}
                        locale={{ emptyText: t('pages.shop.noPlans') }}
                      />
                      {errors.plans && (
                        <Typography.Text
                          type="danger"
                          role="alert"
                          style={{ display: 'block', marginTop: 8 }}
                        >
                          {errors.plans}
                        </Typography.Text>
                      )}
                      {planErrors.length > 0 && !errors.plans && (
                        <Typography.Text
                          type="danger"
                          role="alert"
                          style={{ display: 'block', marginTop: 8 }}
                        >
                          {t('pages.shop.planErrors')}
                        </Typography.Text>
                      )}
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
                          onClick={() => {
                            void queryClient.invalidateQueries({ queryKey: shopKeys.orders });
                          }}
                        >
                          {t('pages.shop.refresh')}
                        </Button>
                      }
                    >
                      {ordersQuery.isError ? (
                        <Alert
                          type="error"
                          showIcon
                          title={
                            ordersQuery.error instanceof Error
                              ? ordersQuery.error.message
                              : t('somethingWentWrong')
                          }
                        />
                      ) : (
                        <Table<ShopOrder>
                          rowKey="id"
                          columns={orderColumns}
                          dataSource={ordersQuery.data ?? []}
                          size="small"
                          pagination={{ pageSize: 10 }}
                          scroll={{ x: 1300 }}
                          locale={{ emptyText: t('pages.shop.noOrders') }}
                        />
                      )}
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
