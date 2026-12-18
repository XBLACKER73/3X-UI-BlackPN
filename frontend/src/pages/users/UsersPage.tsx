import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Button,
  Card,
  Checkbox,
  Col,
  ConfigProvider,
  Form,
  Input,
  Layout,
  Modal,
  Popconfirm,
  Row,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import { DeleteOutlined, EditOutlined, PlusOutlined, TeamOutlined } from '@ant-design/icons';

import AppSidebar from '@/layouts/AppSidebar';
import { useTheme } from '@/hooks/useTheme';
import { HttpUtil } from '@/utils';

const ALL_PERMISSIONS = [
  'dashboard',
  'inbounds',
  'clients',
  'shop',
  'nodes',
  'hosts',
  'xray',
  'settings',
  'users',
  'audit',
  'tickets',
] as const;

interface PanelUser {
  id: number;
  username: string;
  role: string;
  permissions: string[];
  disabled: boolean;
  createdAt?: number;
}

interface UserFormValues {
  username: string;
  password?: string;
  role: string;
  permissions: string[];
  disabled?: boolean;
}

const USERS_KEY = ['panel', 'users'] as const;

async function fetchUsers(): Promise<PanelUser[]> {
  const msg = await HttpUtil.get<PanelUser[]>('/panel/api/users', undefined, { silent: true });
  if (!msg.success) throw new Error(msg.msg || 'Failed to load users');
  return msg.obj ?? [];
}

export default function UsersPage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const queryClient = useQueryClient();
  const [messageApi, contextHolder] = message.useMessage();
  const [form] = Form.useForm<UserFormValues>();
  const [editing, setEditing] = useState<PanelUser | null>(null);
  const [modalOpen, setModalOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const role = Form.useWatch('role', form);

  const usersQuery = useQuery({ queryKey: USERS_KEY, queryFn: fetchUsers });
  const users = usersQuery.data ?? [];

  const pageClass = useMemo(() => {
    const classes = ['users-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const openCreate = () => {
    setEditing(null);
    form.setFieldsValue({
      username: '',
      password: '',
      role: 'support',
      permissions: [],
      disabled: false,
    });
    setModalOpen(true);
  };

  const openEdit = (user: PanelUser) => {
    setEditing(user);
    form.setFieldsValue({
      username: user.username,
      password: '',
      role: user.role,
      permissions: user.permissions.filter((p) => p !== 'users'),
      disabled: user.disabled,
    });
    setModalOpen(true);
  };

  const save = async (values: UserFormValues) => {
    setSaving(true);
    try {
      const payload = {
        username: values.username.trim(),
        password: values.password ?? '',
        role: values.role,
        permissions: values.permissions ?? [],
        disabled: Boolean(values.disabled),
      };
      const msg = editing
        ? await HttpUtil.post<PanelUser>(`/panel/api/users/${editing.id}/update`, payload, {
            headers: { 'Content-Type': 'application/json' },
          })
        : await HttpUtil.post<PanelUser>('/panel/api/users', payload, {
            headers: { 'Content-Type': 'application/json' },
          });
      if (msg.success) {
        messageApi.success(msg.msg || t('pages.users.saved'));
        setModalOpen(false);
        await queryClient.invalidateQueries({ queryKey: USERS_KEY });
      } else {
        messageApi.error(msg.msg || t('somethingWentWrong'));
      }
    } finally {
      setSaving(false);
    }
  };

  const remove = async (user: PanelUser) => {
    const msg = await HttpUtil.post(`/panel/api/users/${user.id}/delete`);
    if (msg.success) {
      messageApi.success(msg.msg || t('pages.users.deleted'));
      await queryClient.invalidateQueries({ queryKey: USERS_KEY });
    } else {
      messageApi.error(msg.msg || t('somethingWentWrong'));
    }
  };

  const roleLabel = (value: string) => t(`pages.users.roles.${value}`);
  const permLabel = (value: string) => t(`pages.users.perms.${value}`);

  const columns = [
    {
      title: t('pages.users.username'),
      dataIndex: 'username',
      render: (name: string, row: PanelUser) => (
        <Space>
          <strong>{name}</strong>
          {row.disabled && <Tag color="red">{t('pages.users.disabled')}</Tag>}
        </Space>
      ),
    },
    {
      title: t('pages.users.role'),
      dataIndex: 'role',
      width: 150,
      render: (value: string) => (
        <Tag color={value === 'owner' ? 'gold' : value === 'admin' ? 'blue' : 'default'}>
          {roleLabel(value)}
        </Tag>
      ),
    },
    {
      title: t('pages.users.permissions'),
      dataIndex: 'permissions',
      render: (list: string[]) => (
        <Space size={[4, 4]} wrap>
          {list.map((p) => (
            <Tag key={p}>{permLabel(p)}</Tag>
          ))}
        </Space>
      ),
    },
    {
      title: '',
      key: 'actions',
      width: 160,
      render: (_: unknown, row: PanelUser) => (
        <Space size="small">
          <Button size="small" icon={<EditOutlined aria-hidden />} onClick={() => openEdit(row)}>
            {t('pages.users.edit')}
          </Button>
          <Popconfirm
            title={t('pages.users.deleteConfirm')}
            okText={t('pages.users.delete')}
            cancelText={t('pages.users.cancel')}
            onConfirm={() => void remove(row)}
          >
            <Button size="small" danger icon={<DeleteOutlined aria-hidden />} />
          </Popconfirm>
        </Space>
      ),
    },
  ];

  const editablePermissions = ALL_PERMISSIONS.filter((p) => p !== 'users');
  const isOwnerRole = role === 'owner' || !role;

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
                  <TeamOutlined aria-hidden />
                  {t('pages.users.title')}
                </Space>
              }
              extra={
                <Button type="primary" icon={<PlusOutlined aria-hidden />} onClick={openCreate}>
                  {t('pages.users.add')}
                </Button>
              }
            >
              <Typography.Paragraph type="secondary">{t('pages.users.hint')}</Typography.Paragraph>
              {usersQuery.isError && (
                <Typography.Text type="danger" role="alert">
                  {usersQuery.error instanceof Error
                    ? usersQuery.error.message
                    : t('somethingWentWrong')}
                </Typography.Text>
              )}
              <Table<PanelUser>
                rowKey="id"
                size="small"
                columns={columns}
                dataSource={users}
                loading={usersQuery.isFetching}
                pagination={false}
                scroll={{ x: 760 }}
              />
            </Card>
          </Layout.Content>
        </Layout>
      </Layout>

      <Modal
        open={modalOpen}
        title={editing ? t('pages.users.edit') : t('pages.users.add')}
        onCancel={() => setModalOpen(false)}
        onOk={() => form.submit()}
        confirmLoading={saving}
        okText={t('pages.users.save')}
        cancelText={t('pages.users.cancel')}
        destroyOnHidden
      >
        <Form form={form} layout="vertical" onFinish={(values) => void save(values)}>
          <Row gutter={12}>
            <Col xs={24} sm={12}>
              <Form.Item
                name="username"
                label={t('pages.users.username')}
                rules={[{ required: true, message: t('pages.users.usernameRequired') }]}
              >
                <Input autoComplete="off" />
              </Form.Item>
            </Col>
            <Col xs={24} sm={12}>
              <Form.Item
                name="password"
                label={t('pages.users.password')}
                rules={
                  editing ? [] : [{ required: true, message: t('pages.users.passwordRequired') }]
                }
                extra={editing ? t('pages.users.passwordKeep') : undefined}
              >
                <Input.Password autoComplete="new-password" />
              </Form.Item>
            </Col>
            <Col xs={24} sm={12}>
              <Form.Item name="role" label={t('pages.users.role')} rules={[{ required: true }]}>
                <Select
                  options={['owner', 'admin', 'support'].map((value) => ({
                    value,
                    label: roleLabel(value),
                  }))}
                />
              </Form.Item>
            </Col>
            <Col xs={24} sm={12}>
              <Form.Item
                name="disabled"
                label={t('pages.users.accountStatus')}
                valuePropName="checked"
              >
                <Switch
                  checkedChildren={t('pages.users.disabled')}
                  unCheckedChildren={t('pages.users.active')}
                />
              </Form.Item>
            </Col>
            <Col span={24}>
              <Form.Item
                name="permissions"
                label={t('pages.users.permissions')}
                extra={isOwnerRole ? t('pages.users.ownerAll') : t('pages.users.permissionsHint')}
              >
                <Checkbox.Group disabled={isOwnerRole} style={{ width: '100%' }}>
                  <Row gutter={[8, 8]}>
                    {editablePermissions.map((perm) => (
                      <Col xs={12} sm={8} key={perm}>
                        <Checkbox value={perm}>{permLabel(perm)}</Checkbox>
                      </Col>
                    ))}
                  </Row>
                </Checkbox.Group>
              </Form.Item>
            </Col>
          </Row>
        </Form>
      </Modal>
    </ConfigProvider>
  );
}
