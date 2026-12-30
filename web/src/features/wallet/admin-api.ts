import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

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

export interface CompensationLimitsStatus {
  single_limit_minor: number
  monthly_limit_minor: number
  single_limit_quota: number
  monthly_limit_quota: number
  enabled: boolean
  month: string
  used_quota: number
  used_minor: number
  remaining_quota: number
  config_version: number
}

export interface ManualCompensationRow {
  id: number
  tenant_id: number
  tenant_name?: string
  tenant_code?: string
  user_id: number
  username?: string
  quota: number
  reason: string
  idempotency_key: string
  operator_user_id: number
  operator_username?: string
  limit_config_version: number
  usage_month: string
  funding_lot_id: number
  created_at: number
}

export interface WalletFundingHoldRow {
  id: number
  tenant_id: number
  user_id: number
  user_quota_observed: number
  lot_sum_observed: number
  discrepancy_quota: number
  reason: string
  status: string
  resolved_by?: number
  resolved_at?: number | null
  resolve_note?: string
  created_at?: number
}

export async function getCompensationLimits(): Promise<CompensationLimitsStatus> {
  const res = await api.get<Envelope<CompensationLimitsStatus>>(
    '/api/admin/wallet/compensation-limits'
  )
  return unwrap(res.data, 'Failed to load compensation limits')
}

export async function updateCompensationLimits(payload: {
  single_limit_minor: number
  monthly_limit_minor: number
}): Promise<CompensationLimitsStatus> {
  const res = await api.put<Envelope<CompensationLimitsStatus>>(
    '/api/admin/wallet/compensation-limits',
    payload
  )
  return unwrap(res.data, 'Failed to update compensation limits')
}

export async function listManualCompensations(params: {
  tenant_id?: number
  user_id?: number
  month?: string
  p?: number
  page_size?: number
} = {}): Promise<{ items: ManualCompensationRow[]; total: number }> {
  const res = await api.get<
    Envelope<{ items: ManualCompensationRow[]; total: number }>
  >('/api/admin/wallet/compensations', { params })
  return unwrap(res.data, 'Failed to load manual compensations')
}

export async function issueManualCompensation(payload: {
  tenant_id: number
  user_id: number
  quota: number
  reason: string
  idempotency_key: string
}): Promise<ManualCompensationRow> {
  const res = await api.post<
    Envelope<{ compensation: ManualCompensationRow }>
  >('/api/admin/wallet/compensations', payload)
  return unwrap(res.data, 'Failed to issue compensation').compensation
}

export async function listWalletHolds(params: {
  status?: string
  tenant_id?: number
  user_id?: number
  p?: number
  page_size?: number
} = {}): Promise<{
  items: WalletFundingHoldRow[]
  total: number
  pending_replay_count: number
}> {
  const res = await api.get<
    Envelope<{
      items: WalletFundingHoldRow[]
      total: number
      pending_replay_count: number
    }>
  >('/api/admin/wallet/holds', { params })
  return unwrap(res.data, 'Failed to load wallet holds')
}

export async function reconcileWalletProjection(payload: {
  tenant_id?: number
  user_id?: number
}): Promise<{ total: number; frozen_count: number }> {
  const res = await api.post<
    Envelope<{ total: number; frozen_count: number }>
  >('/api/admin/wallet/reconcile', payload)
  return unwrap(res.data, 'Failed to reconcile wallet projection')
}

export async function resolveWalletHold(
  holdId: number,
  payload: { reason: string; adjustment_note?: string }
): Promise<{ replayed_count: number }> {
  const res = await api.post<Envelope<{ replayed_count: number }>>(
    `/api/admin/wallet/holds/${holdId}/resolve`,
    payload
  )
  return unwrap(res.data, 'Failed to resolve wallet hold')
}
