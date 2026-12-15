import { Suspense } from 'react';
import { createBrowserRouter, type RouteObject } from 'react-router';
import { Spin } from 'antd';

import PanelLayout from '@/layouts/PanelLayout';
import { PANEL_ROUTES, type PanelRoute } from '@/routes/panelRoutes';
import { useCurrentUser } from '@/hooks/useCurrentUser';

function PermissionGate({ route, children }: { route: PanelRoute; children: React.ReactNode }) {
  const { loaded, can } = useCurrentUser();
  if (!loaded) {
    return (
      <div
        style={{
          display: 'flex',
          justifyContent: 'center',
          alignItems: 'center',
          minHeight: '60vh',
        }}
      >
        <Spin size="large" />
      </div>
    );
  }
  if (can(route.permission)) {
    return <>{children}</>;
  }
  // A user without this section is sent to the first page they may open.
  const fallback = PANEL_ROUTES.find((r) => can(r.permission))?.path;
  if (typeof window !== 'undefined' && fallback && fallback !== route.path) {
    window.location.replace(
      `${window.X_UI_BASE_PATH || '/'}panel${fallback === '/' ? '' : fallback}`.replace(
        /\/{2,}/g,
        '/',
      ),
    );
  }
  return null;
}

function withSuspense(node: React.ReactNode) {
  return (
    <Suspense
      fallback={
        <div
          style={{
            display: 'flex',
            justifyContent: 'center',
            alignItems: 'center',
            minHeight: '60vh',
          }}
        >
          <Spin size="large" />
        </div>
      }
    >
      {node}
    </Suspense>
  );
}

export const routes: RouteObject[] = [
  {
    path: '/',
    element: <PanelLayout />,
    children: PANEL_ROUTES.map((route) => {
      const element = withSuspense(
        <PermissionGate route={route}>
          <route.component />
        </PermissionGate>,
      );
      return route.path === '/' ? { index: true, element } : { path: route.path.slice(1), element };
    }),
  },
];

function computeBasename() {
  const raw = (typeof window !== 'undefined' && window.X_UI_BASE_PATH) || '/';
  const trimmed = raw.replace(/\/+$/, '');
  return `${trimmed}/panel`;
}

export const router = createBrowserRouter(routes, {
  basename: computeBasename(),
});
