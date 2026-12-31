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
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { RefundManagementDialog } from '@/features/wallet/components/dialogs/refund-management-dialog'
import type { RefundRequestRecord } from '@/features/wallet/types'
import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn(), info: vi.fn() },
}))

const i18n = createInstance()

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
})

function setDocumentHidden(hidden: boolean) {
  Object.defineProperty(document, 'hidden', {
    configurable: true,
    value: hidden,
  })
}

afterEach(() => {
  cleanup()
  Reflect.deleteProperty(document, 'hidden')
  vi.useRealTimers()
  vi.clearAllMocks()
  vi.restoreAllMocks()
})

function makeRefundRequest(
  overrides: Partial<RefundRequestRecord>
): RefundRequestRecord {
  return {
    id: 1,
    user_id: 7,
    status: 'success',
    amount: 10,
    money: 10,
    trade_no: 'refund-order',
    payment_method: 'alipay_direct',
    create_time: 1,
    refund_status: 'pending',
    refund_reject_reason: '',
    refund_apply_time: 1,
    refund_time: 0,
    username: 'alice',
    email: 'alice@example.com',
    user_quota: 100,
    ...overrides,
  }
}

function mockRefundApi(records: RefundRequestRecord[]) {
  return vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { total: records.length, items: records },
    },
  } as never)
}

async function renderRefundDialog(
  records: RefundRequestRecord[],
  onChanged = vi.fn()
) {
  const get = mockRefundApi(records)
  render(
    <I18nextProvider i18n={i18n}>
      <RefundManagementDialog
        open
        onOpenChange={vi.fn()}
        onChanged={onChanged}
      />
    </I18nextProvider>
  )
  await screen.findByText(records[0].trade_no)
  return { get, onChanged }
}

it('shows refund requests in a standalone dialog with matching actions', async () => {
  await renderRefundDialog([
    makeRefundRequest({
      id: 11,
      trade_no: 'refund-pending',
      refund_status: 'pending',
      refund_apply_time: 1,
      user_quota: 49,
    }),
    makeRefundRequest({
      id: 12,
      trade_no: 'refund-refunding',
      refund_status: 'refunding',
      refund_apply_time: 2,
    }),
    makeRefundRequest({
      id: 13,
      trade_no: 'refund-rejected',
      refund_status: 'rejected',
      refund_reject_reason: 'duplicate request',
      refund_apply_time: 3,
    }),
  ])

  expect(screen.getByText('Refund Management')).toBeVisible()
  expect(screen.getAllByText(/alice/)).toHaveLength(3)
  expect(screen.getAllByText(/alice@example.com/)).toHaveLength(3)
  expect(screen.getByText('duplicate request')).toBeVisible()
  expect(
    screen.getAllByRole('button', { name: 'Approve Refund' })
  ).toHaveLength(1)
  expect(screen.getAllByRole('button', { name: 'Force Refund' })).toHaveLength(
    1
  )
  expect(screen.getAllByRole('button', { name: 'Reject Refund' })).toHaveLength(
    1
  )
  expect(
    screen.getByRole('button', { name: 'Query / Retry Refund' })
  ).toBeVisible()
})

it('approves a refund with force=false and refreshes after action', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, message_key: 'Refund completed' },
  })
  const { get, onChanged } = await renderRefundDialog([
    makeRefundRequest({ id: 11, trade_no: 'refund-approve' }),
  ])
  const callsBefore = get.mock.calls.length

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Approve Refund' }))
  expect(screen.getByText('Confirm Approve Refund')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Confirm' }))

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/api/user/topup/refund/approve', {
      trade_no: 'refund-approve',
    })
  )
  await waitFor(() =>
    expect(get.mock.calls.length).toBeGreaterThan(callsBefore)
  )
  expect(onChanged).toHaveBeenCalled()
  expect(toast.success).toHaveBeenCalled()
})

it('requires risk acknowledgement for force refund and sends force=true', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, message_key: 'Refund completed' },
  })
  const { onChanged } = await renderRefundDialog([
    makeRefundRequest({ id: 11, trade_no: 'refund-force' }),
  ])

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Force Refund' }))
  const confirm = screen.getByRole('button', { name: 'Confirm Force Refund' })
  expect(confirm).toBeDisabled()
  await user.click(screen.getByRole('checkbox'))
  expect(confirm).toBeEnabled()
  await user.click(confirm)

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/api/user/topup/refund/approve', {
      trade_no: 'refund-force',
      force: true,
    })
  )
  await waitFor(() => expect(onChanged).toHaveBeenCalled())
})

it('requires a rejection reason and rejects the refund request', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, message_key: 'Refund request rejected' },
  })
  const { onChanged } = await renderRefundDialog([
    makeRefundRequest({ id: 11, trade_no: 'refund-reject' }),
  ])

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Reject Refund' }))
  const confirm = screen.getByRole('button', { name: 'Confirm' })
  expect(confirm).toBeDisabled()
  await user.type(screen.getByLabelText(/Reject Reason/), 'not eligible')
  await user.click(confirm)

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/api/user/topup/refund/reject', {
      trade_no: 'refund-reject',
      reason: 'not eligible',
    })
  )
  await waitFor(() => expect(onChanged).toHaveBeenCalled())
})

it('shows backend approval errors and retries refunding queries', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValueOnce({
      data: {
        success: false,
        message:
          'Insufficient balance. Current balance: $48, required quota: $49',
        message_key:
          'Insufficient balance. Current balance: {{current_balance}}, required quota: {{required_quota}}',
        message_params: { current_balance: '$48', required_quota: '$49' },
      },
    })
    .mockResolvedValueOnce({
      data: { success: true, message_key: 'Refund completed' },
    })
  await renderRefundDialog([
    makeRefundRequest({ id: 11, trade_no: 'refund-low' }),
    makeRefundRequest({
      id: 12,
      trade_no: 'refund-retry',
      refund_status: 'refunding',
    }),
  ])

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Approve Refund' }))
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())

  await user.click(screen.getByRole('button', { name: 'Query / Retry Refund' }))
  await waitFor(() =>
    expect(post).toHaveBeenLastCalledWith('/api/user/topup/refund/approve', {
      trade_no: 'refund-retry',
    })
  )
})

it('displays WeChat provider, refund number, failure reason and pending badge', async () => {
  await renderRefundDialog([
    makeRefundRequest({
      id: 21,
      trade_no: 'refund-wechat-abnormal',
      payment_method: 'wechat_direct',
      refund_status: 'refunding',
      refund_no: 'WXR123456',
      refund_fail_reason: 'ABNORMAL: WeChat refund is abnormal',
    }),
  ])

  expect(screen.getByText('WeChat Pay')).toBeVisible()
  expect(screen.getByText(/WXR123456/)).toBeVisible()
  expect(screen.getByText(/ABNORMAL: WeChat refund is abnormal/)).toBeVisible()
})

it('polls every 5 seconds while refunding and stops after all become terminal', async () => {
  vi.useFakeTimers()
  let calls = 0
  const get = vi.spyOn(api, 'get').mockImplementation(async () => {
    calls += 1
    const record = makeRefundRequest({
      id: 11,
      trade_no: 'refund-poll',
      refund_status: calls === 1 ? 'refunding' : 'refunded',
      refund_time: calls === 1 ? 0 : 2,
    })
    return {
      data: {
        success: true,
        data: { total: 1, items: [record] },
      },
    } as never
  })
  render(
    <I18nextProvider i18n={i18n}>
      <RefundManagementDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0)
  })
  expect(screen.getByText('Refund processing')).toBeVisible()
  expect(get).toHaveBeenCalledTimes(1)

  await act(async () => {
    await vi.advanceTimersByTimeAsync(4999)
  })
  expect(get).toHaveBeenCalledTimes(1)

  await act(async () => {
    await vi.advanceTimersByTimeAsync(1)
    await vi.advanceTimersByTimeAsync(0)
  })
  expect(get).toHaveBeenCalledTimes(2)
  expect(screen.getByText('Refunded')).toBeVisible()
  expect(screen.queryByText('Refund processing')).not.toBeInTheDocument()

  await act(async () => {
    await vi.advanceTimersByTimeAsync(10000)
  })
  expect(get).toHaveBeenCalledTimes(2)
})

it('does not poll when there are no refunding records', async () => {
  vi.useFakeTimers()
  const get = mockRefundApi([
    makeRefundRequest({
      id: 11,
      trade_no: 'refund-terminal',
      refund_status: 'pending',
    }),
  ])
  render(
    <I18nextProvider i18n={i18n}>
      <RefundManagementDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0)
  })
  expect(screen.getByText('refund-terminal')).toBeVisible()

  await act(async () => {
    await vi.advanceTimersByTimeAsync(15000)
  })
  expect(get).toHaveBeenCalledTimes(1)
})

it('stops polling after the dialog closes or unmounts', async () => {
  vi.useFakeTimers()
  const get = mockRefundApi([
    makeRefundRequest({
      id: 11,
      trade_no: 'refund-close-poll',
      refund_status: 'refunding',
    }),
  ])
  const { rerender } = render(
    <I18nextProvider i18n={i18n}>
      <RefundManagementDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0)
  })
  expect(get).toHaveBeenCalledTimes(1)

  rerender(
    <I18nextProvider i18n={i18n}>
      <RefundManagementDialog open={false} onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10000)
  })
  expect(get).toHaveBeenCalledTimes(1)
})

it('keeps records and retries silently when polling fails', async () => {
  vi.useFakeTimers()
  let calls = 0
  const get = vi.spyOn(api, 'get').mockImplementation(async () => {
    calls += 1
    if (calls === 2) {
      throw new Error('network unavailable')
    }
    const record = makeRefundRequest({
      id: 11,
      trade_no: 'refund-silent-fail',
      refund_status: calls === 1 ? 'refunding' : 'refunded',
      refund_time: calls === 1 ? 0 : 2,
    })
    return {
      data: {
        success: true,
        data: { total: 1, items: [record] },
      },
    } as never
  })
  render(
    <I18nextProvider i18n={i18n}>
      <RefundManagementDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0)
  })
  expect(screen.getByText('Refund processing')).toBeVisible()

  await act(async () => {
    await vi.advanceTimersByTimeAsync(5000)
  })
  expect(get).toHaveBeenCalledTimes(2)
  expect(toast.error).not.toHaveBeenCalled()
  expect(screen.getByText('refund-silent-fail')).toBeVisible()
  expect(screen.getByText('Refund processing')).toBeVisible()

  await act(async () => {
    await vi.advanceTimersByTimeAsync(5000)
  })
  expect(get).toHaveBeenCalledTimes(3)
  expect(screen.getByText('Refunded')).toBeVisible()
})

it('skips hidden-tab polling and refreshes immediately when visible again', async () => {
  vi.useFakeTimers()
  let calls = 0
  const get = vi.spyOn(api, 'get').mockImplementation(async () => {
    calls += 1
    const record = makeRefundRequest({
      id: 11,
      trade_no: 'refund-visibility',
      refund_status: calls === 1 ? 'refunding' : 'refunded',
      refund_time: calls === 1 ? 0 : 2,
    })
    return {
      data: {
        success: true,
        data: { total: 1, items: [record] },
      },
    } as never
  })
  render(
    <I18nextProvider i18n={i18n}>
      <RefundManagementDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0)
  })
  expect(get).toHaveBeenCalledTimes(1)

  setDocumentHidden(true)
  await act(async () => {
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(5000)
  })
  expect(get).toHaveBeenCalledTimes(1)

  setDocumentHidden(false)
  await act(async () => {
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(0)
  })
  expect(get).toHaveBeenCalledTimes(2)
  expect(screen.getByText('Refunded')).toBeVisible()
})
