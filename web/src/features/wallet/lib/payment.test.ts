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
import { describe, expect, test } from 'vitest'

import { PAYMENT_TYPES } from '../constants'
import type { TopupInfo } from '../types'
import {
  dispatchSelectedPayment,
  getMinTopupAmount,
  isAlipayCheckoutUrl,
  isAlipayDirectPayment,
  isSafeHttpCheckoutUrl,
  isWechatDirectPayment,
  isWechatPayCodeUrl,
  isStripePayment,
  isWaffoPayment,
  isWaffoPancakePayment,
} from './payment'

describe('payment type classification', () => {
  test('keeps Waffo and Waffo Pancake on their dedicated flows', () => {
    expect(isWaffoPayment(PAYMENT_TYPES.WAFFO)).toBe(true)
    expect(isWaffoPayment(PAYMENT_TYPES.WAFFO_PANCAKE)).toBe(false)
    expect(isWaffoPancakePayment(PAYMENT_TYPES.WAFFO_PANCAKE)).toBe(true)
    expect(isWaffoPancakePayment(PAYMENT_TYPES.WAFFO)).toBe(false)
    expect(isStripePayment(PAYMENT_TYPES.STRIPE)).toBe(true)
  })

  test('recognizes Alipay direct separately from Epay Alipay', () => {
    expect(isAlipayDirectPayment(PAYMENT_TYPES.ALIPAY_DIRECT)).toBe(true)
    expect(isAlipayDirectPayment(PAYMENT_TYPES.ALIPAY)).toBe(false)
  })

  test('only allows http(s) checkout redirect URLs', () => {
    expect(isSafeHttpCheckoutUrl('https://openapi.alipay.com/gateway.do')).toBe(
      true
    )
    expect(isSafeHttpCheckoutUrl('http://pay.example.com/checkout')).toBe(true)
    expect(isSafeHttpCheckoutUrl('javascript:alert(1)')).toBe(false)
    expect(isSafeHttpCheckoutUrl('/relative/checkout')).toBe(false)
    expect(isSafeHttpCheckoutUrl('')).toBe(false)
  })

  test('only allows Alipay production and sandbox gateway URLs', () => {
    expect(
      isAlipayCheckoutUrl('https://openapi.alipay.com/gateway.do?method=pay')
    ).toBe(true)
    expect(
      isAlipayCheckoutUrl(
        'https://openapi-sandbox.dl.alipaydev.com/gateway.do?method=pay'
      )
    ).toBe(true)
    expect(isAlipayCheckoutUrl('http://openapi.alipay.com/gateway.do')).toBe(
      false
    )
    expect(isAlipayCheckoutUrl('https://evil.example.com/gateway.do')).toBe(
      false
    )
    expect(isAlipayCheckoutUrl('https://openapi.alipay.com/other')).toBe(false)
  })

  test('uses the Alipay direct minimum when it is the only method', () => {
    const info = {
      enable_online_topup: false,
      enable_alipay_topup: true,
      alipay_min_topup: 5,
      enable_stripe_topup: false,
      min_topup: 1,
      stripe_min_topup: 1,
      amount_options: [],
      discount: {},
      pay_methods: [],
    } as TopupInfo
    expect(getMinTopupAmount(info)).toBe(5)
  })

  test('recognizes WeChat direct and validates WeChat QR links', () => {
    expect(isWechatDirectPayment(PAYMENT_TYPES.WECHAT_DIRECT)).toBe(true)
    expect(isWechatDirectPayment(PAYMENT_TYPES.WECHAT)).toBe(false)
    expect(isWechatPayCodeUrl('weixin://wxpay/bizpayurl?pr=test')).toBe(true)
    expect(isWechatPayCodeUrl('https://wxpay.example.com/qr')).toBe(false)
    expect(isWechatPayCodeUrl('weixin://wxpay/bizpayurl?pr=bad url')).toBe(
      false
    )
    expect(isWechatPayCodeUrl('')).toBe(false)
  })

  test('uses the WeChat direct minimum when it is the only method', () => {
    const info = {
      enable_online_topup: false,
      enable_wechat_topup: true,
      wechat_min_topup: 3,
      enable_stripe_topup: false,
      min_topup: 1,
      stripe_min_topup: 1,
      amount_options: [],
      discount: {},
      pay_methods: [],
    } as TopupInfo
    expect(getMinTopupAmount(info)).toBe(3)
  })
})

describe('payment dispatch', () => {
  test('keeps the selected Waffo method index through confirmation', async () => {
    const calls: string[] = []
    const success = await dispatchSelectedPayment(
      { name: 'Waffo Card', type: PAYMENT_TYPES.WAFFO },
      120,
      3,
      {
        regular: async () => {
          calls.push('regular')
          return false
        },
        waffo: async (amount, index) => {
          calls.push(`waffo:${amount}:${index}`)
          return true
        },
        waffoPancake: async () => {
          calls.push('pancake')
          return false
        },
      }
    )

    expect(success).toBe(true)
    expect(calls).toEqual(['waffo:120:3'])
  })

  test('does not create a Waffo order without a selected method index', async () => {
    let called = false
    const success = await dispatchSelectedPayment(
      { name: 'Waffo Card', type: PAYMENT_TYPES.WAFFO },
      120,
      null,
      {
        regular: async () => false,
        waffo: async () => {
          called = true
          return true
        },
        waffoPancake: async () => false,
      }
    )

    expect(success).toBe(false)
    expect(called).toBe(false)
  })
})
