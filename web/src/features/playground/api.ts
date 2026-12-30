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

import { API_ENDPOINTS } from './constants'
import type {
  ChatCompletionRequest,
  ChatCompletionResponse,
  ComputeCenterOption,
  ModelOption,
  GroupOption,
} from './types'

/**
 * Send chat completion request (non-streaming)
 */
export interface ChatCompletionRequestOptions {
  center?: string
  onOperationId?: (operationId: string) => void
}

function readOperationId(headers: unknown): string | undefined {
  if (!headers || typeof headers !== 'object') return undefined
  const record = headers as Record<string, unknown>
  const raw = record['x-operation-id'] ?? record['X-Operation-Id']
  const value = Array.isArray(raw) ? raw[0] : raw
  if (typeof value !== 'string') return undefined
  const trimmed = value.trim()
  return trimmed || undefined
}

export async function sendChatCompletion(
  payload: ChatCompletionRequest,
  signal?: AbortSignal,
  options?: ChatCompletionRequestOptions
): Promise<ChatCompletionResponse> {
  const center = options?.center?.trim()
  const headers = center ? { 'X-Compute-Center': center } : undefined
  const res = await api.post(API_ENDPOINTS.CHAT_COMPLETIONS, payload, {
    signal,
    skipErrorHandler: true,
    ...(headers ? { headers } : {}),
  } as Record<string, unknown>)
  const operationId = readOperationId(
    (res as { headers?: unknown }).headers
  )
  if (operationId) options?.onOperationId?.(operationId)
  return res.data
}

/**
 * Get user available models
 */
export async function getUserModels(group: string): Promise<ModelOption[]> {
  const res = await api.get(API_ENDPOINTS.USER_MODELS, {
    params: { group },
  })
  const { data } = res
  requireServerSuccess(data)

  if (!data.success || !Array.isArray(data.data)) {
    return []
  }

  return data.data.map((model: string) => ({
    label: model,
    value: model,
  }))
}

/**
 * Get user groups
 */
export async function getUserGroups(): Promise<GroupOption[]> {
  const res = await api.get(API_ENDPOINTS.USER_GROUPS)
  const { data } = res
  requireServerSuccess(data)

  if (!data.success || !data.data) {
    return []
  }

  const groupData = data.data as Record<
    string,
    { desc: string; ratio: number | string }
  >

  // label is for button display (name only); desc is for dropdown content
  return Object.entries(groupData).map(([group, info]) => ({
    label: group,
    value: group,
    ratio: info.ratio,
    desc: info.desc,
  }))
}


/**
 * Get compute centers that can be explicitly pinned for a model. Only the
 * platform main site exposes any; distributor and compute-center paths return
 * an empty list.
 */
export async function getUserModelCenters(
  model: string
): Promise<ComputeCenterOption[]> {
  const res = await api.get(API_ENDPOINTS.USER_MODEL_CENTERS, {
    params: { model },
  })
  const { data } = res
  requireServerSuccess(data)
  if (!data.success || !Array.isArray(data.data?.items)) {
    return []
  }
  return data.data.items as ComputeCenterOption[]
}
