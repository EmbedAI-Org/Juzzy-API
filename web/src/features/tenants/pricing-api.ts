/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

export type ModelPricePolicyStatus = 'active' | 'disabled'

export interface ModelTokenPricePolicy {
  id: number
  model_name: string
  price_item: string
  min_price: string
  max_price: string
  status: ModelPricePolicyStatus
  row_version: number
  created_at?: number
  updated_at?: number
}

export type TenantPricingKind =
  | 'token_ratio'
  | 'token_expr'
  | 'per_call'
  | 'unpriced'

export interface TenantPricingItem {
  model_name: string
  billing_model_name: string
  effective: Record<string, unknown>
  billing_mode: string
  billing_expr: string
  pricing_kind?: TenantPricingKind
  expr_editable?: boolean
  expr_items?: Record<string, string>
  pricing_version: string
  token_price_policy_version: string
  quota_per_unit: number
  bounds: ModelTokenPricePolicy[]
  policies: ModelTokenPricePolicy[]
  version?: number
  price_config?: string
  price_snapshot?: string
  constraint_version?: string
}

export interface TenantPricingResponse {
  items: TenantPricingItem[]
  quota_per_unit: number
}

export interface TenantPricingUpdateEntry {
  tenant_id?: number
  model_name: string
  price_config?: string | Record<string, unknown>
  token_prices?: Record<string, string>
  constraint_version?: string
}

export interface TenantPricingUpdateResult {
  tenant_id: number
  model_name: string
  version: number
  price_config: string
  price_snapshot: string
  constraint_version: string
}

export interface TenantPricingUpdateResponse {
  items: TenantPricingUpdateResult[]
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

function normalizePricingResponse(
  data: TenantPricingResponse | undefined
): TenantPricingResponse {
  const items = (data?.items ?? []).map((item) => ({
    ...item,
    effective: item.effective ?? {},
    bounds: item.bounds ?? item.policies ?? [],
    policies: item.policies ?? item.bounds ?? [],
  }))
  return { items, quota_per_unit: data?.quota_per_unit ?? 0 }
}

function updatePayload(entries: TenantPricingUpdateEntry[]) {
  return { items: entries }
}

export async function getTenantPricing(): Promise<TenantPricingResponse> {
  const res = await api.get<Envelope<TenantPricingResponse>>('/api/tenant/pricing')
  return normalizePricingResponse(
    unwrap(res.data, 'Failed to load tenant pricing')
  )
}

export async function updateTenantPricing(
  entries: TenantPricingUpdateEntry | TenantPricingUpdateEntry[]
): Promise<TenantPricingUpdateResponse> {
  const list = Array.isArray(entries) ? entries : [entries]
  const res = await api.put<Envelope<TenantPricingUpdateResponse>>(
    '/api/tenant/pricing',
    updatePayload(list)
  )
  return unwrap(res.data, 'Failed to save tenant pricing')
}

export async function getAdminTenantPricing(
  tenantId: number
): Promise<TenantPricingResponse> {
  const res = await api.get<Envelope<TenantPricingResponse>>(
    `/api/admin/tenants/${tenantId}/pricing`
  )
  return normalizePricingResponse(
    unwrap(res.data, 'Failed to load tenant pricing')
  )
}

export async function updateAdminTenantPricing(
  tenantId: number,
  entries: TenantPricingUpdateEntry | TenantPricingUpdateEntry[]
): Promise<TenantPricingUpdateResponse> {
  const list = Array.isArray(entries) ? entries : [entries]
  const res = await api.put<Envelope<TenantPricingUpdateResponse>>(
    `/api/admin/tenants/${tenantId}/pricing`,
    updatePayload(list)
  )
  return unwrap(res.data, 'Failed to save tenant pricing')
}
