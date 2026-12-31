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
/**
 * Currency formatting library.
 *
 * The deployment currency is fixed to CNY. Quota values are stored as token
 * units where `quotaPerUnit` tokens equal 1 CNY; TOKENS is only a usage
 * display mode and never performs a currency conversion.
 */
import {
  useSystemConfigStore,
  DEFAULT_CURRENCY_CONFIG,
  type CurrencyConfig,
  type CurrencyDisplayType,
} from '@/stores/system-config-store'

export interface CurrencyFormatOptions {
  /** Fraction digits to use when |value| >= 1 */
  digitsLarge?: number
  /** Fraction digits to use when |value| < 1 */
  digitsSmall?: number
  /** Whether to abbreviate thousands with k suffix */
  abbreviate?: boolean
  /** Minimal absolute value to display when rounding would produce zero */
  minimumNonZero?: number
  /** Use locale-aware compact notation for large values. */
  compact?: boolean
  /** Whether to include the currency symbol. Token displays are unchanged. */
  showSymbol?: boolean
  /** Locale used for number formatting (defaults to the runtime locale) */
  locale?: Intl.LocalesArgument | undefined
}

type ResolvedCurrencyFormatOptions = Omit<
  Required<CurrencyFormatOptions>,
  'locale'
> & {
  locale: Intl.LocalesArgument | undefined
}

type DisplayMeta =
  | {
      kind: 'currency'
      symbol: string
      currencyCode: string
    }
  | {
      kind: 'tokens'
      /** Number of tokens per CNY */
      quotaPerUnit: number
    }

const DEFAULT_FORMAT_OPTIONS: ResolvedCurrencyFormatOptions = {
  digitsLarge: 2,
  digitsSmall: 4,
  abbreviate: true,
  minimumNonZero: 0,
  compact: false,
  showSymbol: true,
  locale: undefined,
}

export function isCurrencyDisplayType(
  value: unknown
): value is CurrencyDisplayType {
  return value === 'CNY' || value === 'TOKENS'
}

/**
 * Normalize persisted or legacy display modes. Only TOKENS remains a distinct
 * usage view; retired USD/CUSTOM modes fall back to CNY.
 */
export function parseCurrencyDisplayType(
  value: unknown,
  fallback: CurrencyDisplayType = 'CNY'
): CurrencyDisplayType {
  if (isCurrencyDisplayType(value)) return value
  return fallback === 'TOKENS' ? 'TOKENS' : 'CNY'
}

function getConfig(): CurrencyConfig {
  const { config } = useSystemConfigStore.getState()
  const currency = config?.currency ?? DEFAULT_CURRENCY_CONFIG
  return {
    ...DEFAULT_CURRENCY_CONFIG,
    ...currency,
    quotaDisplayType: parseCurrencyDisplayType(
      currency?.quotaDisplayType,
      DEFAULT_CURRENCY_CONFIG.quotaDisplayType
    ),
    quotaPerUnit:
      currency?.quotaPerUnit && currency.quotaPerUnit > 0
        ? currency.quotaPerUnit
        : DEFAULT_CURRENCY_CONFIG.quotaPerUnit,
  }
}

function getDisplayMeta(config: CurrencyConfig): DisplayMeta {
  if (config.quotaDisplayType === 'TOKENS') {
    return {
      kind: 'tokens',
      quotaPerUnit: config.quotaPerUnit,
    }
  }
  return {
    kind: 'currency',
    symbol: '¥',
    currencyCode: 'CNY',
  }
}

function mergeOptions(
  options?: CurrencyFormatOptions
): ResolvedCurrencyFormatOptions {
  if (!options) return DEFAULT_FORMAT_OPTIONS
  return {
    digitsLarge: options.digitsLarge ?? DEFAULT_FORMAT_OPTIONS.digitsLarge,
    digitsSmall: options.digitsSmall ?? DEFAULT_FORMAT_OPTIONS.digitsSmall,
    abbreviate: options.abbreviate ?? DEFAULT_FORMAT_OPTIONS.abbreviate,
    minimumNonZero:
      options.minimumNonZero ?? DEFAULT_FORMAT_OPTIONS.minimumNonZero,
    compact: options.compact ?? DEFAULT_FORMAT_OPTIONS.compact,
    showSymbol: options.showSymbol ?? DEFAULT_FORMAT_OPTIONS.showSymbol,
    locale: options.locale ?? DEFAULT_FORMAT_OPTIONS.locale,
  }
}

function getFractionDigits(
  value: number,
  digitsLarge: number,
  digitsSmall: number
): number {
  return Math.abs(value) >= 1 ? digitsLarge : digitsSmall
}

/** Return the configured fraction digits for a plain currency value. */
export function getCurrencyFractionDigits(
  value: number,
  options?: CurrencyFormatOptions
): number {
  const merged = mergeOptions(options)
  return getFractionDigits(value, merged.digitsLarge, merged.digitsSmall)
}

function removeTrailingZeros(str: string): string {
  if (!str.includes('.')) return str
  return str.replace(/(\.[0-9]*?)0+$/, '$1').replace(/\.$/, '')
}

function formatNumberWithSuffix(
  value: number,
  digitsLarge: number,
  digitsSmall: number,
  abbreviate: boolean
): string {
  const abs = Math.abs(value)
  if (abbreviate && abs >= 1000) {
    const result = value / 1000
    return `${removeTrailingZeros(result.toFixed(1))}k`
  }

  const digits = getFractionDigits(value, digitsLarge, digitsSmall)
  return removeTrailingZeros(value.toFixed(digits))
}

function adjustForMinimum(
  value: number,
  digits: number,
  minimumNonZero: number
): number {
  if (value === 0) return value

  const threshold = minimumNonZero > 0 ? minimumNonZero : Math.pow(10, -digits)
  const abs = Math.abs(value)
  if (abs > 0 && abs < threshold) {
    return value > 0 ? threshold : -threshold
  }
  return value
}

function formatCurrencyValue(
  value: number,
  options: ResolvedCurrencyFormatOptions,
  meta: DisplayMeta
): string {
  if (meta.kind === 'tokens') {
    if (options.compact) {
      return new Intl.NumberFormat(options.locale, {
        notation: 'compact',
        maximumFractionDigits: 1,
      }).format(value)
    }
    return formatNumberWithSuffix(
      value,
      options.digitsLarge,
      options.digitsSmall,
      options.abbreviate
    )
  }

  const digits = getFractionDigits(
    value,
    options.digitsLarge,
    options.digitsSmall
  )
  const adjustedValue = adjustForMinimum(value, digits, options.minimumNonZero)

  if (!options.showSymbol) {
    return new Intl.NumberFormat(options.locale, {
      notation: options.compact ? 'compact' : 'standard',
      minimumFractionDigits: 0,
      maximumFractionDigits: options.compact ? 1 : digits,
    }).format(adjustedValue)
  }

  return new Intl.NumberFormat(options.locale, {
    style: 'currency',
    currency: meta.currencyCode,
    currencyDisplay: 'narrowSymbol',
    notation: options.compact ? 'compact' : 'standard',
    minimumFractionDigits: 0,
    maximumFractionDigits: options.compact ? 1 : digits,
  }).format(adjustedValue)
}

/**
 * Get the current currency configuration and display metadata.
 */
export function getCurrencyDisplay() {
  const config = getConfig()
  const meta = getDisplayMeta(config)
  return { config, meta }
}

/**
 * Format a CNY-denominated amount (quota units where 1 unit equals
 * `quotaPerUnit` tokens) according to the display mode.
 */
export function formatQuotaAmount(
  amount: number | null | undefined,
  options?: CurrencyFormatOptions
): string {
  if (amount == null || Number.isNaN(amount)) return '-'

  const { config, meta } = getCurrencyDisplay()
  const merged = mergeOptions(options)

  if (meta.kind === 'tokens') {
    const tokens = amount * config.quotaPerUnit
    if (merged.compact) {
      return new Intl.NumberFormat(merged.locale, {
        notation: 'compact',
        maximumFractionDigits: 1,
      }).format(tokens)
    }
    return formatNumberWithSuffix(
      tokens,
      0,
      merged.digitsSmall,
      merged.abbreviate
    )
  }

  return formatCurrencyValue(amount, merged, meta)
}

/**
 * Format a CNY amount for billing/pricing contexts (never shows tokens).
 */
export function formatBillingAmount(
  amount: number | null | undefined,
  options?: CurrencyFormatOptions
): string {
  if (amount == null || Number.isNaN(amount)) return '-'
  return formatCurrencyValue(amount, mergeOptions(options), {
    kind: 'currency',
    symbol: '¥',
    currencyCode: 'CNY',
  })
}

/**
 * Format raw quota values (token units) to the configured display mode.
 */
export function formatQuotaWithCurrency(
  quota: number | null | undefined,
  options?: CurrencyFormatOptions
): string {
  if (quota == null || Number.isNaN(quota)) return '-'

  const { config } = getCurrencyDisplay()
  return formatQuotaAmount(quota / config.quotaPerUnit, options)
}

/**
 * Get the current currency label for UI display.
 */
export function getCurrencyLabel(): string {
  const { meta } = getCurrencyDisplay()
  return meta.kind === 'tokens' ? 'Tokens' : 'CNY'
}

/**
 * Check if currency display is enabled (not in token-only mode).
 */
export function isCurrencyDisplayEnabled(): boolean {
  const { meta } = getCurrencyDisplay()
  return meta.kind !== 'tokens'
}

/**
 * Format a CNY amount regardless of the active display mode.
 */
export function formatCnyAmount(
  amount: number | null | undefined,
  options?: { locale?: Intl.LocalesArgument; maximumFractionDigits?: number }
): string {
  if (amount == null || Number.isNaN(amount)) return '—'
  return new Intl.NumberFormat(options?.locale, {
    style: 'currency',
    currency: 'CNY',
    currencyDisplay: 'narrowSymbol',
    minimumFractionDigits: 0,
    maximumFractionDigits: options?.maximumFractionDigits ?? 6,
  }).format(amount)
}

export function formatLocalCurrencyAmount(
  amount: number | null | undefined,
  options?: CurrencyFormatOptions
): string {
  if (amount == null || Number.isNaN(amount)) return '-'
  return formatCurrencyValue(amount, mergeOptions(options), {
    kind: 'currency',
    symbol: '¥',
    currencyCode: 'CNY',
  })
}

const MICRO_MINOR_SCALE = 100000000n

/**
 * Format a signed micro-minor amount (1e-8 CNY) as an exact CNY string.
 *
 * The value is processed as a decimal integer string / BigInt so it never
 * passes through IEEE-754 Number, preserving 64-bit precision values such as
 * 9007199254740993 and -9007199254740993.
 */
export function formatMicroMinorAmount(
  value: string | null | undefined,
  options?: CurrencyFormatOptions
): string {
  if (value == null) return '-'
  const normalized = value.trim()
  if (!/^-?\d+$/.test(normalized)) return '-'

  const negative = normalized.startsWith('-')
  const digits = negative ? normalized.slice(1) : normalized
  const scaled = BigInt(digits)
  const integer = scaled / MICRO_MINOR_SCALE
  const fraction = (scaled % MICRO_MINOR_SCALE)
    .toString()
    .padStart(8, '0')
    .replace(/0+$/, '')
  const isZero = scaled === 0n

  const merged = mergeOptions(options)
  const locale = merged.locale
  const groupedInteger = new Intl.NumberFormat(locale).format(integer)
  const numberText =
    fraction === '' ? groupedInteger : `${groupedInteger}.${fraction}`
  const sign = negative && !isZero ? '-' : ''

  if (!merged.showSymbol) return `${sign}${numberText}`

  const symbol = new Intl.NumberFormat(locale, {
    style: 'currency',
    currency: 'CNY',
    currencyDisplay: 'narrowSymbol',
  })
    .formatToParts(0)
    .find((part) => part.type === 'currency')?.value
  return symbol ? `${sign}${symbol}${numberText}` : `${sign}${numberText}`
}
