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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { formatBillingAmount } from '@/lib/currency'

import { TOKEN_UNIT_DIVISORS } from '../constants'
import {
  getDynamicPriceUnitLabelKey,
  getDynamicPricingSummary,
} from '../lib/dynamic-price'
import { taskUsageUnitLabel } from '../lib/task-price-display'
import type { PricingModel, PricingProviderVariant, TokenUnit } from '../types'

function variantPricingModel(
  model: PricingModel,
  variant: PricingProviderVariant
): PricingModel {
  const hasRequestPrice =
    variant.model_price != null &&
    variant.model_price > 0 &&
    variant.billing_mode !== 'tiered_expr'
  return {
    ...model,
    provider_variants: undefined,
    billing_plugin_variants: undefined,
    quota_type: hasRequestPrice ? 1 : 0,
    model_price: variant.model_price,
    model_ratio: variant.model_ratio ?? model.model_ratio,
    completion_ratio: variant.completion_ratio ?? model.completion_ratio,
    billing_mode: variant.billing_mode,
    billing_expr: variant.billing_expr,
  }
}

function variantPriceEntries(
  model: PricingModel,
  variant: PricingProviderVariant,
  tokenUnit: TokenUnit,
  language: string,
  t: (key: string, options?: Record<string, unknown>) => string
): string[] {
  const tokenUnitLabel = tokenUnit === 'K' ? '1K' : '1M'
  const variantModel = variantPricingModel(model, variant)
  if (variant.billing_mode === 'tiered_expr' && variant.billing_expr) {
    const summary = getDynamicPricingSummary(variantModel, {
      tokenUnit,
      groupRatioMultiplier: 1,
    })
    if (summary?.isSpecialExpression) {
      return [summary.rawExpression]
    }
    const entries = summary?.primaryEntries ?? []
    if (entries.length > 0) {
      return entries.map((entry) => {
        const unitKey = getDynamicPriceUnitLabelKey(entry)
        const unitLabel = taskUsageUnitLabel(
          entry,
          language,
          unitKey ? t(unitKey) : tokenUnitLabel
        )
        return `${entry.formattedRange ?? entry.formatted} / ${unitLabel}`
      })
    }
    return [variant.billing_expr]
  }

  if (variant.model_price != null && variant.model_price > 0) {
    return [
      `${formatBillingAmount(variant.model_price, {
        digitsLarge: 4,
        digitsSmall: 4,
        abbreviate: false,
      })} / ${t('request')}`,
    ]
  }

  const inputRatio = Number(variant.model_ratio ?? model.model_ratio)
  if (!Number.isFinite(inputRatio) || inputRatio < 0) return []
  const divisor = TOKEN_UNIT_DIVISORS[tokenUnit]
  const inputPrice = (inputRatio * 2) / divisor
  const completionRatio = Number(
    variant.completion_ratio ?? model.completion_ratio
  )
  const outputPrice =
    inputPrice * (Number.isFinite(completionRatio) ? completionRatio : 1)
  return [
    `${t('Input')} ${formatBillingAmount(inputPrice, {
      digitsLarge: 4,
      digitsSmall: 6,
      abbreviate: false,
    })} / ${tokenUnitLabel}`,
    `${t('Output')} ${formatBillingAmount(outputPrice, {
      digitsLarge: 4,
      digitsSmall: 6,
      abbreviate: false,
    })} / ${tokenUnitLabel}`,
  ]
}

export function ProviderVariantPrices(props: {
  model: PricingModel
  tokenUnit: TokenUnit
  compact?: boolean
}) {
  const { t, i18n } = useTranslation()
  const language = i18n.resolvedLanguage || i18n.language
  const variants = props.model.provider_variants ?? []
  const rows = useMemo(
    () =>
      variants.map((variant) => ({
        key: variant.provider_tenant_id,
        name:
          variant.provider_name ||
          t('Center #{{id}}', { id: variant.provider_tenant_id }),
        prices: variantPriceEntries(
          props.model,
          variant,
          props.tokenUnit,
          language,
          t as (key: string, options?: Record<string, unknown>) => string
        ),
      })),
    [variants, props.model, props.tokenUnit, language, t]
  )

  if (rows.length === 0) return null

  if (props.compact) {
    return (
      <div
        role='group'
        aria-label={t('Center prices')}
        className='text-muted-foreground flex min-w-0 flex-col gap-0.5 text-xs'
      >
        {rows.map((row) => (
          <span key={row.key} className='min-w-0 break-words'>
            <span className='text-foreground/80'>{row.name}</span>
            {row.prices.length > 0 && <>: {row.prices.join(' · ')}</>}
          </span>
        ))}
      </div>
    )
  }

  return (
    <section>
      <div className='text-muted-foreground mb-2 text-xs font-semibold tracking-wider uppercase'>
        {t('Center prices')}
      </div>
      <div className='space-y-1.5 rounded-lg border px-3 py-2.5'>
        {rows.map((row) => (
          <div
            key={row.key}
            className='flex flex-wrap items-baseline justify-between gap-x-4 gap-y-0.5'
          >
            <span className='text-muted-foreground/80 text-sm'>{row.name}</span>
            <span className='font-mono text-sm tabular-nums'>
              {row.prices.join(' · ')}
            </span>
          </div>
        ))}
      </div>
    </section>
  )
}
