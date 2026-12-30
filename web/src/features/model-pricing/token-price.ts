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
import { toIntlLocale } from '@/i18n/languages'
import { formatCnyAmount } from '@/lib/currency'

import {
  CLAUDE_CACHE_CREATION_1H_MULTIPLIER,
  OPENAI_CACHE_CREATION_12H_MULTIPLIER,
} from '@/features/pricing/lib/billing-expr'

export const DEFAULT_QUOTA_PER_UNIT = 500000

/** Price items reachable from legacy ratio pricing (CNY / 1M tokens). */
export const RATIO_PRICE_ITEM_KEYS = [
  'p',
  'c',
  'cr',
  'cc',
  'cc1h',
  'cc12h',
  'img',
  'ai',
  'ao',
] as const

export const PRICE_ITEM_LABEL_KEYS: Record<string, string> = {
  p: 'Prompt token (p)',
  c: 'Completion token (c)',
  cr: 'Cache read (cr)',
  cc: 'Cache create (cc)',
  cc1h: 'Cache create 1h (cc1h)',
  cc12h: 'Cache create 12h (cc12h)',
  img: 'Image input (img)',
  img_o: 'Image output (img_o)',
  img_cr: 'Image cache read (img_cr)',
  ai: 'Audio input (ai)',
  ao: 'Audio output (ao)',
}

export function priceItemLabelKey(priceItem: string): string {
  return PRICE_ITEM_LABEL_KEYS[priceItem] ?? priceItem
}

export function readFiniteNumber(value: unknown): number | null {
  if (value === '' || value === null || value === undefined) return null
  const num = typeof value === 'number' ? value : Number(value)
  return Number.isFinite(num) ? num : null
}

export function formatCnyUnitPrice(
  value: string | number | null | undefined,
  language = 'en'
): string {
  if (value === '' || value === null || value === undefined) return '—'
  const amount = readFiniteNumber(value)
  if (amount === null) return '—'
  return formatCnyAmount(amount, {
    locale: toIntlLocale(language),
    maximumFractionDigits: 6,
  })
}

/** Convert a CNY / 1M tokens price to a legacy ModelRatio at the given QuotaPerUnit. */
export function cnyPriceToModelRatio(
  pricePerMillion: number,
  quotaPerUnit = DEFAULT_QUOTA_PER_UNIT
): number {
  const qpu = quotaPerUnit > 0 ? quotaPerUnit : DEFAULT_QUOTA_PER_UNIT
  const ratio = (pricePerMillion * qpu) / 1_000_000
  return Number.parseFloat(ratio.toFixed(12))
}

/** Convert a ModelRatio to CNY / 1M tokens at the given QuotaPerUnit. */
export function modelRatioToCnyPrice(
  ratio: number,
  quotaPerUnit = DEFAULT_QUOTA_PER_UNIT
): number {
  const qpu = quotaPerUnit > 0 ? quotaPerUnit : DEFAULT_QUOTA_PER_UNIT
  return (ratio * 1_000_000) / qpu
}

export type TokenUnitPriceMap = Record<string, number>

/**
 * Derive CNY / 1M token selling prices from effective PricingValues, matching
 * the backend ratio formula (ratio * 1e6 / QuotaPerUnit and per-item ratios).
 */
export function deriveTokenUnitPrices(
  effective: Record<string, unknown>,
  quotaPerUnit = DEFAULT_QUOTA_PER_UNIT
): TokenUnitPriceMap {
  const ratio = readFiniteNumber(effective.ModelRatio)
  if (ratio === null || ratio < 0) return {}
  const base = modelRatioToCnyPrice(ratio, quotaPerUnit)
  const multiplier = (key: string, fallback = 1) =>
    readFiniteNumber(effective[key]) ?? fallback
  const completion = multiplier('CompletionRatio')
  const cache = multiplier('CacheRatio')
  const createCache = multiplier('CreateCacheRatio')
  const image = multiplier('ImageRatio')
  const audio = multiplier('AudioRatio')
  const audioCompletion = multiplier('AudioCompletionRatio')
  return {
    p: base,
    c: base * completion,
    cr: base * cache,
    cc: base * createCache,
    cc1h: base * createCache * CLAUDE_CACHE_CREATION_1H_MULTIPLIER,
    cc12h: base * createCache * OPENAI_CACHE_CREATION_12H_MULTIPLIER,
    img: base * image,
    ai: base * audio,
    ao: base * audio * audioCompletion,
  }
}

export function formatDecimalInput(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) {
    return ''
  }
  return Number.parseFloat(value.toFixed(12)).toString()
}
