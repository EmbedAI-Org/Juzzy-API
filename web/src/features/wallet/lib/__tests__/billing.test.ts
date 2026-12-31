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
import { describe, expect, it } from 'vitest'

import type { TopupRecord } from '../../types'
import {
  calculateRefundQuota,
  getOrderDisplayStatus,
  getRefundStatusConfig,
  isAlipayRefundable,
} from '../billing'

function makeRecord(overrides: Partial<TopupRecord> = {}): TopupRecord {
  return {
    id: 1,
    user_id: 1,
    amount: 10,
    money: 10,
    trade_no: 'order',
    payment_method: 'alipay_direct',
    create_time: 1,
    status: 'success',
    refund_status: '',
    refund_reject_reason: '',
    refund_apply_time: 0,
    refund_time: 0,
    ...overrides,
  }
}

describe('wallet refund helpers', () => {
  it('calculates refund quota with rounding and rejects invalid configuration', () => {
    expect(calculateRefundQuota(2, 500000)).toBe(1000000)
    expect(calculateRefundQuota(1, 0.5)).toBe(1)
    expect(calculateRefundQuota(10, 0)).toBeNull()
    expect(calculateRefundQuota(0, 500000)).toBeNull()
    expect(calculateRefundQuota(10, Number.NaN)).toBeNull()
    expect(calculateRefundQuota(Number.MAX_SAFE_INTEGER, 2)).toBeNull()
  })

  it('allows applying only for paid Alipay direct orders with no or rejected refund status', () => {
    expect(isAlipayRefundable(makeRecord())).toBe(true)
    expect(isAlipayRefundable(makeRecord({ refund_status: 'rejected' }))).toBe(
      true
    )
    expect(isAlipayRefundable(makeRecord({ status: 'pending' }))).toBe(false)
    expect(isAlipayRefundable(makeRecord({ payment_method: 'stripe' }))).toBe(
      false
    )
    for (const status of ['pending', 'refunding', 'refunded'] as const) {
      expect(isAlipayRefundable(makeRecord({ refund_status: status }))).toBe(
        false
      )
    }
  })

  it('maps refund statuses to display configuration', () => {
    expect(getRefundStatusConfig('pending')?.label).toBe('Refund pending')
    expect(getRefundStatusConfig('refunding')?.label).toBe('Refund processing')
    expect(getRefundStatusConfig('refunded')?.label).toBe('Refunded')
    expect(getRefundStatusConfig('rejected')?.label).toBe('Refund rejected')
    expect(getRefundStatusConfig('')).toBeNull()
  })

  it('maps a record to a single unified order display status', () => {
    expect(getOrderDisplayStatus(makeRecord()).label).toBe('Payment successful')
    expect(getOrderDisplayStatus(makeRecord({ status: 'pending' })).label).toBe(
      'Pending payment'
    )
    expect(getOrderDisplayStatus(makeRecord({ status: 'expired' })).label).toBe(
      'Expired'
    )
    expect(getOrderDisplayStatus(makeRecord({ status: 'failed' })).label).toBe(
      'Payment failed'
    )
    expect(getOrderDisplayStatus(makeRecord({ status: 'closed' })).label).toBe(
      'Closed'
    )
    expect(
      getOrderDisplayStatus(
        makeRecord({
          payment_method: 'bank_transfer',
          status: 'pending',
          bank_transfer: {
            pay_amount_fen: 100,
            review_status: '',
            submitted_at: 0,
            has_receipt: false,
          },
        })
      ).label
    ).toBe('Pending submission')
    for (const refundStatus of ['pending', 'refunding'] as const) {
      expect(
        getOrderDisplayStatus(makeRecord({ refund_status: refundStatus })).label
      ).toBe('Refunding')
    }
    expect(
      getOrderDisplayStatus(makeRecord({ refund_status: 'refunded' })).label
    ).toBe('Refunded')
    expect(
      getOrderDisplayStatus(makeRecord({ refund_status: 'rejected' })).label
    ).toBe('Refund rejected')
  })
})
