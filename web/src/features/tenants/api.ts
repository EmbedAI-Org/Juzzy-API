import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  BindDomainPayload,
  CreateTenantPayload,
  DomainVerificationChallenge,
  InvitationActivateResult,
  InvitationVerifyResult,
  PagedResult,
  SettlementRulePayload,
  SettlementRuleView,
  Tenant,
  TenantDetail,
  TenantDomain,
  TenantModelRow,
  TenantOwnerAccountPayload,
  TenantOwnerAccountResult,
  TenantOwnerInvitationResult,
  TenantRedemptionRow,
  TenantReport,
  TenantSettingValues,
  TenantSettingsResponse,
  TenantUserRow,
  TransferDomainPayload,
  UpdateTenantPayload,
} from './types'

interface ApiEnvelope<T> {
  success: boolean
  message?: string
  data?: T
}

function unwrap<T>(payload: ApiEnvelope<T> | undefined, fallback: string): T {
  const result = requireServerSuccess(payload)
  if (!result) {
    throw new Error(fallback)
  }
  return result.data as T
}

export async function listTenants(): Promise<Tenant[]> {
  const res = await api.get<ApiEnvelope<PagedResult<Tenant>>>('/api/admin/tenants')
  return unwrap(res.data, 'Failed to load tenants').items ?? []
}

export async function getTenantDetail(id: number): Promise<TenantDetail> {
  const res = await api.get<ApiEnvelope<TenantDetail>>(`/api/admin/tenants/${id}`)
  return unwrap(res.data, 'Failed to load tenant details')
}

export async function createTenant(
  payload: CreateTenantPayload
): Promise<{ tenant: Tenant; domains: TenantDomain[] }> {
  const res = await api.post<
    ApiEnvelope<{ tenant: Tenant; domains: TenantDomain[] }>
  >('/api/admin/tenants', payload)
  return unwrap(res.data, 'Failed to create tenant')
}

export async function updateTenant(
  id: number,
  payload: UpdateTenantPayload
): Promise<Tenant> {
  const res = await api.put<ApiEnvelope<Tenant>>(`/api/admin/tenants/${id}`, payload)
  return unwrap(res.data, 'Failed to update tenant')
}

export async function getPlatformTenantBrand(
  id: number
): Promise<TenantSettingsResponse> {
  const res = await api.get<ApiEnvelope<TenantSettingsResponse>>(
    `/api/admin/tenants/${id}/brand`
  )
  return unwrap(res.data, 'Failed to load platform brand')
}

export async function updatePlatformTenantBrand(
  id: number,
  values: TenantSettingValues
): Promise<TenantSettingsResponse> {
  const res = await api.put<ApiEnvelope<TenantSettingsResponse>>(
    `/api/admin/tenants/${id}/brand`,
    values
  )
  return unwrap(res.data, 'Failed to update platform brand')
}

export async function enableTenant(id: number): Promise<Tenant> {
  const res = await api.post<ApiEnvelope<Tenant>>(`/api/admin/tenants/${id}/enable`)
  return unwrap(res.data, 'Failed to enable tenant')
}

export async function disableTenant(id: number): Promise<Tenant> {
  const res = await api.post<ApiEnvelope<Tenant>>(`/api/admin/tenants/${id}/disable`)
  return unwrap(res.data, 'Failed to disable tenant')
}

export async function softDeleteTenant(id: number): Promise<void> {
  const res = await api.post<ApiEnvelope<{ id: number }>>(
    `/api/admin/tenants/${id}/soft-delete`
  )
  unwrap(res.data, 'Failed to delete tenant')
}

export async function bindTenantDomain(
  id: number,
  payload: BindDomainPayload
): Promise<TenantDomain> {
  const res = await api.post<ApiEnvelope<TenantDomain>>(
    `/api/admin/tenants/${id}/domains`,
    payload
  )
  return unwrap(res.data, 'Failed to bind domain')
}

export async function beginDomainVerification(
  tenantId: number,
  domainId: number
): Promise<DomainVerificationChallenge> {
  const res = await api.post<ApiEnvelope<DomainVerificationChallenge>>(
    `/api/admin/tenants/${tenantId}/domains/${domainId}/verify/begin`
  )
  return unwrap(res.data, 'Failed to start domain verification')
}

export async function confirmDomainVerification(
  tenantId: number,
  domainId: number,
  token: string
): Promise<TenantDomain> {
  const res = await api.post<ApiEnvelope<TenantDomain>>(
    `/api/admin/tenants/${tenantId}/domains/${domainId}/verify/confirm`,
    { token }
  )
  return unwrap(res.data, 'Failed to confirm domain verification')
}

export async function releaseTenantDomain(
  tenantId: number,
  domainId: number
): Promise<TenantDomain> {
  const res = await api.post<ApiEnvelope<TenantDomain>>(
    `/api/admin/tenants/${tenantId}/domains/release`,
    { domain_id: domainId }
  )
  return unwrap(res.data, 'Failed to release domain')
}

export async function transferTenantDomain(
  tenantId: number,
  payload: TransferDomainPayload
): Promise<{ domain_id: number; to_tenant_id: number }> {
  const res = await api.post<ApiEnvelope<{ domain_id: number; to_tenant_id: number }>>(
    `/api/admin/tenants/${tenantId}/domains/transfer`,
    payload
  )
  return unwrap(res.data, 'Failed to transfer domain')
}

export async function createOwnerInvitation(
  tenantId: number,
  email: string
): Promise<TenantOwnerInvitationResult> {
  const res = await api.post<ApiEnvelope<TenantOwnerInvitationResult>>(
    `/api/admin/tenants/${tenantId}/owner-invitation`,
    { email }
  )
  return unwrap(res.data, 'Failed to create owner invitation')
}

export async function createTenantOwner(
  tenantId: number,
  payload: TenantOwnerAccountPayload
): Promise<TenantOwnerAccountResult> {
  const res = await api.post<ApiEnvelope<TenantOwnerAccountResult>>(
    `/api/admin/tenants/${tenantId}/owners`,
    payload
  )
  return unwrap(res.data, 'Failed to create owner account')
}

export async function revokeOwnerInvitation(
  tenantId: number
): Promise<number> {
  const res = await api.post<ApiEnvelope<{ revoked: number }>>(
    `/api/admin/tenants/${tenantId}/owner-invitation/revoke`
  )
  return unwrap(res.data, 'Failed to revoke owner invitation').revoked ?? 0
}

export async function reissueOwnerInvitation(
  tenantId: number
): Promise<TenantOwnerInvitationResult> {
  const res = await api.post<ApiEnvelope<TenantOwnerInvitationResult>>(
    `/api/admin/tenants/${tenantId}/owner-invitation/reissue`
  )
  return unwrap(res.data, 'Failed to reissue owner invitation')
}

export async function upsertSettlementRule(
  tenantId: number,
  payload: SettlementRulePayload
): Promise<SettlementRuleView> {
  const res = await api.post<ApiEnvelope<SettlementRuleView>>(
    `/api/admin/tenants/${tenantId}/settlement-rule`,
    payload
  )
  return unwrap(res.data, 'Failed to save settlement rule')
}

export async function assignTenantOwner(
  tenantId: number,
  userId: number
): Promise<void> {
  const res = await api.post<ApiEnvelope<{ tenant_id: number; user_id: number }>>(
    `/api/admin/tenants/${tenantId}/members`,
    { user_id: userId }
  )
  unwrap(res.data, 'Failed to assign owner')
}

export async function removeTenantOwner(
  tenantId: number,
  userId: number
): Promise<void> {
  const res = await api.delete<ApiEnvelope<{ tenant_id: number; user_id: number }>>(
    `/api/admin/tenants/${tenantId}/members/${userId}`
  )
  unwrap(res.data, 'Failed to remove owner')
}

// ---------------------------------------------------------------------------
// Tenant owner console APIs
// ---------------------------------------------------------------------------

export async function getTenantBrand(): Promise<
  Pick<TenantSettingsResponse, 'values' | 'overrides'>
> {
  const res = await api.get<ApiEnvelope<Pick<TenantSettingsResponse, 'values' | 'overrides'>>>(
    '/api/tenant/brand'
  )
  return unwrap(res.data, 'Failed to load tenant brand')
}

export async function updateTenantBrand(
  values: TenantSettingValues
): Promise<Pick<TenantSettingsResponse, 'values' | 'overrides'>> {
  const res = await api.put<ApiEnvelope<Pick<TenantSettingsResponse, 'values' | 'overrides'>>>(
    '/api/tenant/brand',
    values
  )
  return unwrap(res.data, 'Failed to update tenant brand')
}

export async function getTenantSettings(): Promise<TenantSettingsResponse> {
  const res = await api.get<ApiEnvelope<TenantSettingsResponse>>('/api/tenant/settings')
  return unwrap(res.data, 'Failed to load tenant settings')
}

export async function updateTenantSettings(
  values: TenantSettingValues
): Promise<TenantSettingsResponse> {
  const res = await api.put<ApiEnvelope<TenantSettingsResponse>>(
    '/api/tenant/settings',
    { values }
  )
  return unwrap(res.data, 'Failed to update tenant settings')
}

export async function getTenantUsers(
  page = 1,
  pageSize = 20
): Promise<PagedResult<TenantUserRow>> {
  const res = await api.get<ApiEnvelope<PagedResult<TenantUserRow>>>('/api/tenant/users', {
    params: { p: page, page_size: pageSize },
  })
  return unwrap(res.data, 'Failed to load tenant users')
}

export async function getTenantRedemptions(
  page = 1,
  pageSize = 20
): Promise<PagedResult<TenantRedemptionRow>> {
  const res = await api.get<ApiEnvelope<PagedResult<TenantRedemptionRow>>>(
    '/api/tenant/redemptions',
    { params: { p: page, page_size: pageSize } }
  )
  return unwrap(res.data, 'Failed to load tenant redemptions')
}

export async function invalidateTenantRedemption(id: number): Promise<void> {
  const res = await api.post<ApiEnvelope<{ id: number }>>(
    `/api/tenant/redemptions/${id}/invalidate`
  )
  unwrap(res.data, 'Failed to invalidate redemption')
}

export async function getTenantReports(): Promise<TenantReport> {
  const res = await api.get<ApiEnvelope<TenantReport>>('/api/tenant/reports')
  return unwrap(res.data, 'Failed to load tenant reports')
}

export async function getTenantModels(): Promise<TenantModelRow[]> {
  const res = await api.get<ApiEnvelope<{ items: TenantModelRow[] }>>('/api/tenant/models')
  return unwrap(res.data, 'Failed to load tenant models').items ?? []
}

export async function getTenantChannels(): Promise<Record<string, unknown>[]> {
  const res = await api.get<ApiEnvelope<{ items: Record<string, unknown>[] }>>(
    '/api/tenant/channels'
  )
  return unwrap(res.data, 'Failed to load tenant channels').items ?? []
}

export async function verifyOwnerInvitation(
  token: string
): Promise<InvitationVerifyResult> {
  const res = await api.post<ApiEnvelope<InvitationVerifyResult>>(
    '/api/tenant/invitation/verify',
    { token }
  )
  return unwrap(res.data, 'Failed to verify invitation')
}

export async function activateOwnerInvitation(
  token: string,
  password: string
): Promise<InvitationActivateResult> {
  const res = await api.post<ApiEnvelope<InvitationActivateResult>>(
    '/api/tenant/invitation/activate',
    { token, password }
  )
  return unwrap(res.data, 'Failed to activate owner account')
}
