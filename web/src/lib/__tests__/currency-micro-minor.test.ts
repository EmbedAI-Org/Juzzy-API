import { describe, expect, it } from 'vitest'

import { formatMicroMinorAmount, getCurrencyDisplay } from '@/lib/currency'

function symbol(): string {
  const { meta } = getCurrencyDisplay()
  return meta.kind === 'tokens' ? '$' : meta.symbol
}

describe('formatMicroMinorAmount', () => {
  it('keeps 64-bit integer precision without Number conversion', () => {
    expect(
      formatMicroMinorAmount('9007199254740993', { locale: 'en-US' })
    ).toBe(`${symbol()}90,071,992.54740993`)
    expect(
      formatMicroMinorAmount('-9007199254740993', { locale: 'en-US' })
    ).toBe(`-${symbol()}90,071,992.54740993`)
    expect(formatMicroMinorAmount('0', { locale: 'en-US' })).toBe(
      `${symbol()}0`
    )
  })

  it('formats small amounts with exact fractional digits and trims trailing zeros', () => {
    const noSymbol = { locale: 'en-US', showSymbol: false }
    expect(formatMicroMinorAmount('1', noSymbol)).toBe('0.00000001')
    expect(formatMicroMinorAmount('100000000', noSymbol)).toBe('1')
    expect(formatMicroMinorAmount('123456789', noSymbol)).toBe('1.23456789')
    expect(formatMicroMinorAmount('150000000', noSymbol)).toBe('1.5')
    expect(formatMicroMinorAmount('-150000000', noSymbol)).toBe('-1.5')
  })

  it('supports hiding the symbol and rejects malformed values', () => {
    expect(
      formatMicroMinorAmount('123456789', {
        locale: 'en-US',
        showSymbol: false,
      })
    ).toBe('1.23456789')
    expect(formatMicroMinorAmount(undefined)).toBe('-')
    expect(formatMicroMinorAmount('')).toBe('-')
    expect(formatMicroMinorAmount('1.5')).toBe('-')
    expect(formatMicroMinorAmount('1e8')).toBe('-')
  })
})
