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

export interface SettlementRuleProviderOption {
  id: number
  code: string
  name: string
  type: string
}

export interface SettlementRuleOptions {
  providers: SettlementRuleProviderOption[]
  models: string[]
  beneficiaries: SettlementBeneficiary[]
}

export interface SettlementRuleVersionDetail {
  rule: SettlementRule
  items: SettlementRuleItem[]
  beneficiaries: SettlementBeneficiary[]
}

export interface SettlementScopeDetail {
  id: number
  tenant_id: number
  model_name: string | null
  provider_tenant_id: number | null
  rule_type: string
  specificity: number
  status: string
  scope_key: string
  created_at: number
}

export interface DefaultSettlementRuleAdminView {
  scope?: SettlementScopeDetail | null
  current_rule?: SettlementRuleVersionDetail | null
  history: SettlementRuleVersionDetail[]
}

export interface ExclusiveSettlementRuleView {
  scope: SettlementScopeDetail
  provider_code?: string
  provider_name?: string
  provider_type?: string
  current_rule?: SettlementRuleVersionDetail | null
  history: SettlementRuleVersionDetail[]
}

export interface TenantSettlementRulesResponse {
  tenant_id: number
  default_rule?: DefaultSettlementRuleAdminView | null
  exclusive_rules: ExclusiveSettlementRuleView[]
  options: SettlementRuleOptions
}

export interface PublishExclusiveSettlementRulePayload {
  scope_id?: number
  provider_tenant_id: number
  model_name: string
  items: Array<{ beneficiary_id: number; ratio_bps: number }>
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

export interface TenantReport {
  tenant_id: number
  user_count: number
  quota_sum: number
  used_quota_sum: number
}

export type RevenueReportView = 'events' | 'shares' | 'provider_entries'

export interface RevenueReportScope {
  is_root: boolean
  tenant_id: number
  tenant_type: TenantType | string
}

export interface RevenueReportQuery {
  view?: RevenueReportView
  customer_tenant_id?: number
  provider_tenant_id?: number
  beneficiary_id?: number
  usage_period?: string
  model_name?: string
  event_type?: string
  entry_type?: string
  operation_id?: string
  start_timestamp?: number
  end_timestamp?: number
  created_from?: number
  created_to?: number
  page?: number
  page_size?: number
}

export interface RevenueEventReportRow {
  id: number
  operation_id: string
  settlement_sequence: number
  projection_seq: number
  event_type: string
  customer_tenant_id: number
  provider_tenant_id: number
  user_id: number
  token_id: number
  channel_id: number
  model_name: string
  usage_period: string
  pre_consumed_quota: number
  final_quota: number
  amount: number
  consumption_micro_minor: string
  commissionable_amount: number
  commissionable_micro_minor: string
  currency: string
  funding_source_detail: string
  price_rule_snapshot: string
  original_event_id: number | null
  adjustment_reason: string
  created_at: number
  username: string
  operation_created_at: number
}

export interface RevenueShareReportRow {
  id: number
  event_id: number
  operation_id: string
  settlement_sequence: number
  projection_seq: number
  event_type: string
  customer_tenant_id: number
  provider_tenant_id: number
  user_id: number
  username: string
  model_name: string
  beneficiary_id: number
  beneficiary_type: string
  beneficiary_code: string
  beneficiary_tenant_id: number | null
  rule_item_id: number
  ratio_bps: number
  payable_micro_minor: string
  usage_period: string
  settlement_period: string | null
  original_share_id: number | null
  rule_snapshot: string
  created_at: number
  operation_created_at: number
}

export interface RevenueProviderEntryReportRow {
  id: number
  operation_id: string
  settlement_sequence: number
  projection_seq: number
  customer_tenant_id: number
  provider_tenant_id: number
  user_id: number
  username: string
  beneficiary_id: number
  beneficiary_type: string
  beneficiary_code: string
  entry_type: string
  rule_item_id: number
  ratio_bps: number
  amount_micro_minor: string
  source_action_key: string
  original_entry_id: number | null
  settlement_period: string | null
  usage_period: string
  model_name: string
  created_at: number
  operation_created_at: number
}

export interface RevenueReportSummary {
  event_count: number
  total_amount_quota: number
  total_consumption_micro_minor: string
  total_commissionable_amount_quota: number
  total_commissionable_micro_minor: string
  share_count: number
  total_share_payable_micro_minor: string
  provider_entry_count: number
  debt_recovery_micro_minor: string
  compensation_cost_micro_minor: string
  total_provider_entry_micro_minor: string
}

export type RevenueReportRow =
  | RevenueEventReportRow
  | RevenueShareReportRow
  | RevenueProviderEntryReportRow

export interface RevenueReportResult {
  scope: RevenueReportScope
  filters: RevenueReportQuery
  summary: RevenueReportSummary
  items: RevenueReportRow[]
  total: number
  page: number
  page_size: number
}

export type TenantModelStatus = 'listed' | 'hidden' | 'delisted'

export interface TenantModelSource {
  id?: number
  tenant_id?: number
  model_name?: string
  provider_tenant_id: number
  status: string
  platform_auto_dispatch?: boolean
  accept_confirm_ref?: string
  confirm_by?: number
  confirmed_at?: number | null
}

export interface ModelAccessDecision {
  allowed: boolean
  displayable: boolean
  status?: string
  reason?: string
  status_version?: number
  pricing_version?: number
  provider_tenant_ids?: number[]
  root_locked?: boolean
}

export interface TenantModelUpdatePayload {
  status: TenantModelStatus
  status_reason?: string
  sort_order?: number
  display_text?: string
  source_policy?: string
  version?: number
  root_locked?: boolean
}

export interface TenantModelSourcePayload {
  status: string
  platform_auto_dispatch?: boolean
  accept_confirm_ref?: string
  confirm_by?: number
}

export interface TenantModelRow {
  model_name: string
  model?: string
  description?: string
  icon?: string
  tags?: string
  global_status?: number
  status: TenantModelStatus
  root_locked: boolean
  status_reason?: string
  sort_order?: number
  display_text?: string
  source_policy?: string
  version: number
  sources: TenantModelSource[]
  access?: ModelAccessDecision | null
  [key: string]: unknown
}

export interface TenantChannelRow {
  id: number
  name: string
  type: number
  status: number
  models: string
  group?: string
  base_url?: string | null
  priority?: number | null
  weight?: number | null
  remark?: string | null
  provider_tenant_id: number
  used_quota?: number
  created_time?: number
}

export interface PagedResult<T> {
  items: T[]
  total: number
  page?: number
  page_size?: number
}
