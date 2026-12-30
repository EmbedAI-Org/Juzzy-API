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
import { useQuery } from '@tanstack/react-query'
import { useMemo } from 'react'

import { getPricing } from '@/features/pricing/api'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import type { ComputeCenterOption } from '../types'

export interface PlaygroundPricingHint {
  balanceQuota?: number
  inputPrice?: number
  outputPrice?: number
  requestPrice?: number
  expression?: string
  isCenterVariant: boolean
}

export function usePlaygroundPricing(params: {
  modelName: string
  group: string
  centers: ComputeCenterOption[]
  centerValue: string
}): PlaygroundPricingHint | null {
  const { modelName, group, centers, centerValue } = params
  const balanceQuota = useAuthStore((state) => state.auth.user?.quota)

  const { data } = useQuery({
    queryKey: ['pricing'],
    queryFn: async () => requireServerSuccess(await getPricing()),
    staleTime: 5 * 60 * 1000,
  })

  return useMemo(() => {
    if (!data || !modelName) return null
    const model = data.data.find((item) => item.model_name === modelName)
    if (!model) return null

    const rawGroupRatio = data.group_ratio?.[group] ?? 1
    const groupRatio =
      Number.isFinite(rawGroupRatio) && rawGroupRatio > 0 ? rawGroupRatio : 1
    const centerId = centerValue
      ? centers.find((center) => center.code === centerValue)?.id
      : undefined
    const variant = centerId
      ? model.provider_variants?.find(
          (item) => item.provider_tenant_id === centerId
        )
      : undefined

    const modelPrice =
      variant?.model_price && variant.model_price > 0
        ? variant.model_price
        : (model.model_price ?? 0)
    const modelRatio =
      variant?.model_ratio && variant.model_ratio > 0
        ? variant.model_ratio
        : model.model_ratio
    const completionRatio =
      variant?.completion_ratio && variant.completion_ratio > 0
        ? variant.completion_ratio
        : model.completion_ratio
    const expression = variant?.billing_expr || model.billing_expr || ''

    const hint: PlaygroundPricingHint = {
      balanceQuota,
      expression: expression || undefined,
      isCenterVariant: Boolean(variant),
    }

    if (model.quota_type === 1 || modelPrice > 0) {
      hint.requestPrice = modelPrice * groupRatio
      return hint
    }

    if (modelRatio > 0) {
      const inputPrice = modelRatio * 2 * groupRatio
      hint.inputPrice = inputPrice
      hint.outputPrice =
        inputPrice * (completionRatio > 0 ? completionRatio : 1)
    }

    if (
      hint.inputPrice === undefined &&
      hint.outputPrice === undefined &&
      !hint.expression
    ) {
      return null
    }

    return hint
  }, [balanceQuota, centerValue, centers, data, group, modelName])
}
