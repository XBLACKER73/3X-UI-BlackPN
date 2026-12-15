import { lazy } from 'react';
import type { ComponentType } from 'react';
import {
  ApiOutlined,
  ClusterOutlined,
  CustomerServiceOutlined,
  DashboardOutlined,
  ExportOutlined,
  FileSearchOutlined,
  GlobalOutlined,
  ImportOutlined,
  LinkOutlined,
  SettingOutlined,
  ShoppingCartOutlined,
  SwapOutlined,
  TagsOutlined,
  TeamOutlined,
  ToolOutlined,
  UserAddOutlined,
} from '@ant-design/icons';

const IndexPage = lazy(() => import('@/pages/index/IndexPage'));
const InboundsPage = lazy(() => import('@/pages/inbounds/InboundsPage'));
const ClientsPage = lazy(() => import('@/pages/clients/ClientsPage'));
const GroupsPage = lazy(() => import('@/pages/groups/GroupsPage'));
const NodesPage = lazy(() => import('@/pages/nodes/NodesPage'));
const HostsPage = lazy(() => import('@/pages/hosts/HostsPage'));
const ShopPage = lazy(() => import('@/pages/shop/ShopPage'));
const SettingsPage = lazy(() => import('@/pages/settings/SettingsPage'));
const XrayPage = lazy(() => import('@/pages/xray/XrayPage'));
const ApiDocsPage = lazy(() => import('@/pages/api-docs/ApiDocsPage'));
const UsersPage = lazy(() => import('@/pages/users/UsersPage'));
const AuditPage = lazy(() => import('@/pages/audit/AuditPage'));
const TicketsPage = lazy(() => import('@/pages/tickets/TicketsPage'));
const TunnelPage = lazy(() => import('@/pages/tunnel/TunnelPage'));

export interface PanelRoute {
  path: string;
  titleKey: string;
  icon: ComponentType;
  component: ComponentType;
  /** Section permission required to open this page; absent means every signed-in user. */
  permission?: string;
}

export interface PanelMenuGroup {
  key: string;
  titleKey: string;
  /** Routes shown under this submenu, in display order. */
  paths: string[];
}

// The router, the sidebar, the page titles and the command palette all read this list, so a
// page cannot go missing from one of them.
export const PANEL_ROUTES: PanelRoute[] = [
  {
    path: '/',
    titleKey: 'menu.dashboard',
    icon: DashboardOutlined,
    component: IndexPage,
    permission: 'dashboard',
  },
  {
    path: '/inbounds',
    titleKey: 'menu.inbounds',
    icon: ImportOutlined,
    component: InboundsPage,
    permission: 'inbounds',
  },
  {
    path: '/clients',
    titleKey: 'menu.clients',
    icon: TeamOutlined,
    component: ClientsPage,
    permission: 'clients',
  },
  {
    path: '/groups',
    titleKey: 'menu.groups',
    icon: TagsOutlined,
    component: GroupsPage,
    permission: 'clients',
  },
  {
    path: '/shop',
    titleKey: 'menu.shop',
    icon: ShoppingCartOutlined,
    component: ShopPage,
    permission: 'shop',
  },
  {
    path: '/nodes',
    titleKey: 'menu.nodes',
    icon: ClusterOutlined,
    component: NodesPage,
    permission: 'nodes',
  },
  {
    path: '/hosts',
    titleKey: 'menu.hosts',
    icon: GlobalOutlined,
    component: HostsPage,
    permission: 'hosts',
  },
  {
    path: '/tunnel',
    titleKey: 'menu.tunnel',
    icon: LinkOutlined,
    component: TunnelPage,
    permission: 'settings',
  },
  {
    path: '/outbound',
    titleKey: 'menu.outbounds',
    icon: ExportOutlined,
    component: XrayPage,
    permission: 'xray',
  },
  {
    path: '/routing',
    titleKey: 'menu.routing',
    icon: SwapOutlined,
    component: XrayPage,
    permission: 'xray',
  },
  {
    path: '/settings',
    titleKey: 'menu.settings',
    icon: SettingOutlined,
    component: SettingsPage,
    permission: 'settings',
  },
  {
    path: '/xray',
    titleKey: 'menu.xray',
    icon: ToolOutlined,
    component: XrayPage,
    permission: 'xray',
  },
  {
    path: '/users',
    titleKey: 'menu.users',
    icon: UserAddOutlined,
    component: UsersPage,
    permission: 'users',
  },
  {
    path: '/audit',
    titleKey: 'menu.audit',
    icon: FileSearchOutlined,
    component: AuditPage,
    permission: 'audit',
  },
  {
    path: '/tickets',
    titleKey: 'menu.tickets',
    icon: CustomerServiceOutlined,
    component: TicketsPage,
    permission: 'tickets',
  },
  {
    path: '/api-docs',
    titleKey: 'menu.apiDocs',
    icon: ApiOutlined,
    component: ApiDocsPage,
    permission: 'settings',
  },
];

// Related pages are folded into a small set of top-level submenus so the default sidebar stays
// short. The dashboard stays on its own; every other route belongs to one of these groups.
export const PANEL_MENU_GROUPS: PanelMenuGroup[] = [
  {
    key: 'group:network',
    titleKey: 'menu.sections.network',
    paths: ['/inbounds', '/hosts', '/nodes', '/tunnel'],
  },
  {
    key: 'group:sales',
    titleKey: 'menu.sections.sales',
    paths: ['/clients', '/groups', '/shop'],
  },
  {
    key: 'group:xray',
    titleKey: 'menu.sections.xray',
    paths: ['/xray', '/outbound', '/routing'],
  },
  {
    key: 'group:management',
    titleKey: 'menu.sections.management',
    paths: ['/settings', '/users', '/tickets', '/audit', '/api-docs'],
  },
];

export const PANEL_ROUTE_PATHS = PANEL_ROUTES.map((route) => route.path);

export const PANEL_TITLE_KEYS: Record<string, string> = Object.fromEntries(
  PANEL_ROUTES.map((route) => [route.path, route.titleKey]),
);
