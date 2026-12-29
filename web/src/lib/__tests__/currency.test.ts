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
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import {
  useSystemConfigStore,
  type CurrencyConfig,
} from '@/stores/system-config-store'

import {
  formatBillingCurrencyFromUSD,
  formatCurrencyFromUSD,
  formatLocalCurrencyAmount,
  formatQuotaWithCurrency,
} from '../currency'
import { formatQuota } from '../format'

function setCurrency(overrides: Partial<CurrencyConfig>) {
  const config = useSystemConfigStore.getState().config
  useSystemConfigStore.setState({
    config: {
      ...config,
      currency: { ...config.currency, ...overrides },
    },
  })
}

beforeEach(() => {
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
})

afterEach(() => {
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
})

describe('currency negative formatting', () => {
  it('places the minus after USD and CNY symbols while preserving grouping and precision', () => {
    setCurrency({ quotaDisplayType: 'USD' })
    expect(formatCurrencyFromUSD(1, { locale: 'en-US' })).toBe('$1')
    expect(formatCurrencyFromUSD(-1, { locale: 'en-US' })).toBe('$-1')
    expect(
      formatLocalCurrencyAmount(-1234.5, {
        locale: 'en-US',
        digitsLarge: 2,
      })
    ).toBe('$-1,234.5')
    expect(
      formatLocalCurrencyAmount(-1234.56, {
        locale: 'en-US',
        digitsLarge: 2,
      })
    ).toBe('$-1,234.56')

    setCurrency({ quotaDisplayType: 'CNY', usdExchangeRate: 7 })
    expect(formatCurrencyFromUSD(1, { locale: 'zh-CN' })).toBe('¥7')
    expect(formatCurrencyFromUSD(-1, { locale: 'zh-CN' })).toBe('¥-7')
    expect(
      formatLocalCurrencyAmount(-1234.5, {
        locale: 'zh-CN',
        digitsLarge: 2,
      })
    ).toBe('¥-1,234.5')
  })

  it('keeps custom currency symbols first for positive and negative values', () => {
    setCurrency({
      quotaDisplayType: 'CUSTOM',
      customCurrencySymbol: '€',
      customCurrencyExchangeRate: 1,
    })
    expect(formatCurrencyFromUSD(1, { locale: 'en-US' })).toBe('€ 1')
    expect(formatCurrencyFromUSD(-1, { locale: 'en-US' })).toBe('€ -1')
    expect(
      formatLocalCurrencyAmount(-1234.5, {
        locale: 'en-US',
        digitsLarge: 2,
      })
    ).toBe('€ -1,234.5')
  })

  it('keeps plain negative numbers when symbol display is disabled', () => {
    setCurrency({ quotaDisplayType: 'USD' })
    expect(
      formatLocalCurrencyAmount(-1234.5, {
        locale: 'en-US',
        showSymbol: false,
      })
    ).toBe('-1,234.5')

    setCurrency({
      quotaDisplayType: 'CUSTOM',
      customCurrencySymbol: '€',
      customCurrencyExchangeRate: 1,
    })
    expect(
      formatLocalCurrencyAmount(-1234.5, {
        locale: 'en-US',
        showSymbol: false,
      })
    ).toBe('-1,234.5')
  })

  it('keeps TOKENS negative numbers without a currency symbol', () => {
    setCurrency({
      quotaDisplayType: 'TOKENS',
      quotaPerUnit: 500000,
    })
    expect(
      formatCurrencyFromUSD(1, { locale: 'en-US', abbreviate: false })
    ).toBe('500000')
    expect(
      formatCurrencyFromUSD(-1, { locale: 'en-US', abbreviate: false })
    ).toBe('-500000')
    expect(formatQuota(1)).toBe('1')
    expect(formatQuota(-1)).toBe('-1')
    expect(formatQuotaWithCurrency(-1, { locale: 'en-US' })).toBe('-1')
    expect(formatBillingCurrencyFromUSD(-1, { locale: 'en-US' })).toBe('$-1')
  })

  it('formats negative quota and local amounts through the currency entry points', () => {
    setCurrency({
      quotaDisplayType: 'CNY',
      quotaPerUnit: 500000,
      usdExchangeRate: 7,
    })
    expect(formatQuota(-500000)).toBe('¥-7')
    expect(formatQuotaWithCurrency(-500000, { locale: 'en-US' })).toBe('¥-7')
    expect(formatLocalCurrencyAmount(-7, { locale: 'zh-CN' })).toBe('¥-7')
  })
})
