import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  BindDomainPayload,
  CreateTenantPayload,
  DomainVerificationChallenge,
  ExclusiveSettlementRuleView,
  PagedResult,
  RevenueReportQuery,
  RevenueReportResult,
  PublishExclusiveSettlementRulePayload,
  SettlementRuleOptions,
  SettlementRulePayload,
  SettlementRuleView,
  TenantSettlementRulesResponse,
  Tenant,
  TenantChannelRow,
  TenantDetail,
  TenantDomain,
  TenantModelRow,
  TenantModelSource,
  TenantModelSourcePayload,
  TenantModelStatus,
  TenantModelUpdatePayload,
  TenantOwnerAccountPayload,
  TenantOwnerAccountResult,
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

export async function getTenantSettlementRules(
  tenantId: number
): Promise<TenantSettlementRulesResponse> {
  const res = await api.get<ApiEnvelope<TenantSettlementRulesResponse>>(
    `/api/admin/tenants/${tenantId}/settlement-rules`
  )
  const data = unwrap(res.data, 'Failed to load settlement rules')
  return {
    tenant_id: data.tenant_id,
    default_rule: data.default_rule ?? null,
    exclusive_rules: data.exclusive_rules ?? [],
    options: {
      providers: data.options?.providers ?? [],
      models: data.options?.models ?? [],
      beneficiaries: data.options?.beneficiaries ?? [],
    },
  }
}

export async function getSettlementRuleOptions(
  tenantId: number
): Promise<SettlementRuleOptions> {
  const res = await api.get<ApiEnvelope<SettlementRuleOptions>>(
    `/api/admin/tenants/${tenantId}/settlement-rules/options`
  )
  const data = unwrap(res.data, 'Failed to load settlement rule options')
  return {
    providers: data.providers ?? [],
    models: data.models ?? [],
    beneficiaries: data.beneficiaries ?? [],
  }
}

export async function saveDefaultSettlementRule(
  tenantId: number,
  payload: { items: Array<{ beneficiary_id: number; ratio_bps: number }> }
): Promise<SettlementRuleView> {
  const res = await api.put<ApiEnvelope<SettlementRuleView>>(
    `/api/admin/tenants/${tenantId}/settlement-rules/default`,
    payload
  )
  return unwrap(res.data, 'Failed to save default settlement rule')
}

export async function publishExclusiveSettlementRule(
  tenantId: number,
  payload: PublishExclusiveSettlementRulePayload
): Promise<ExclusiveSettlementRuleView> {
  const res = await api.post<ApiEnvelope<ExclusiveSettlementRuleView>>(
    `/api/admin/tenants/${tenantId}/settlement-rules/exclusive`,
    payload
  )
  return unwrap(res.data, 'Failed to save exclusive settlement rule')
}

export async function disableExclusiveSettlementRule(
  tenantId: number,
  scopeId: number
): Promise<ExclusiveSettlementRuleView> {
  const res = await api.post<ApiEnvelope<ExclusiveSettlementRuleView>>(
    `/api/admin/tenants/${tenantId}/settlement-rules/exclusive/${scopeId}/disable`
  )
  return unwrap(res.data, 'Failed to disable exclusive settlement rule')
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

export async function getTenantReports(): Promise<TenantReport> {
  const res = await api.get<ApiEnvelope<TenantReport>>('/api/tenant/reports')
  return unwrap(res.data, 'Failed to load tenant reports')
}

function cleanRevenueReportParams(
  params: RevenueReportQuery
): Record<string, string | number> {
  const cleaned: Record<string, string | number> = {}
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === '') continue
    cleaned[key] = value as string | number
  }
  return cleaned
}

export async function getTenantRevenueReport(
  params: RevenueReportQuery = {}
): Promise<RevenueReportResult> {
  const res = await api.get<ApiEnvelope<RevenueReportResult>>(
    '/api/tenant/reports/ledger',
    { params: cleanRevenueReportParams(params) }
  )
  return unwrap(res.data, 'Failed to load revenue report')
}

export async function getAdminRevenueReport(
  params: RevenueReportQuery = {}
): Promise<RevenueReportResult> {
  const res = await api.get<ApiEnvelope<RevenueReportResult>>(
    '/api/admin/revenue/reports',
    { params: cleanRevenueReportParams(params) }
  )
  return unwrap(res.data, 'Failed to load revenue report')
}

function filenameFromContentDisposition(
  header: unknown,
  fallback: string
): string {
  if (typeof header !== 'string') return fallback
  const match = /filename="?([^";]+)"?/i.exec(header)
  return match?.[1] ?? fallback
}

function saveRevenueReportBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = filename
  anchor.click()
  URL.revokeObjectURL(url)
}

async function downloadRevenueReport(
  url: string,
  params: RevenueReportQuery
): Promise<void> {
  const res = await api.get<Blob>(url, {
    params: cleanRevenueReportParams(params),
    responseType: 'blob',
  })
  const filename = filenameFromContentDisposition(
    res.headers?.['content-disposition'],
    'revenue-report.csv'
  )
  saveRevenueReportBlob(res.data, filename)
}

export async function downloadTenantRevenueReport(
  params: RevenueReportQuery = {}
): Promise<void> {
  await downloadRevenueReport('/api/tenant/reports/export', params)
}

export async function downloadAdminRevenueReport(
  params: RevenueReportQuery = {}
): Promise<void> {
  await downloadRevenueReport('/api/admin/revenue/reports/export', params)
}

export async function getTenantModels(): Promise<TenantModelRow[]> {
  const res = await api.get<ApiEnvelope<{ items: TenantModelRow[] }>>('/api/tenant/models')
  return unwrap(res.data, 'Failed to load tenant models').items ?? []
}

export async function updateTenantModel(
  modelName: string,
  payload: TenantModelUpdatePayload
): Promise<TenantModelRow> {
  const res = await api.put<ApiEnvelope<{ item: TenantModelRow }>>(
    `/api/tenant/models/${encodeURIComponent(modelName)}`,
    payload
  )
  return unwrap(res.data, 'Failed to update tenant model').item
}

export async function getTenantChannels(): Promise<TenantChannelRow[]> {
  const res = await api.get<ApiEnvelope<{ items: TenantChannelRow[] }>>(
    '/api/tenant/channels'
  )
  return unwrap(res.data, 'Failed to load tenant channels').items ?? []
}

export interface TenantChannelPayload {
  name?: string
  type?: number
  base_url?: string
  key?: string
  models?: string
  group?: string
  priority?: number
  weight?: number
  remark?: string
  status?: number
}

export async function createTenantChannel(
  payload: TenantChannelPayload
): Promise<TenantChannelRow> {
  const res = await api.post<ApiEnvelope<{ channel: TenantChannelRow }>>(
    '/api/tenant/channels',
    payload
  )
  return unwrap(res.data, 'Failed to create channel').channel
}

export async function updateTenantChannel(
  id: number,
  payload: TenantChannelPayload
): Promise<TenantChannelRow> {
  const res = await api.put<ApiEnvelope<{ channel: TenantChannelRow }>>(
    `/api/tenant/channels/${id}`,
    payload
  )
  return unwrap(res.data, 'Failed to update channel').channel
}

export async function updateTenantChannelStatus(
  id: number,
  status: number
): Promise<{ changed: boolean }> {
  const res = await api.post<ApiEnvelope<{ changed: boolean }>>(
    `/api/tenant/channels/${id}/status`,
    { status }
  )
  return unwrap(res.data, 'Failed to update channel status')
}

// ---------------------------------------------------------------------------
// Root tenant model administration APIs
// ---------------------------------------------------------------------------

export async function getAdminTenantModels(
  tenantId: number
): Promise<TenantModelRow[]> {
  const res = await api.get<ApiEnvelope<{ items: TenantModelRow[] }>>(
    `/api/admin/tenants/${tenantId}/models`
  )
  return unwrap(res.data, 'Failed to load tenant models').items ?? []
}

export async function updateAdminTenantModel(
  tenantId: number,
  modelName: string,
  payload: TenantModelUpdatePayload
): Promise<TenantModelRow> {
  const res = await api.put<ApiEnvelope<{ item: TenantModelRow }>>(
    `/api/admin/tenants/${tenantId}/models/${encodeURIComponent(modelName)}`,
    payload
  )
  return unwrap(res.data, 'Failed to update tenant model').item
}

export async function upsertAdminTenantModelSource(
  tenantId: number,
  modelName: string,
  providerTenantId: number,
  payload: TenantModelSourcePayload
): Promise<TenantModelSource> {
  const res = await api.post<ApiEnvelope<{ source: TenantModelSource }>>(
    `/api/admin/tenants/${tenantId}/models/${encodeURIComponent(modelName)}/sources/${providerTenantId}`,
    payload
  )
  return unwrap(res.data, 'Failed to update model source').source
}

export async function deleteAdminTenantModelSource(
  tenantId: number,
  modelName: string,
  providerTenantId: number
): Promise<void> {
  const res = await api.delete<ApiEnvelope<{ deleted: boolean }>>(
    `/api/admin/tenants/${tenantId}/models/${encodeURIComponent(modelName)}/sources/${providerTenantId}`
  )
  unwrap(res.data, 'Failed to remove model source')
}

export type { TenantModelStatus }
