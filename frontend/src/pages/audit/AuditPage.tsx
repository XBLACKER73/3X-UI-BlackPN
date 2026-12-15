import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Button,
  Card,
  ConfigProvider,
  Input,
  Layout,
  Popconfirm,
  Space,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import { ClearOutlined, FileSearchOutlined, ReloadOutlined } from '@ant-design/icons';

import AppSidebar from '@/layouts/AppSidebar';
import { useTheme } from '@/hooks/useTheme';
import { useCurrentUser } from '@/hooks/useCurrentUser';
import { HttpUtil } from '@/utils';

interface AuditEntry {
  id: number;
  userId: number;
  username: string;
  method: string;
  path: string;
  status: number;
  ip: string;
  createdAt: number;
}

interface AuditPageResult {
  items: AuditEntry[];
  total: number;
}

const AUDIT_KEY = ['panel', 'audit'] as const;

async function fetchAudit(q: string): Promise<AuditPageResult> {
  const msg = await HttpUtil.get<AuditPageResult>(
    '/panel/api/audit',
    { limit: 200, offset: 0, q },
    { silent: true },
  );
  if (!msg.success) throw new Error(msg.msg || 'Failed to load audit logs');
  return msg.obj ?? { items: [], total: 0 };
}

export default function AuditPage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const { user } = useCurrentUser();
  const queryClient = useQueryClient();
  const [messageApi, contextHolder] = message.useMessage();
  const [filter, setFilter] = useState('');
  const [appliedFilter, setAppliedFilter] = useState('');

  const auditQuery = useQuery({
    queryKey: [...AUDIT_KEY, appliedFilter],
    queryFn: () => fetchAudit(appliedFilter),
  });

  const pageClass = useMemo(() => {
    const classes = ['audit-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const clear = async () => {
    const msg = await HttpUtil.post('/panel/api/audit/clear');
    if (msg.success) {
      messageApi.success(msg.msg || t('pages.audit.cleared'));
      await queryClient.invalidateQueries({ queryKey: AUDIT_KEY });
    } else {
      messageApi.error(msg.msg || t('somethingWentWrong'));
    }
  };

  const columns = [
    {
      title: t('pages.audit.time'),
      dataIndex: 'createdAt',
      width: 180,
      render: (v: number) => (v ? new Date(v).toLocaleString() : ''),
    },
    {
      title: t('pages.audit.user'),
      dataIndex: 'username',
      width: 160,
      render: (v: string) => v || '—',
    },
    {
      title: t('pages.audit.method'),
      dataIndex: 'method',
      width: 90,
      render: (v: string) => <Tag>{v}</Tag>,
    },
    { title: t('pages.audit.path'), dataIndex: 'path', ellipsis: true },
    { title: t('pages.audit.status'), dataIndex: 'status', width: 90 },
    { title: t('pages.audit.ip'), dataIndex: 'ip', width: 130 },
  ];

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
                  <FileSearchOutlined aria-hidden />
                  {t('pages.audit.title')}
                </Space>
              }
              extra={
                <Space>
                  <Input.Search
                    allowClear
                    aria-label={t('pages.audit.searchPlaceholder')}
                    placeholder={t('pages.audit.searchPlaceholder')}
                    value={filter}
                    onChange={(event) => setFilter(event.target.value)}
                    onSearch={(value) => setAppliedFilter(value)}
                    style={{ width: 240 }}
                  />
                  <Button
                    icon={<ReloadOutlined aria-hidden />}
                    onClick={() => void auditQuery.refetch()}
                    loading={auditQuery.isFetching}
                  />
                  {user?.isOwner && (
                    <Popconfirm
                      title={t('pages.audit.clearConfirm')}
                      okText={t('pages.audit.clear')}
                      cancelText={t('pages.audit.cancel')}
                      onConfirm={() => void clear()}
                    >
                      <Button danger icon={<ClearOutlined aria-hidden />}>
                        {t('pages.audit.clear')}
                      </Button>
                    </Popconfirm>
                  )}
                </Space>
              }
            >
              <Typography.Paragraph type="secondary">{t('pages.audit.hint')}</Typography.Paragraph>
              {auditQuery.isError && (
                <Typography.Text type="danger" role="alert">
                  {auditQuery.error instanceof Error
                    ? auditQuery.error.message
                    : t('somethingWentWrong')}
                </Typography.Text>
              )}
              <Table<AuditEntry>
                rowKey="id"
                size="small"
                columns={columns}
                dataSource={auditQuery.data?.items ?? []}
                loading={auditQuery.isFetching}
                pagination={{ pageSize: 50, showSizeChanger: false }}
                scroll={{ x: 820 }}
              />
            </Card>
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}
