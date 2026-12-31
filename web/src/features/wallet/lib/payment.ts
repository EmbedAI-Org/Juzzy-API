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
import { getServerMessage } from '@/lib/server-error-message'

import {
  PAYMENT_TYPES,
  DEFAULT_PRESET_MULTIPLIERS,
  DEFAULT_PAYMENT_TYPE,
  DEFAULT_MIN_TOPUP,
} from '../constants'
import type { PaymentMethod, PresetAmount, TopupInfo } from '../types'

// ============================================================================
// Payment Processing Functions
// ============================================================================

/**
 * Payment endpoints answer errors as {"message": "error", "data": text}. When
 * the response also carries a message_key, this is its translation; callers
 * fall back to the text they already read.
 */
export function getPaymentErrorTranslation(
  response: unknown
): string | undefined {
  if (!response || typeof response !== 'object') return undefined
  const body = response as Record<string, unknown>
  if (typeof body.message_key !== 'string' || !body.message_key) {
    return undefined
  }
  return getServerMessage(body)
}

const ALIPAY_GATEWAY_HOSTS = new Set([
  'openapi.alipay.com',
  'openapi-sandbox.dl.alipaydev.com',
])

/**
 * 只允许后端返回的 http(s) 支付跳转地址，拒绝 javascript:、data: 等协议和相对路径。
 */
export function isSafeHttpCheckoutUrl(value: string): boolean {
  const trimmed = value.trim()
  if (!trimmed) {
    return false
  }
  try {
    const u = new URL(trimmed)
    return u.protocol === 'http:' || u.protocol === 'https:'
  } catch {
    return false
  }
}

/**
 * 校验支付宝电脑网站支付链接，仅允许正式/沙箱网关地址。
 */
export function isAlipayCheckoutUrl(value: string): boolean {
  const trimmed = value.trim()
  if (!trimmed) {
    return false
  }
  try {
    const u = new URL(trimmed)
    return (
      u.protocol === 'https:' &&
      ALIPAY_GATEWAY_HOSTS.has(u.hostname.toLowerCase()) &&
      u.pathname === '/gateway.do'
    )
  } catch {
    return false
  }
}

/**
 * 从支付页返回钱包：
 * 如果支付标签页由钱包页打开，则聚焦原钱包页并关闭当前标签页，避免重复打开钱包页；
 * 否则使用 replace 在当前标签页返回钱包，避免产生多余的历史记录。
 */
export function returnToWallet(): void {
  const opener = window.opener
  if (opener && !opener.closed) {
    opener.focus()
    window.close()
    return
  }
  window.location.replace('/wallet')
}

/**
 * Check if browser is Safari
 */
function isSafariBrowser(): boolean {
  return (
    navigator.userAgent.includes('Safari') &&
    !navigator.userAgent.includes('Chrome')
  )
}

/**
 * Submit payment form (for non-Stripe payments)
 */
export function submitPaymentForm(
  url: string,
  params: Record<string, unknown>
): void {
  const form = document.createElement('form')
  form.action = url
  form.method = 'POST'

  // Don't open in new tab for Safari
  if (!isSafariBrowser()) {
    form.target = '_blank'
  }

  // Add form parameters
  Object.entries(params).forEach(([key, value]) => {
    const input = document.createElement('input')
    input.type = 'hidden'
    input.name = key
    input.value = String(value)
    form.appendChild(input)
  })

  document.body.appendChild(form)
  form.submit()
  document.body.removeChild(form)
}

/**
 * Check if payment method is Stripe
 */
export function isStripePayment(paymentType: string): boolean {
  return paymentType === PAYMENT_TYPES.STRIPE
}

/**
 * Check if payment method is Waffo
 */
export function isWaffoPayment(paymentType: string): boolean {
  return paymentType === PAYMENT_TYPES.WAFFO
}

/**
 * Check if payment method is Waffo Pancake
 *
 * Pancake is a metered-style payment that goes through a dedicated checkout
 * URL flow rather than the generic epay form submission, so it must be
 * special-cased in payment dispatch logic.
 */
export function isWaffoPancakePayment(paymentType: string): boolean {
  return paymentType === PAYMENT_TYPES.WAFFO_PANCAKE
}

/**
 * 判断支付方式是否为支付宝直连（电脑网站支付流程）
 */
export function isAlipayDirectPayment(paymentType: string): boolean {
  return paymentType === PAYMENT_TYPES.ALIPAY_DIRECT
}

/** 判断支付方式是否为微信支付 Native 直连（扫码支付流程）。 */
export function isWechatDirectPayment(paymentType: string): boolean {
  return paymentType === PAYMENT_TYPES.WECHAT_DIRECT
}

/** 判断支付方式是否为公对公转账（人工审核）。 */
export function isBankTransferPayment(paymentType: string): boolean {
  return paymentType === PAYMENT_TYPES.BANK_TRANSFER
}

/**
 * 公对公转账资格提示文案 key：后端返回稳定 reason code，未来接入企业实名认证
 * 只需修改后端 getBankTransferEligibility，前端仅按 reason 映射提示文案。
 */
export function getBankTransferIneligibleMessageKey(reason?: string): string {
  if (reason === 'enterprise_verification_required') {
    return 'Tip: Please complete enterprise verification first. After approval, you can make bank transfer payments.'
  }
  return 'Bank transfer top-up is not available for your account'
}

export function getBankTransferResponseError(
  response: unknown,
  fallback: string
): string {
  const translated = getPaymentErrorTranslation(response)
  if (translated) return translated
  if (response && typeof response === 'object') {
    const body = response as Record<string, unknown>
    if (
      typeof body.message === 'string' &&
      body.message &&
      body.message !== 'error' &&
      body.message !== 'success'
    ) {
      return body.message
    }
    if (typeof body.data === 'string' && body.data) {
      return body.data
    }
  }
  return fallback
}

/** 校验微信支付 Native 返回的 code_url，只允许微信支付二维码链接。 */
export function isWechatPayCodeUrl(value: string): boolean {
  const trimmed = value.trim()
  if (!trimmed || trimmed.length > 512) {
    return false
  }
  for (const char of trimmed) {
    const code = char.codePointAt(0) ?? 0
    if (code <= 0x1f || code === 0x7f || /\s/.test(char)) {
      return false
    }
  }
  return trimmed.startsWith('weixin://')
}

export interface PaymentProcessors {
  regular: (topupAmount: number, paymentType: string) => Promise<boolean>
  waffo: (topupAmount: number, payMethodIndex: number) => Promise<boolean>
  waffoPancake: (topupAmount: number) => Promise<boolean>
}

export async function dispatchSelectedPayment(
  paymentMethod: PaymentMethod,
  topupAmount: number,
  waffoMethodIndex: number | null,
  processors: PaymentProcessors
): Promise<boolean> {
  if (isWaffoPayment(paymentMethod.type)) {
    if (waffoMethodIndex === null) {
      return false
    }
    return processors.waffo(topupAmount, waffoMethodIndex)
  }

  if (isWaffoPancakePayment(paymentMethod.type)) {
    return processors.waffoPancake(topupAmount)
  }

  return processors.regular(topupAmount, paymentMethod.type)
}

/**
 * Get default payment type from topup info
 */
export function getDefaultPaymentType(topupInfo: TopupInfo | null): string {
  if (!topupInfo) {
    return DEFAULT_PAYMENT_TYPE
  }

  // Return first available payment method or default
  if (topupInfo.pay_methods?.length > 0) {
    return topupInfo.pay_methods[0].type
  }

  if (topupInfo.enable_stripe_topup) {
    return PAYMENT_TYPES.STRIPE
  }

  if (topupInfo.enable_waffo_topup) {
    return PAYMENT_TYPES.WAFFO
  }

  if (topupInfo.enable_waffo_pancake_topup) {
    return PAYMENT_TYPES.WAFFO_PANCAKE
  }

  return DEFAULT_PAYMENT_TYPE
}

/**
 * Get minimum topup amount from topup info
 */
export function getMinTopupAmount(topupInfo: TopupInfo | null): number {
  if (!topupInfo) {
    return DEFAULT_MIN_TOPUP
  }

  if (topupInfo.enable_online_topup) {
    return topupInfo.min_topup
  }

  if (topupInfo.enable_alipay_topup) {
    return topupInfo.alipay_min_topup || DEFAULT_MIN_TOPUP
  }

  if (topupInfo.enable_wechat_topup) {
    return topupInfo.wechat_min_topup || DEFAULT_MIN_TOPUP
  }

  if (topupInfo.enable_bank_transfer_topup) {
    return topupInfo.bank_transfer_min_topup || DEFAULT_MIN_TOPUP
  }

  if (topupInfo.enable_stripe_topup) {
    return topupInfo.stripe_min_topup
  }

  if (topupInfo.enable_waffo_topup) {
    return topupInfo.waffo_min_topup || DEFAULT_MIN_TOPUP
  }

  if (topupInfo.enable_waffo_pancake_topup) {
    return topupInfo.waffo_pancake_min_topup || DEFAULT_MIN_TOPUP
  }

  return DEFAULT_MIN_TOPUP
}

/**
 * Generate preset amounts based on minimum topup
 */
export function generatePresetAmounts(minAmount: number): PresetAmount[] {
  return DEFAULT_PRESET_MULTIPLIERS.map((multiplier) => ({
    value: minAmount * multiplier,
  }))
}

/**
 * Merge custom preset amounts with discounts
 */
export function mergePresetAmounts(
  amountOptions: number[],
  discounts: Record<number, number>
): PresetAmount[] {
  if (!amountOptions || amountOptions.length === 0) {
    return []
  }

  return amountOptions.map((amount) => ({
    value: amount,
    discount: discounts[amount] || 1.0,
  }))
}
