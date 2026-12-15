import { useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';

import { HttpUtil } from '@/utils';

export interface CurrentUser {
  id: number;
  username: string;
  role: string;
  permissions: string[];
  isOwner: boolean;
}

export const CURRENT_USER_KEY = ['panel', 'current-user'] as const;

export async function fetchCurrentUser(): Promise<CurrentUser> {
  const msg = await HttpUtil.get<Partial<CurrentUser>>('/panel/api/users/me', undefined, {
    silent: true,
  });
  if (!msg.success || !msg.obj) {
    throw new Error(msg.msg || 'Failed to load the current user');
  }
  const raw = msg.obj;
  return {
    id: Number(raw.id ?? 0),
    username: String(raw.username ?? ''),
    role: String(raw.role ?? ''),
    permissions: Array.isArray(raw.permissions) ? raw.permissions.map(String) : [],
    isOwner: Boolean(raw.isOwner),
  };
}

/** Returns the signed-in panel user and a section-permission checker for the UI. */
export function useCurrentUser() {
  const query = useQuery({
    queryKey: CURRENT_USER_KEY,
    queryFn: fetchCurrentUser,
    staleTime: 60_000,
    retry: false,
  });
  const user = query.data ?? null;
  const can = useMemo(
    () => (permission?: string) => {
      if (!permission) return true;
      if (!user) return false;
      return user.isOwner || user.permissions.includes(permission);
    },
    [user],
  );
  return { user, loaded: query.isFetched, can };
}
