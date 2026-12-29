export type TenantType = 'platform' | 'distributor' | 'compute_center'

export type TenantDomainPurpose = 'site' | 'api'

export type TenantDomainStatus =
  | 'pending'
  | 'active'
  | 'grace'
  | 'retired'
  | 'released'

export interface Tenant {
  id: number
  code: string
  type: TenantType
  name: string
  platform_name: string
  logo_url: string
  status: number
  active_domain_id: number | null
  active_api_domain_id: number | null
  brand_config: string
  created_at: number
  updated_at: number
}

export interface TenantDomain {
  id: number
  tenant_id: number | null
  host: string
  public_origin: string
  purpose: TenantDomainPurpose
  grace_until: number | null
  status: TenantDomainStatus
  domain_verified_at: number | null
  first_enabled_at: number | null
  retired_at: number | null
  verification_expires_at: number | null
  version: number
  created_at: number
  updated_at: number
}

export interface TenantMember {
  id: number
  tenant_id: number
  user_id: number
  role: string
  created_at: number
  username?: string
  email?: string
  status?: number
}

export interface TenantOwnerInvitation {
  id: number
  tenant_id: number
  user_id: number
  normalized_email: string
  expires_at: number
  status: string
  created_root_id: number
  accepted_at: number | null
  version: number
  created_at: number
}

export interface TenantOwnerAccountPayload {
  username: string
  password: string
}

export interface TenantOwnerAccountResult {
  tenant_id: number
  user_id: number
  username: string
  email: string
  status: number
  role: string
  revoked_invitations: number
}

export interface TenantOwnerInvitationResult {
  invitation: TenantOwnerInvitation
  user: {
    id: number
    username: string
    email: string
  }
  token: string
  activation_path: string
  site_host: string
  site_origin: string
  expires_at: number
}

export interface DomainVerificationChallenge {
  domain_id: number
  host: string
  purpose: TenantDomainPurpose
  method: string
  record_key: string
  token: string
  expires_at: number
}

export interface SettlementBeneficiary {
  id: number
  type: string
  code: string
  tenant_id: number | null
  investor_ref: string
  status: string
  created_at: number
}

export interface SettlementRule {
  id: number
  scope_id: number
  valid_from: number
  valid_to: number | null
  version: number
  status: string
  created_at: number
}

export interface SettlementRuleItem {
  id: number
  rule_id: number
  beneficiary_id: number
  ratio_bps: number
  sort_order: number
  created_at: number
}

export interface SettlementRuleView {
  scope: {
    id: number
    tenant_id: number
    rule_type: string
    scope_key: string
    status: string
  }
  rule: SettlementRule | null
  items: SettlementRuleItem[]
  beneficiaries: SettlementBeneficiary[]
}

export interface TenantDetail {
  tenant: Tenant
  domains: TenantDomain[]
  members: TenantMember[]
  default_rule?: SettlementRuleView
}

export interface CreateTenantPayload {
  code: string
  type: Exclude<TenantType, 'platform'>
  name: string
  platform_name?: string
  logo_url?: string
  prefix?: string
  root_domain?: string
  site_host?: string
  api_host?: string
}

export interface UpdateTenantPayload {
  name?: string
  platform_name?: string
  logo_url?: string
  brand_config?: string
}

export interface BindDomainPayload {
  purpose: TenantDomainPurpose
  host: string
  public_origin?: string
}

export interface SettlementRuleItemPayload {
  beneficiary_id?: number
  type?: string
  code?: string
  tenant_id?: number
  investor_ref?: string
  ratio_bps: number
}

export interface SettlementRulePayload {
  valid_from?: number
  valid_to?: number | null
  items: SettlementRuleItemPayload[]
}

export interface TransferDomainPayload {
  from_tenant_id: number
  domain_id: number
  reason: string
  verification_ref: string
}

export interface TenantSettingDefinition {
  key: string
  category: string
  scope: 'global_unique' | 'tenant_override' | 'root_managed'
  value_type: 'string' | 'bool' | 'json'
  root_option?: string
}

export type TenantSettingValues = Record<string, unknown>

export interface TenantSettingsResponse {
  whitelist?: TenantSettingDefinition[]
  values: TenantSettingValues
  overrides: TenantSettingValues
}

export interface TenantUserRow {
  id: number
  username: string
  display_name: string
  email: string
  role: number
  status: number
  quota: number
  used_quota: number
  group: string
  created_at: number
}

export interface TenantRedemptionRow {
  id: number
  name: string
  status: number
  quota: number
  count: number
  created_time: number
  redeemed_time: number
  expired_time: number
  used_user_id: number
}

export interface TenantReport {
  tenant_id: number
  user_count: number
  quota_sum: number
  used_quota_sum: number
}

export interface TenantModelRow {
  model_name?: string
  model?: string
  description?: string
  [key: string]: unknown
}

export interface PagedResult<T> {
  items: T[]
  total: number
  page?: number
  page_size?: number
}

export interface InvitationVerifyResult {
  email: string
  username: string
  expires_at: number
}

export interface InvitationActivateResult {
  username: string
  email: string
}
