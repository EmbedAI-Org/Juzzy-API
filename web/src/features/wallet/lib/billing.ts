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
import type { StatusBadgeProps } from '@/components/status-badge'
import { formatTimestampToDate } from '@/lib/format'

import type { RefundStatus, TopupRecord } from '../types'

// ============================================================================
// Billing Utility Functions
// ============================================================================

interface StatusConfig {
  variant: StatusBadgeProps['variant']
  label: string
}

/**
 * Unified order status shown on history cards (payment + refund state combined).
 */
export function getOrderDisplayStatus(record: TopupRecord): StatusConfig {
  if (record.status === 'closed') {
    return { variant: 'neutral', label: 'Closed' }
  }
  if (record.payment_method === 'bank_transfer') {
    const reviewStatus = record.bank_transfer?.review_status
    if (reviewStatus === 'approved' || record.status === 'success') {
      return { variant: 'success', label: 'Payment successful' }
    }
    if (reviewStatus === 'rejected' || record.status === 'failed') {
      return { variant: 'danger', label: 'Rejected' }
    }
    if (reviewStatus === 'pending') {
      return { variant: 'info', label: 'Pending review' }
    }
    return { variant: 'warning', label: 'Pending submission' }
  }
  if (record.status === 'pending') {
    return { variant: 'warning', label: 'Pending payment' }
  }
  if (record.status === 'expired') {
    return { variant: 'danger', label: 'Expired' }
  }
  if (record.status === 'failed') {
    return { variant: 'danger', label: 'Payment failed' }
  }
  if (
    record.refund_status === 'pending' ||
    record.refund_status === 'refunding'
  ) {
    return { variant: 'info', label: 'Refunding' }
  }
  if (record.refund_status === 'refunded') {
    return { variant: 'success', label: 'Refunded' }
  }
  if (record.refund_status === 'rejected') {
    return { variant: 'danger', label: 'Refund rejected' }
  }
  return { variant: 'success', label: 'Payment successful' }
}

/**
 * Refund status badge configuration
 */
export const REFUND_STATUS_CONFIG: Record<
  Exclude<RefundStatus, ''>,
  StatusConfig
> = {
  pending: {
    variant: 'warning',
    label: 'Refund pending',
  },
  refunding: {
    variant: 'info',
    label: 'Refund processing',
  },
  refunded: {
    variant: 'success',
    label: 'Refunded',
  },
  rejected: {
    variant: 'danger',
    label: 'Refund rejected',
  },
}

export function getRefundStatusConfig(
  status: RefundStatus | undefined
): StatusConfig | null {
  if (!status) return null
  return REFUND_STATUS_CONFIG[status] ?? null
}

/**
 * Whether an order can be submitted for a full Alipay or WeChat direct refund by its owner.
 */
export function isDirectTopUpRefundable(record: TopupRecord): boolean {
  return (
    record.status === 'success' &&
    (record.payment_method === 'alipay_direct' ||
      record.payment_method === 'wechat_direct') &&
    (!record.refund_status || record.refund_status === 'rejected')
  )
}

/** 保留原有导出名，供历史订单旧调用继续使用。 */
export function isAlipayRefundable(record: TopupRecord): boolean {
  return isDirectTopUpRefundable(record)
}

/**
 * Calculate the quota to deduct for a refund using system quotaPerUnit.
 * Returns null when the configured value or result is invalid.
 */
export function calculateRefundQuota(
  amount: number,
  quotaPerUnit: number
): number | null {
  if (
    !Number.isFinite(amount) ||
    amount <= 0 ||
    !Number.isFinite(quotaPerUnit) ||
    quotaPerUnit <= 0
  ) {
    return null
  }
  const quota = Math.round(amount * quotaPerUnit)
  if (!Number.isSafeInteger(quota) || quota <= 0) {
    return null
  }
  return quota
}

/**
 * Payment method display names
 */
export const PAYMENT_METHOD_NAMES: Record<string, string> = {
  stripe: 'Stripe',
  alipay: 'Alipay',
  alipay_direct: 'Alipay',
  wxpay: 'WeChat Pay',
  wechat_direct: 'WeChat Pay',
  bank_transfer: 'Bank Transfer',
  waffo: 'Waffo',
}

/**
 * Get payment method display name
 */
export function getPaymentMethodName(
  method: string,
  t?: (key: string) => string
): string {
  const name = PAYMENT_METHOD_NAMES[method] || method
  return t ? t(name) : name
}

/**
 * Format timestamp to readable date string
 */
export function formatTimestamp(timestamp: number): string {
  return formatTimestampToDate(timestamp)
}
