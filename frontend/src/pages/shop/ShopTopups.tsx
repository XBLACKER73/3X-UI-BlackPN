import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Card, Popconfirm, Space, Table, Tag, Typography, message } from 'antd';
import { CheckOutlined, CloseOutlined, WalletOutlined } from '@ant-design/icons';

import { HttpUtil } from '@/utils';
import { parseShopTopups, type ShopTopup } from '@/schemas/shop';

const walletKeys = {
  topups: ['shop', 'topups'] as const,
};

async function fetchTopups(): Promise<ShopTopup[]> {
  const msg = await HttpUtil.get('/panel/api/shop/topups', undefined, { silent: true });
  if (!msg.success) throw new Error(msg.msg || 'Failed to load the wallet top-ups');
  return parseShopTopups(msg.obj);
}

const statusKey: Record<string, { key: string; color: string }> = {
  awaiting_receipt: { key: 'pages.shop.statusAwaitingReceipt', color: 'blue' },
  pending: { key: 'pages.shop.statusPending', color: 'gold' },
  approved: { key: 'pages.shop.statusApproved', color: 'green' },
  rejected: { key: 'pages.shop.statusRejected', color: 'red' },
  canceled: { key: 'pages.shop.statusCanceled', color: 'default' },
};

function formatPrice(value: number): string {
  return new Intl.NumberFormat().format(value || 0);
}

function formatDate(value?: number): string {
  if (!value) return '';
  return new Date(value).toLocaleString();
}

// The wallet's charge queue. It only reads and decides requests: the wallet
// settings live in the shop settings form, so one form and one save path stay
// the single source of truth for the stored configuration.
export default function ShopTopups() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const [messageApi, contextHolder] = message.useMessage();
  const [busy, setBusy] = useState<number | null>(null);

  const topupsQuery = useQuery({ queryKey: walletKeys.topups, queryFn: fetchTopups });

  const decide = async (topup: ShopTopup, action: 'approve' | 'reject') => {
    setBusy(topup.id);
    try {
      const msg = await HttpUtil.post(`/panel/api/shop/topups/${topup.id}/${action}`);
      if (msg.success) {
        messageApi.success(msg.msg || t('pages.shop.toasts.save'));
        await queryClient.invalidateQueries({ queryKey: walletKeys.topups });
      } else {
        messageApi.error(msg.msg || t('somethingWentWrong'));
      }
    } finally {
      setBusy(null);
    }
  };

  const columns = [
    {
      title: t('pages.shop.topupId'),
      dataIndex: 'id',
      width: 90,
      render: (id: number) => `#${id}`,
    },
    {
      title: t('pages.shop.topupUser'),
      dataIndex: 'tgUserId',
      width: 160,
      render: (id: number) => <code>{id}</code>,
    },
    {
      title: t('pages.shop.topupAmount'),
      dataIndex: 'amount',
      width: 140,
      render: (amount: number) => `${formatPrice(amount)} ${t('pages.shop.currency')}`,
    },
    {
      title: t('pages.shop.topupStatus'),
      dataIndex: 'status',
      width: 130,
      render: (status: string) => {
        const meta = statusKey[status];
        return meta ? <Tag color={meta.color}>{t(meta.key)}</Tag> : <Tag>{status}</Tag>;
      },
    },
    {
      title: t('pages.shop.topupDate'),
      dataIndex: 'createdAt',
      width: 180,
      render: (value?: number) => formatDate(value),
    },
    {
      title: '',
      key: 'actions',
      width: 190,
      render: (_: unknown, topup: ShopTopup) =>
        topup.status === 'pending' ? (
          <Space size="small">
            <Button
              size="small"
              type="primary"
              icon={<CheckOutlined aria-hidden />}
              loading={busy === topup.id}
              onClick={() => void decide(topup, 'approve')}
            >
              {t('pages.shop.approve')}
            </Button>
            <Popconfirm
              title={t('pages.shop.rejectConfirmTitle')}
              okText={t('pages.shop.reject')}
              cancelText={t('pages.shop.reset')}
              onConfirm={() => void decide(topup, 'reject')}
            >
              <Button
                size="small"
                danger
                icon={<CloseOutlined aria-hidden />}
                loading={busy === topup.id}
              >
                {t('pages.shop.reject')}
              </Button>
            </Popconfirm>
          </Space>
        ) : null,
    },
  ];

  return (
    <>
      {contextHolder}
      <Card
        size="small"
        hoverable
        title={t('pages.shop.topups')}
        extra={<Typography.Text type="secondary">{t('pages.shop.topupsHint')}</Typography.Text>}
      >
        {topupsQuery.isError && (
          <Typography.Text type="danger" role="alert">
            {topupsQuery.error instanceof Error
              ? topupsQuery.error.message
              : t('somethingWentWrong')}
          </Typography.Text>
        )}
        <Table<ShopTopup>
          rowKey="id"
          columns={columns}
          dataSource={topupsQuery.data ?? []}
          loading={topupsQuery.isFetching}
          pagination={false}
          size="small"
          scroll={{ x: 900 }}
          locale={{
            emptyText: (
              <div className="card-empty">
                <WalletOutlined aria-hidden style={{ fontSize: 28, marginBottom: 8 }} />
                <div>{t('pages.shop.noTopups')}</div>
              </div>
            ),
          }}
        />
      </Card>
    </>
  );
}
