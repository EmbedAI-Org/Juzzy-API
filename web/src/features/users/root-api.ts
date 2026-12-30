import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

export interface RootUserRow {
  id: number
  username: string
  display_name?: string
  email?: string
  role: number
  status: number
  quota: number
  group?: string
  tenant_id: number
  tenant_code: string
  tenant_name: string
  tenant_type: string
  tenant_identity: string
  is_root: boolean
  created_at?: number
  last_login_at?: number
}

export interface RootUserListParams {
  keyword?: string
  tenant_id?: number
  status?: number
  p?: number
  page_size?: number
}

interface Envelope<T> {
  success: boolean
  message?: string
  data?: T
}

function unwrap<T>(payload: Envelope<T> | undefined, fallback: string): T {
  const result = requireServerSuccess(payload)
  if (!result) throw new Error(fallback)
  return result.data as T
}

export async function listRootUsers(
  params: RootUserListParams = {}
): Promise<{ items: RootUserRow[]; total: number }> {
  const res = await api.get<Envelope<{ items: RootUserRow[]; total: number }>>(
    '/api/admin/users',
    { params }
  )
  return unwrap(res.data, 'Failed to load users')
}

export async function setRootUserStatus(
  id: number,
  status: number
): Promise<void> {
  const res = await api.post<Envelope<{ id: number; status: number }>>(
    `/api/admin/users/${id}/status`,
    { status }
  )
  unwrap(res.data, 'Failed to update user status')
}

export async function resetRootUserPassword(
  id: number,
  password: string
): Promise<{ revoked_access_tokens: number }> {
  const res = await api.post<Envelope<{ revoked_access_tokens: number }>>(
    `/api/admin/users/${id}/reset-password`,
    { password }
  )
  return unwrap(res.data, 'Failed to reset password')
}
