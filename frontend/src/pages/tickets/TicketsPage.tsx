import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Button,
  Card,
  ConfigProvider,
  Drawer,
  Input,
  Layout,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import {
  CustomerServiceOutlined,
  DeleteOutlined,
  ReloadOutlined,
  SendOutlined,
} from '@ant-design/icons';

import AppSidebar from '@/layouts/AppSidebar';
import { useTheme } from '@/hooks/useTheme';
import { HttpUtil } from '@/utils';

interface SupportTicket {
  id: number;
  tgUserId: number;
  tgUsername: string;
  department: string;
  subject: string;
  status: string;
  createdAt: number;
  updatedAt: number;
}

interface SupportTicketMessage {
  id: number;
  ticketId: number;
  fromAdmin: boolean;
  author: string;
  body: string;
  createdAt: number;
}

interface TicketDetail {
  ticket: SupportTicket;
  messages: SupportTicketMessage[];
}

const TICKETS_KEY = ['panel', 'tickets'] as const;

async function fetchTickets(status: string, department: string): Promise<SupportTicket[]> {
  const params: Record<string, string | number> = { limit: 200 };
  if (status) params.status = status;
  if (department) params.department = department;
  const msg = await HttpUtil.get<SupportTicket[]>('/panel/api/tickets', params, { silent: true });
  if (!msg.success) throw new Error(msg.msg || 'Failed to load support tickets');
  return Array.isArray(msg.obj) ? msg.obj : [];
}

async function fetchTicket(id: number): Promise<TicketDetail> {
  const msg = await HttpUtil.get<TicketDetail>(
    `/panel/api/tickets/${encodeURIComponent(String(id))}`,
    undefined,
    { silent: true },
  );
  if (!msg.success || !msg.obj) throw new Error(msg.msg || 'Failed to load the ticket');
  return msg.obj;
}

function formatDate(value?: number): string {
  if (!value) return '';
  return new Date(value).toLocaleString();
}

const DEPARTMENTS = ['technical', 'billing', 'sales', 'outage'] as const;

export default function TicketsPage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const queryClient = useQueryClient();
  const [messageApi, contextHolder] = message.useMessage();
  const [statusFilter, setStatusFilter] = useState('');
  const [departmentFilter, setDepartmentFilter] = useState('');
  const [selectedId, setSelectedId] = useState<number | null>(null);
  const [replyBody, setReplyBody] = useState('');
  const [busy, setBusy] = useState(false);

  const ticketsQuery = useQuery({
    queryKey: [...TICKETS_KEY, statusFilter, departmentFilter],
    queryFn: () => fetchTickets(statusFilter, departmentFilter),
  });

  const detailQuery = useQuery({
    queryKey: [...TICKETS_KEY, 'detail', selectedId],
    queryFn: () => fetchTicket(selectedId as number),
    enabled: selectedId !== null,
  });

  const pageClass = useMemo(() => {
    const classes = ['tickets-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const invalidate = async () => {
    await queryClient.invalidateQueries({ queryKey: TICKETS_KEY });
  };

  const sendReply = async () => {
    if (selectedId === null || !replyBody.trim()) return;
    setBusy(true);
    try {
      const msg = await HttpUtil.post(
        `/panel/api/tickets/${selectedId}/reply`,
        { body: replyBody.trim() },
        { silent: true, headers: { 'Content-Type': 'application/json' } },
      );
      if (!msg.success) {
        messageApi.error(msg.msg || t('somethingWentWrong'));
        return;
      }
      setReplyBody('');
      messageApi.success(t('pages.tickets.replySent'));
      await invalidate();
    } finally {
      setBusy(false);
    }
  };

  const setTicketStatus = async (ticket: SupportTicket) => {
    const next = ticket.status === 'open' ? 'closed' : 'open';
    setBusy(true);
    try {
      const msg = await HttpUtil.post(
        `/panel/api/tickets/${ticket.id}/status`,
        { status: next },
        { silent: true, headers: { 'Content-Type': 'application/json' } },
      );
      if (!msg.success) {
        messageApi.error(msg.msg || t('somethingWentWrong'));
        return;
      }
      messageApi.success(t('pages.tickets.statusUpdated'));
      await invalidate();
    } finally {
      setBusy(false);
    }
  };

  const deleteTicket = async (id: number) => {
    setBusy(true);
    try {
      const msg = await HttpUtil.post(`/panel/api/tickets/${id}/delete`, undefined, {
        silent: true,
      });
      if (!msg.success) {
        messageApi.error(msg.msg || t('somethingWentWrong'));
        return;
      }
      messageApi.success(t('pages.tickets.deleted'));
      if (selectedId === id) setSelectedId(null);
      await invalidate();
    } finally {
      setBusy(false);
    }
  };

  const statusLabel = (status: string) =>
    status === 'closed' ? t('pages.tickets.statusClosed') : t('pages.tickets.statusOpen');

  const departmentLabel = (department: string) => {
    switch (department) {
      case 'billing':
        return t('pages.tickets.deptBilling');
      case 'sales':
        return t('pages.tickets.deptSales');
      case 'outage':
        return t('pages.tickets.deptOutage');
      default:
        return t('pages.tickets.deptTechnical');
    }
  };

  const columns = [
    {
      title: t('pages.tickets.ticketId'),
      dataIndex: 'id',
      width: 70,
      render: (v: number) => `#${v}`,
    },
    {
      title: t('pages.tickets.customer'),
      key: 'customer',
      width: 170,
      render: (_: unknown, row: SupportTicket) =>
        row.tgUsername ? `@${row.tgUsername}` : String(row.tgUserId),
    },
    {
      title: t('pages.tickets.department'),
      dataIndex: 'department',
      width: 130,
      render: (v: string) => <Tag>{departmentLabel(v)}</Tag>,
    },
    { title: t('pages.tickets.subject'), dataIndex: 'subject', ellipsis: true },
    {
      title: t('pages.tickets.status'),
      dataIndex: 'status',
      width: 100,
      render: (v: string) => (
        <Tag color={v === 'closed' ? 'default' : 'green'}>{statusLabel(v)}</Tag>
      ),
    },
    {
      title: t('pages.tickets.updated'),
      dataIndex: 'updatedAt',
      width: 180,
      render: (v: number) => formatDate(v),
    },
    {
      title: t('pages.tickets.actions'),
      key: 'actions',
      width: 200,
      render: (_: unknown, row: SupportTicket) => (
        <Space size="small">
          <Button size="small" onClick={() => setSelectedId(row.id)}>
            {t('pages.tickets.view')}
          </Button>
          <Popconfirm
            title={t('pages.tickets.deleteConfirm')}
            okText={t('pages.tickets.delete')}
            cancelText={t('pages.tickets.cancel')}
            onConfirm={() => void deleteTicket(row.id)}
          >
            <Button size="small" danger icon={<DeleteOutlined aria-hidden />} />
          </Popconfirm>
        </Space>
      ),
    },
  ];

  const detail = detailQuery.data;
  const ticket = detail?.ticket ?? null;
  const messages = detail?.messages ?? [];

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {contextHolder}
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Card
              size="small"
              title={
                <Space>
                  <CustomerServiceOutlined aria-hidden />
                  {t('pages.tickets.title')}
                </Space>
              }
              extra={
                <Space wrap>
                  <Select
                    aria-label={t('pages.tickets.status')}
                    value={statusFilter}
                    onChange={setStatusFilter}
                    style={{ width: 140 }}
                    options={[
                      { value: '', label: t('pages.tickets.statusAll') },
                      { value: 'open', label: t('pages.tickets.statusOpen') },
                      { value: 'closed', label: t('pages.tickets.statusClosed') },
                    ]}
                  />
                  <Select
                    aria-label={t('pages.tickets.department')}
                    value={departmentFilter}
                    onChange={setDepartmentFilter}
                    style={{ width: 150 }}
                    options={[
                      { value: '', label: t('pages.tickets.departmentAll') },
                      ...DEPARTMENTS.map((department) => ({
                        value: department,
                        label: departmentLabel(department),
                      })),
                    ]}
                  />
                  <Button
                    icon={<ReloadOutlined aria-hidden />}
                    loading={ticketsQuery.isFetching}
                    onClick={() => void ticketsQuery.refetch()}
                  />
                </Space>
              }
            >
              <Typography.Paragraph type="secondary">
                {t('pages.tickets.hint')}
              </Typography.Paragraph>
              {ticketsQuery.isError && (
                <Typography.Text type="danger" role="alert">
                  {ticketsQuery.error instanceof Error
                    ? ticketsQuery.error.message
                    : t('somethingWentWrong')}
                </Typography.Text>
              )}
              <Table<SupportTicket>
                rowKey="id"
                size="small"
                columns={columns}
                dataSource={ticketsQuery.data ?? []}
                loading={ticketsQuery.isFetching}
                pagination={{ pageSize: 50, showSizeChanger: false }}
                scroll={{ x: 980 }}
                locale={{ emptyText: t('pages.tickets.noTickets') }}
              />
            </Card>
          </Layout.Content>
        </Layout>
      </Layout>

      <Drawer
        open={selectedId !== null}
        onClose={() => {
          setSelectedId(null);
          setReplyBody('');
        }}
        size={560}
        destroyOnHidden
        title={
          ticket
            ? `#${ticket.id} · ${ticket.subject || departmentLabel(ticket.department)}`
            : t('pages.tickets.title')
        }
        extra={
          ticket ? (
            <Space size="small">
              <Button size="small" loading={busy} onClick={() => void setTicketStatus(ticket)}>
                {ticket.status === 'open'
                  ? t('pages.tickets.closeTicket')
                  : t('pages.tickets.reopenTicket')}
              </Button>
              <Popconfirm
                title={t('pages.tickets.deleteConfirm')}
                okText={t('pages.tickets.delete')}
                cancelText={t('pages.tickets.cancel')}
                onConfirm={() => void deleteTicket(ticket.id)}
              >
                <Button size="small" danger icon={<DeleteOutlined aria-hidden />}>
                  {t('pages.tickets.delete')}
                </Button>
              </Popconfirm>
            </Space>
          ) : null
        }
      >
        {detailQuery.isError && (
          <Typography.Text type="danger" role="alert">
            {detailQuery.error instanceof Error
              ? detailQuery.error.message
              : t('somethingWentWrong')}
          </Typography.Text>
        )}
        {ticket && (
          <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
            <Space wrap size="small">
              <Tag color={ticket.status === 'closed' ? 'default' : 'green'}>
                {statusLabel(ticket.status)}
              </Tag>
              <Tag>{departmentLabel(ticket.department)}</Tag>
              <Typography.Text type="secondary">
                {ticket.tgUsername ? `@${ticket.tgUsername}` : `ID ${ticket.tgUserId}`}
              </Typography.Text>
            </Space>

            <Typography.Text strong>{t('pages.tickets.messages')}</Typography.Text>
            {messages.length === 0 ? (
              <Typography.Text type="secondary">{t('pages.tickets.noMessages')}</Typography.Text>
            ) : (
              <Space orientation="vertical" size="small" style={{ width: '100%' }}>
                {messages.map((entry) => (
                  <div
                    key={entry.id}
                    style={{
                      padding: '8px 10px',
                      borderRadius: 8,
                      border: '1px solid rgba(128, 128, 128, 0.25)',
                      background: entry.fromAdmin ? 'rgba(22, 119, 255, 0.08)' : undefined,
                    }}
                  >
                    <Space size="small" wrap>
                      <Typography.Text strong>
                        {entry.fromAdmin
                          ? entry.author || t('pages.tickets.fromSupport')
                          : entry.author || t('pages.tickets.fromCustomer')}
                      </Typography.Text>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        {formatDate(entry.createdAt)}
                      </Typography.Text>
                    </Space>
                    <Typography.Paragraph style={{ whiteSpace: 'pre-wrap', margin: '4px 0 0' }}>
                      {entry.body}
                    </Typography.Paragraph>
                  </div>
                ))}
              </Space>
            )}

            <Space orientation="vertical" size="small" style={{ width: '100%' }}>
              <Input.TextArea
                aria-label={t('pages.tickets.replyPlaceholder')}
                placeholder={t('pages.tickets.replyPlaceholder')}
                rows={3}
                value={replyBody}
                onChange={(event) => setReplyBody(event.target.value)}
              />
              <Button
                type="primary"
                icon={<SendOutlined aria-hidden />}
                loading={busy}
                disabled={!replyBody.trim()}
                onClick={() => void sendReply()}
              >
                {t('pages.tickets.send')}
              </Button>
            </Space>
          </Space>
        )}
      </Drawer>
    </ConfigProvider>
  );
}
