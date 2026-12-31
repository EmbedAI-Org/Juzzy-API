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

export interface UpsertModelPricePolicyPayload {
  model_name: string
  price_item: string
  min_price: string
  max_price: string
  status: ModelPricePolicyStatus
}

export interface ReplaceModelPricePoliciesItem {
  price_item: string
  min_price: string
  max_price: string
  status: ModelPricePolicyStatus
}

export interface ReplaceModelPricePoliciesPayload {
  model_name: string
  items: ReplaceModelPricePoliciesItem[]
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

export async function listModelPricePolicies(modelName?: string): Promise<{
  items: ModelTokenPricePolicy[]
  token_price_policy_version: string
}> {
  const params = modelName?.trim()
    ? { model_name: modelName.trim() }
    : undefined
  const res = await api.get<
    Envelope<{
      items: ModelTokenPricePolicy[]
      token_price_policy_version: string
    }>
  >('/api/option/model_price_policies', { params })
  const data = unwrap(res.data, 'Failed to load token price bounds')
  return {
    items: data.items ?? [],
    token_price_policy_version: data.token_price_policy_version ?? '',
  }
}

export async function upsertModelPricePolicy(
  payload: UpsertModelPricePolicyPayload
): Promise<{
  item: ModelTokenPricePolicy
  token_price_policy_version: string
}> {
  const res = await api.put<
    Envelope<{
      item: ModelTokenPricePolicy
      token_price_policy_version: string
    }>
  >('/api/option/model_price_policies', payload)
  return unwrap(res.data, 'Failed to save token price bound')
}

export async function replaceModelPricePolicies(
  payload: ReplaceModelPricePoliciesPayload
): Promise<{
  items: ModelTokenPricePolicy[]
  token_price_policy_version: string
}> {
  const res = await api.put<
    Envelope<{
      items: ModelTokenPricePolicy[]
      token_price_policy_version: string
    }>
  >('/api/option/model_price_policies/batch', payload)
  const data = unwrap(res.data, 'Failed to save model token price bounds')
  return {
    items: data.items ?? [],
    token_price_policy_version: data.token_price_policy_version ?? '',
  }
}

export async function deleteModelPricePolicy(
  modelName: string,
  priceItem: string
): Promise<{ token_price_policy_version: string }> {
  const res = await api.delete<
    Envelope<{ token_price_policy_version: string }>
  >('/api/option/model_price_policies', {
    params: {
      model_name: modelName,
      price_item: priceItem,
    },
  })
  return unwrap(res.data, 'Failed to delete token price bound')
}
