import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  Button,
  Card,
  Col,
  DatePicker,
  Form,
  Input,
  InputNumber,
  Modal,
  Row,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
  message,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { DeleteOutlined, EditOutlined, PlusOutlined, TagOutlined } from '@ant-design/icons';
import dayjs from 'dayjs';
import type { Dayjs } from 'dayjs';

import { HttpUtil } from '@/utils';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { selectTagRender } from '@/components/form/SelectTag';
import { parseShopDiscounts, type ShopDiscount, type ShopPlan } from '@/schemas/shop';

const discountKeys = {
  list: ['shop', 'discounts'] as const,
};

type DiscountFormValues = {
  code: string;
  kind: 'percent' | 'amount';
  value: number;
  maxUses: number;
  perUserMax: number;
  minPrice: number;
  firstOrder: boolean;
  expiresAt?: Dayjs | null;
  plans: string[];
  categories: string[];
  enable: boolean;
};

const formDefaults: DiscountFormValues = {
  code: '',
  kind: 'percent',
  value: 10,
  maxUses: 0,
  perUserMax: 1,
  minPrice: 0,
  firstOrder: false,
  expiresAt: null,
  plans: [],
  categories: [],
  enable: true,
};

async function fetchDiscounts(): Promise<ShopDiscount[]> {
  const msg = await HttpUtil.get('/panel/api/shop/discounts', undefined, { silent: true });
  if (!msg.success) throw new Error(msg.msg || 'Failed to load the discount codes');
  return parseShopDiscounts(msg.obj);
}

function decodeList(raw: string): string[] {
  try {
    const parsed = JSON.parse(raw || '[]');
    return Array.isArray(parsed) ? parsed.map((item) => String(item)) : [];
  } catch {
    return [];
  }
}

function formatPrice(value: number): string {
  return new Intl.NumberFormat().format(value || 0);
}

// The discount codes table. Every limit the shop enforces is edited here: the
// value, the total and per-buyer caps, the minimum price, the expiry and the
// plan or category scope. An empty scope means the whole store.
export default function ShopDiscounts({ plans }: { plans: ShopPlan[] }) {
  const { t } = useTranslation();
  const { isMobile } = useMediaQuery();
  const queryClient = useQueryClient();
  const [messageApi, contextHolder] = message.useMessage();
  const [modal, modalContextHolder] = Modal.useModal();
  const [form] = Form.useForm<DiscountFormValues>();
  const [open, setOpen] = useState(false);
  const [target, setTarget] = useState<ShopDiscount | null>(null);
  const [saving, setSaving] = useState(false);
  const [busyId, setBusyId] = useState<number | null>(null);

  const discountsQuery = useQuery({ queryKey: discountKeys.list, queryFn: fetchDiscounts });
  const discounts = useMemo(() => discountsQuery.data ?? [], [discountsQuery.data]);

  const planOptions = useMemo(
    () =>
      plans.map((plan) => ({
        value: plan.id,
        label: `${plan.trafficGb} GB / ${plan.days}d · ${formatPrice(plan.price)}`,
      })),
    [plans],
  );

  const categoryOptions = useMemo(
    () =>
      Array.from(new Set(plans.map((plan) => plan.category.trim()).filter(Boolean))).map(
        (category) => ({ value: category }),
      ),
    [plans],
  );

  const refresh = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: discountKeys.list });
  }, [queryClient]);

  useEffect(() => {
    if (!open) return;
    form.setFieldsValue(
      target
        ? {
            code: target.code,
            kind: target.kind === 'amount' ? 'amount' : 'percent',
            value: target.value,
            maxUses: target.maxUses,
            perUserMax: target.perUserMax || 1,
            minPrice: target.minPrice,
            firstOrder: target.firstOrder,
            expiresAt: target.expiresAt ? dayjs(target.expiresAt) : null,
            plans: decodeList(target.plans),
            categories: decodeList(target.categories),
            enable: target.enable,
          }
        : formDefaults,
    );
  }, [form, open, target]);

  const openModal = useCallback((discount?: ShopDiscount) => {
    setTarget(discount ?? null);
    setOpen(true);
  }, []);

  const closeModal = useCallback(() => {
    setOpen(false);
    setTarget(null);
    form.resetFields();
  }, [form]);

  const save = useCallback(async () => {
    let values: DiscountFormValues;
    try {
      values = await form.validateFields();
    } catch {
      messageApi.error(t('pages.shop.validation_error'));
      return;
    }
    setSaving(true);
    try {
      const payload = {
        id: target?.id ?? 0,
        code: values.code.trim().toUpperCase(),
        kind: values.kind,
        value: Number(values.value ?? 0),
        maxUses: Number(values.maxUses ?? 0),
        perUserMax: Number(values.perUserMax ?? 1),
        minPrice: Number(values.minPrice ?? 0),
        firstOrder: Boolean(values.firstOrder),
        expiresAt: values.expiresAt ? values.expiresAt.valueOf() : 0,
        plans: JSON.stringify(values.plans ?? []),
        categories: JSON.stringify(values.categories ?? []),
        enable: values.enable,
      };
      const msg = await HttpUtil.post('/panel/api/shop/discounts', payload, {
        silent: true,
        headers: { 'Content-Type': 'application/json' },
      });
      if (!msg.success) {
        messageApi.error(msg.msg || t('somethingWentWrong'));
        return;
      }
      messageApi.success(msg.msg || t('pages.shop.toasts.discountSave'));
      closeModal();
      refresh();
    } catch (error) {
      messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
    } finally {
      setSaving(false);
    }
  }, [closeModal, form, messageApi, refresh, t, target]);

  const toggle = useCallback(
    async (discount: ShopDiscount, enable: boolean) => {
      setBusyId(discount.id);
      try {
        const msg = await HttpUtil.post(
          `/panel/api/shop/discounts/${discount.id}/toggle`,
          { enable },
          { silent: true, headers: { 'Content-Type': 'application/json' } },
        );
        if (!msg.success) {
          messageApi.error(msg.msg || t('somethingWentWrong'));
          return;
        }
        refresh();
      } catch (error) {
        messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
      } finally {
        setBusyId(null);
      }
    },
    [messageApi, refresh, t],
  );

  const confirmDelete = useCallback(
    (discount: ShopDiscount) => {
      modal.confirm({
        title: t('pages.shop.discountDeleteConfirmTitle', { code: discount.code }),
        content: t('pages.shop.discountDeleteConfirmContent'),
        okText: t('delete'),
        okType: 'danger',
        cancelText: t('cancel'),
        onOk: async () => {
          setBusyId(discount.id);
          try {
            const msg = await HttpUtil.post(
              `/panel/api/shop/discounts/${discount.id}/delete`,
              undefined,
              { silent: true },
            );
            if (!msg.success) {
              messageApi.error(msg.msg || t('somethingWentWrong'));
              return;
            }
            messageApi.success(msg.msg || t('pages.shop.toasts.discountDelete'));
            refresh();
          } catch (error) {
            messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
          } finally {
            setBusyId(null);
          }
        },
      });
    },
    [messageApi, modal, refresh, t],
  );

  const valueLabel = (discount: ShopDiscount) =>
    discount.kind === 'amount'
      ? `${formatPrice(discount.value)} ${t('pages.shop.currency')}`
      : `${discount.value}%`;

  const scopeLabel = (discount: ShopDiscount) => {
    const planCount = decodeList(discount.plans).length;
    const categoryCount = decodeList(discount.categories).length;
    if (planCount === 0 && categoryCount === 0) return t('pages.shop.discountScopeAll');
    return t('pages.shop.discountScope', { plans: planCount, categories: categoryCount });
  };

  const columns = useMemo<ColumnsType<ShopDiscount>>(
    () => [
      {
        title: t('pages.shop.discountCode'),
        dataIndex: 'code',
        width: 150,
        render: (code: string) => <Tag color="geekblue">{code}</Tag>,
      },
      {
        title: t('pages.shop.discountValue'),
        dataIndex: 'value',
        width: 130,
        render: (_value, record) => valueLabel(record),
      },
      {
        title: t('pages.shop.discountUsed'),
        dataIndex: 'used',
        width: 120,
        render: (_value, record) =>
          record.maxUses > 0
            ? `${record.used} / ${record.maxUses}`
            : `${record.used} / ${t('pages.shop.discountUnlimited')}`,
      },
      {
        title: t('pages.shop.discountPerUser'),
        dataIndex: 'perUserMax',
        width: 120,
        render: (value: number) => (value > 0 ? String(value) : t('pages.shop.discountUnlimited')),
      },
      {
        title: t('pages.shop.discountMinPrice'),
        dataIndex: 'minPrice',
        width: 140,
        render: (value: number) =>
          value > 0 ? `${formatPrice(value)} ${t('pages.shop.currency')}` : '-',
      },
      {
        title: t('pages.shop.discountExpires'),
        dataIndex: 'expiresAt',
        width: 170,
        render: (value: number) =>
          value > 0 ? dayjs(value).toDate().toLocaleString() : t('pages.shop.discountUnlimited'),
      },
      {
        title: t('pages.shop.discountScope'),
        key: 'scope',
        width: 160,
        render: (_value, record) => (
          <Space size={4} wrap>
            <Typography.Text
              type={
                scopeLabel(record) === t('pages.shop.discountScopeAll') ? 'secondary' : undefined
              }
            >
              {scopeLabel(record)}
            </Typography.Text>
            {record.firstOrder && <Tag color="purple">{t('pages.shop.discountFirstOrder')}</Tag>}
          </Space>
        ),
      },
      {
        title: t('pages.shop.discountStatus'),
        dataIndex: 'enable',
        width: 120,
        render: (_value, record) => (
          <Space size={8}>
            <Switch
              size="small"
              checked={record.enable}
              loading={busyId === record.id}
              aria-label={t('pages.shop.discountStatus')}
              onChange={(checked) => void toggle(record, checked)}
            />
            <Tag color={record.enable ? 'green' : 'red'} style={{ margin: 0 }}>
              {t(record.enable ? 'enabled' : 'disabled')}
            </Tag>
          </Space>
        ),
      },
      {
        title: t('pages.shop.orderActions'),
        width: 110,
        render: (_value, record) => (
          <Space size={4}>
            <Tooltip title={t('pages.shop.editDiscount')}>
              <Button
                type="text"
                size="small"
                aria-label={`${t('pages.shop.editDiscount')}: ${record.code}`}
                icon={<EditOutlined aria-hidden />}
                onClick={() => openModal(record)}
              />
            </Tooltip>
            <Tooltip title={t('pages.shop.deleteDiscount')}>
              <Button
                type="text"
                danger
                size="small"
                aria-label={`${t('pages.shop.deleteDiscount')}: ${record.code}`}
                icon={<DeleteOutlined aria-hidden />}
                onClick={() => confirmDelete(record)}
              />
            </Tooltip>
          </Space>
        ),
      },
    ],
    // The label helpers depend on the active language.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [busyId, confirmDelete, openModal, t, toggle],
  );

  return (
    <>
      {contextHolder}
      {modalContextHolder}
      <Card
        size="small"
        hoverable
        title={
          <Space size={12} wrap>
            <span>{t('pages.shop.discounts')}</span>
            <Tag color="geekblue" style={{ margin: 0 }}>
              {discounts.length}
            </Tag>
          </Space>
        }
        extra={
          <div className="card-toolbar">
            <Typography.Text type="secondary">{t('pages.shop.discountsHint')}</Typography.Text>
            <Button type="primary" icon={<PlusOutlined aria-hidden />} onClick={() => openModal()}>
              {!isMobile && t('pages.shop.addDiscount')}
            </Button>
          </div>
        }
      >
        {discountsQuery.isError && (
          <Alert
            type="error"
            showIcon
            style={{ marginBottom: 12 }}
            title={
              discountsQuery.error instanceof Error
                ? discountsQuery.error.message
                : t('somethingWentWrong')
            }
            action={
              <Button size="small" onClick={() => void discountsQuery.refetch()}>
                {t('refresh')}
              </Button>
            }
          />
        )}
        <Table<ShopDiscount>
          rowKey="id"
          columns={columns}
          dataSource={discounts}
          loading={discountsQuery.isFetching}
          pagination={false}
          size="small"
          scroll={{ x: 1150 }}
          locale={{
            emptyText: (
              <div className="card-empty">
                <TagOutlined aria-hidden style={{ fontSize: 28, marginBottom: 8 }} />
                <div>{t('pages.shop.noDiscounts')}</div>
              </div>
            ),
          }}
        />
      </Card>

      <Modal
        open={open}
        title={target ? t('pages.shop.discountModalEdit') : t('pages.shop.discountModalAdd')}
        okText={target ? t('save') : t('create')}
        cancelText={t('cancel')}
        confirmLoading={saving}
        mask={{ closable: false }}
        onOk={() => void save()}
        onCancel={closeModal}
        destroyOnHidden
        width={640}
      >
        <Form form={form} layout="vertical" requiredMark preserve={false}>
          <Row gutter={16}>
            <Col xs={24} sm={10}>
              <Form.Item
                name="code"
                label={t('pages.shop.discountCode')}
                rules={[
                  { required: true, message: t('pages.shop.errDiscountCode') },
                  { min: 3, max: 32, message: t('pages.shop.errDiscountCode') },
                ]}
              >
                <Input
                  disabled={Boolean(target)}
                  placeholder="OFF20"
                  onChange={(event) => form.setFieldValue('code', event.target.value.toUpperCase())}
                />
              </Form.Item>
            </Col>
            <Col xs={24} sm={7}>
              <Form.Item name="kind" label={t('pages.shop.discountKind')}>
                <Select
                  options={[
                    { value: 'percent', label: t('pages.shop.kindPercent') },
                    { value: 'amount', label: t('pages.shop.kindAmount') },
                  ]}
                />
              </Form.Item>
            </Col>
            <Col xs={24} sm={7}>
              <Form.Item
                name="value"
                label={t('pages.shop.discountValue')}
                rules={[{ required: true, message: t('pages.shop.errDiscountValue') }]}
              >
                <InputNumber min={1} precision={0} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={8}>
              <Form.Item
                name="maxUses"
                label={t('pages.shop.discountMaxUses')}
                extra={t('pages.shop.discountUnlimitedHint')}
              >
                <InputNumber min={0} precision={0} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={8}>
              <Form.Item name="perUserMax" label={t('pages.shop.discountPerUser')}>
                <InputNumber min={1} precision={0} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={8}>
              <Form.Item name="minPrice" label={t('pages.shop.discountMinPrice')}>
                <InputNumber
                  min={0}
                  precision={0}
                  style={{ width: '100%' }}
                  addonAfter={t('pages.shop.currency')}
                />
              </Form.Item>
            </Col>
            <Col xs={24} sm={12}>
              <Form.Item
                name="expiresAt"
                label={t('pages.shop.discountExpires')}
                extra={t('pages.shop.discountExpiresHint')}
              >
                <DatePicker showTime allowClear style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={12}>
              <Form.Item
                name="firstOrder"
                label={t('pages.shop.discountFirstOrder')}
                extra={t('pages.shop.discountFirstOrderHint')}
                valuePropName="checked"
              >
                <Switch checkedChildren={t('enabled')} unCheckedChildren={t('disabled')} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={12}>
              <Form.Item
                name="enable"
                label={t('pages.shop.discountStatus')}
                valuePropName="checked"
              >
                <Switch checkedChildren={t('enabled')} unCheckedChildren={t('disabled')} />
              </Form.Item>
            </Col>
            <Col xs={24}>
              <Form.Item name="plans" label={t('pages.shop.discountPlans')}>
                <Select
                  mode="multiple"
                  allowClear
                  optionFilterProp="label"
                  tagRender={selectTagRender}
                  options={planOptions}
                  placeholder={t('pages.shop.discountScopeAll')}
                />
              </Form.Item>
            </Col>
            <Col xs={24}>
              <Form.Item name="categories" label={t('pages.shop.discountCategories')}>
                <Select
                  mode="tags"
                  allowClear
                  tagRender={selectTagRender}
                  options={categoryOptions}
                  placeholder={t('pages.shop.discountScopeAll')}
                />
              </Form.Item>
            </Col>
          </Row>
        </Form>
      </Modal>
    </>
  );
}
