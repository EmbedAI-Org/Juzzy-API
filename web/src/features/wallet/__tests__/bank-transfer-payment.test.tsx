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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { useState } from 'react'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import fr from '@/i18n/locales/fr.json'
import ja from '@/i18n/locales/ja.json'
import ru from '@/i18n/locales/ru.json'
import viLocale from '@/i18n/locales/vi.json'
import zhTW from '@/i18n/locales/zh-TW.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { copyToClipboard } from '@/lib/copy-to-clipboard'

import { BankTransferManagementPanel } from '../components/bank-transfer-management-panel'
import { BankTransferPanel } from '../components/bank-transfer-panel'
import { RechargeFormCard } from '../components/recharge-form-card'
import type {
  BankTransferOrder,
  BankTransferRequestRecord,
  TopupInfo,
} from '../types'

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn(), info: vi.fn() },
}))
vi.mock('@/lib/copy-to-clipboard', () => ({
  copyToClipboard: vi.fn().mockResolvedValue(true),
}))

const originalCreateObjectURL = URL.createObjectURL
const originalRevokeObjectURL = URL.revokeObjectURL

function stubReceiptObjectUrls() {
  const createObjectURL = vi.fn((_blob: Blob) => 'blob:receipt-preview')
  const revokeObjectURL = vi.fn()
  Object.defineProperty(URL, 'createObjectURL', {
    configurable: true,
    writable: true,
    value: createObjectURL,
  })
  Object.defineProperty(URL, 'revokeObjectURL', {
    configurable: true,
    writable: true,
    value: revokeObjectURL,
  })
  return { createObjectURL, revokeObjectURL }
}

function restoreReceiptObjectUrls() {
  if (originalCreateObjectURL === undefined) {
    Reflect.deleteProperty(URL, 'createObjectURL')
  } else {
    Object.defineProperty(URL, 'createObjectURL', {
      configurable: true,
      writable: true,
      value: originalCreateObjectURL,
    })
  }
  if (originalRevokeObjectURL === undefined) {
    Reflect.deleteProperty(URL, 'revokeObjectURL')
  } else {
    Object.defineProperty(URL, 'revokeObjectURL', {
      configurable: true,
      writable: true,
      value: originalRevokeObjectURL,
    })
  }
}

function makeReceiptPopup() {
  const popup = {
    closed: false,
    opener: null as unknown,
    location: { href: '' },
    close: vi.fn(() => {
      popup.closed = true
    }),
    addEventListener: vi.fn(),
  }
  return popup
}

const i18n = createInstance()

const baseTopupInfo: TopupInfo = {
  enable_online_topup: false,
  enable_bank_transfer_topup: true,
  bank_transfer_min_topup: 2,
  bank_transfer_eligible: true,
  bank_transfer_ineligible_reason: '',
  enable_stripe_topup: false,
  pay_methods: [
    {
      name: 'Bank Transfer',
      type: 'bank_transfer',
      min_topup: 2,
    },
  ],
  min_topup: 1,
  stripe_min_topup: 1,
  amount_options: [],
  discount: {},
  enable_redemption: false,
}

function makeOrder(
  overrides: Partial<BankTransferOrder> = {}
): BankTransferOrder {
  return {
    trade_no: 'BT-ORDER-1',
    status: 'pending',
    review_status: '',
    pay_money: '20.00',
    pay_amount_fen: 2000,
    create_time: 1700000000,
    submitted: false,
    can_submit: true,
    receiver: {
      account_name: 'Example Receiving Co',
      bank_name: 'Example Bank',
      account_number: '6222021234567890123',
      bank_code: '102100099996',
    },
    instructions: 'Include the order number in the transfer remarks',
    ...overrides,
  }
}

function makeAdminRecord(
  overrides: Partial<BankTransferRequestRecord> = {}
): BankTransferRequestRecord {
  return {
    id: 1,
    user_id: 7,
    username: 'alice',
    email: 'alice@example.com',
    status: 'pending',
    amount: 10,
    money: 20,
    trade_no: 'BT-ADMIN-1',
    payment_method: 'bank_transfer',
    create_time: 1700000000,
    complete_time: 0,
    refund_status: '',
    refund_reject_reason: '',
    refund_apply_time: 0,
    refund_time: 0,
    bank_transfer: {
      pay_amount_fen: 2000,
      review_status: 'pending',
      reject_reason: '',
      submitted_at: 1700000100,
      reviewed_at: 0,
      has_receipt: true,
      receipt_original_name: 'receipt.png',
      receipt_mime: 'image/png',
      receipt_size: 1024,
      payer_company: 'Payer Co',
      payer_bank: 'Payer Bank',
      bank_txn_no: 'TXN-001',
      invoice_title: 'Invoice Co',
      tax_no: 'TAX-1',
      invoice_email: 'invoice@example.com',
    },
    ...overrides,
  }
}

function PanelFixture(props: {
  topupInfo?: TopupInfo
  tradeNo?: string | null
  amount?: string
}) {
  const [amount, setAmount] = useState(props.amount ?? '10')
  const numericAmount = Number(amount) || 0
  return (
    <BankTransferPanel
      topupInfo={props.topupInfo ?? baseTopupInfo}
      localAmount={amount}
      onAmountChange={setAmount}
      topupAmount={numericAmount}
      paymentAmount={numericAmount}
      calculating={false}
      tradeNo={props.tradeNo}
    />
  )
}

async function renderPanel(
  props: {
    topupInfo?: TopupInfo
    tradeNo?: string | null
    amount?: string
  } = {}
) {
  render(
    <I18nextProvider i18n={i18n}>
      <PanelFixture {...props} />
    </I18nextProvider>
  )
  return userEvent.setup()
}

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.clearAllMocks()
  restoreReceiptObjectUrls()
})

describe('BankTransferPanel', () => {
  it('generates an order, shows transfer details, copies them and submits a receipt', async () => {
    const order = makeOrder()
    const submittedOrder = makeOrder({
      review_status: 'pending',
      submitted: true,
      can_submit: false,
      submitted_at: 1700000200,
      payer_company: 'Payer Co',
      has_receipt: true,
      receipt_original_name: 'receipt.png',
    })
    const post = vi.spyOn(api, 'post').mockImplementation(async (url) => {
      if (url === '/api/user/bank-transfer/pay') {
        return { data: { message: 'success', data: order } } as never
      }
      if (url === '/api/user/bank-transfer/submit') {
        return { data: { message: 'success', data: submittedOrder } } as never
      }
      throw new Error(`unexpected url ${url}`)
    })
    const user = await renderPanel()

    await user.click(
      screen.getByRole('button', { name: 'Generate Transfer Order' })
    )
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/user/bank-transfer/pay',
        { amount: 10, payment_method: 'bank_transfer' },
        expect.objectContaining({ skipBusinessError: true })
      )
    )

    expect(await screen.findByText('BT-ORDER-1')).toBeVisible()
    expect(screen.getByText('Example Receiving Co')).toBeVisible()
    expect(screen.getByText('Example Bank')).toBeVisible()
    expect(screen.getByText('6222021234567890123')).toBeVisible()
    expect(screen.getByText('102100099996')).toBeVisible()
    expect(
      screen.getByText(/Include the order number in the transfer remarks/)
    ).toBeVisible()

    await user.click(
      screen.getByRole('button', { name: 'Copy transfer remark' })
    )
    expect(copyToClipboard).toHaveBeenCalledWith('BT-ORDER-1')
    await user.click(
      screen.getByRole('button', { name: 'Copy receiving account number' })
    )
    expect(copyToClipboard).toHaveBeenCalledWith('6222021234567890123')

    await user.type(screen.getByLabelText(/^Payer company/), 'Payer Co')
    await user.type(screen.getByLabelText('Payer bank'), 'Payer Bank')
    await user.type(screen.getByLabelText('Bank transaction number'), 'TXN-001')
    await user.type(screen.getByLabelText('Invoice title'), 'Invoice Co')
    await user.type(screen.getByLabelText('Tax number'), 'TAX-1')
    await user.type(
      screen.getByLabelText('Invoice email'),
      'invoice@example.com'
    )
    const receipt = new File(
      [new Uint8Array([0x89, 0x50, 0x4e, 0x47])],
      'receipt.png',
      {
        type: 'image/png',
      }
    )
    await user.upload(screen.getByLabelText(/^Payment receipt/), receipt)
    await user.click(screen.getByRole('button', { name: 'Submit for review' }))

    await waitFor(() =>
      expect(
        post.mock.calls.some(
          ([url]) => url === '/api/user/bank-transfer/submit'
        )
      ).toBe(true)
    )
    const submitCall = post.mock.calls.find(
      ([url]) => url === '/api/user/bank-transfer/submit'
    )
    const formData = submitCall?.[1] as FormData
    expect(formData.get('trade_no')).toBe('BT-ORDER-1')
    expect(formData.get('payer_company')).toBe('Payer Co')
    expect(formData.get('payer_bank')).toBe('Payer Bank')
    expect(formData.get('bank_txn_no')).toBe('TXN-001')
    expect(formData.get('invoice_title')).toBe('Invoice Co')
    expect(formData.get('tax_no')).toBe('TAX-1')
    expect(formData.get('invoice_email')).toBe('invoice@example.com')
    expect((formData.get('receipt') as File).name).toBe('receipt.png')

    expect(
      await screen.findByText('Order is under review and cannot be resubmitted')
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Submit for review' })
    ).not.toBeInTheDocument()
    expect(toast.success).toHaveBeenCalledWith(
      'Bank transfer payment information submitted'
    )
  })

  it('shows only the enterprise verification notice when the user is ineligible', async () => {
    const post = vi.spyOn(api, 'post')
    await renderPanel({
      topupInfo: {
        ...baseTopupInfo,
        bank_transfer_eligible: false,
        bank_transfer_ineligible_reason: 'enterprise_verification_required',
      },
    })

    expect(
      screen.getByText(
        'Tip: Please complete enterprise verification first. After approval, you can make bank transfer payments.'
      )
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Generate Transfer Order' })
    ).not.toBeInTheDocument()
    expect(screen.queryByLabelText(/^Payer company/)).not.toBeInTheDocument()
    expect(screen.queryByText('6222021234567890123')).not.toBeInTheDocument()
    expect(toast.error).not.toHaveBeenCalled()
    expect(post).not.toHaveBeenCalled()
  })

  it('reopens a rejected historical order with saved fields and requires a new receipt', async () => {
    const order = makeOrder({
      trade_no: 'BT-HISTORY',
      status: 'failed',
      review_status: 'rejected',
      reject_reason: 'Receipt is unclear',
      payer_company: 'Saved Payer Co',
      payer_bank: 'Saved Bank',
      bank_txn_no: 'SAVED-TXN',
      invoice_title: 'Saved Invoice',
      tax_no: 'SAVED-TAX',
      invoice_email: 'saved@example.com',
      has_receipt: true,
      receipt_original_name: 'previous.png',
    })
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: order },
    } as never)
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: { ...order } },
    } as never)
    const user = await renderPanel({ tradeNo: 'BT-HISTORY' })

    expect(await screen.findByText('BT-HISTORY')).toBeVisible()
    expect(screen.getByText(/Receipt is unclear/)).toBeVisible()
    expect(screen.getByLabelText(/^Payer company/)).toHaveValue(
      'Saved Payer Co'
    )
    expect(screen.getByLabelText('Payer bank')).toHaveValue('Saved Bank')
    expect(screen.getByLabelText('Bank transaction number')).toHaveValue(
      'SAVED-TXN'
    )
    expect(screen.getByLabelText('Invoice title')).toHaveValue('Saved Invoice')
    expect(screen.getByLabelText('Tax number')).toHaveValue('SAVED-TAX')
    expect(screen.getByLabelText('Invoice email')).toHaveValue(
      'saved@example.com'
    )
    expect(screen.getByText(/previous.png/)).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Close order' })
    ).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Submit for review' }))
    expect(toast.error).toHaveBeenCalledWith('Payment receipt is required')
    expect(post).not.toHaveBeenCalled()
  })

  it('does not show the submit form for an order already pending review', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: makeOrder({
          trade_no: 'BT-PENDING-REVIEW',
          review_status: 'pending',
          submitted: true,
          can_submit: false,
        }),
      },
    } as never)
    await renderPanel({ tradeNo: 'BT-PENDING-REVIEW' })

    expect(
      await screen.findByText('Order is under review and cannot be resubmitted')
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Submit for review' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Close order' })
    ).not.toBeInTheDocument()
  })

  it('closes a generated unsubmitted bank transfer order from the inline panel', async () => {
    const order = makeOrder()
    const post = vi.spyOn(api, 'post').mockImplementation(async (url) => {
      if (url === '/api/user/bank-transfer/pay') {
        return { data: { message: 'success', data: order } } as never
      }
      if (url === '/api/user/bank-transfer/close') {
        return {
          data: {
            success: true,
            data: { trade_no: order.trade_no, status: 'closed' },
          },
        } as never
      }
      throw new Error(`unexpected url ${url}`)
    })
    const user = await renderPanel()

    await user.click(
      screen.getByRole('button', { name: 'Generate Transfer Order' })
    )
    expect(await screen.findByText('BT-ORDER-1')).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Close order' }))
    expect(
      screen.getByText(
        'Are you sure you want to close this order? You will not be able to continue paying it.'
      )
    ).toBeVisible()
    expect(post).not.toHaveBeenCalledWith(
      '/api/user/bank-transfer/close',
      expect.anything(),
      expect.anything()
    )
    await user.click(screen.getByRole('button', { name: 'Confirm' }))
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/user/bank-transfer/close',
        { trade_no: 'BT-ORDER-1' },
        expect.objectContaining({ skipBusinessError: true })
      )
    )
    expect(await screen.findByText('Order closed')).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Submit for review' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Close order' })
    ).not.toBeInTheDocument()
    expect(toast.success).toHaveBeenCalledWith('Order closed')
  })

  it('uses a compact amount row and shows the calculating state in the inline panel', () => {
    render(
      <I18nextProvider i18n={i18n}>
        <BankTransferPanel
          topupInfo={baseTopupInfo}
          localAmount='10'
          onAmountChange={vi.fn()}
          topupAmount={10}
          paymentAmount={12.5}
          calculating
        />
      </I18nextProvider>
    )

    const input = screen.getByRole('spinbutton')
    expect(input).toHaveClass('w-full', 'sm:w-52')
    expect(input.parentElement).toHaveClass('flex', 'flex-wrap', 'items-center')
    const payableBox = screen.getByText('Amount to pay:').parentElement
    expect(payableBox).toHaveClass('sm:w-48')
    expect(payableBox?.querySelector('[data-slot="skeleton"]')).toBeTruthy()
    expect(
      screen.getByRole('button', { name: 'Generate Transfer Order' })
    ).toBeDisabled()
  })
})

it('loads the user receipt with an authenticated blob request from the panel', async () => {
  const receiptBlob = new Blob([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], {
    type: 'image/png',
  })
  const order = makeOrder({
    trade_no: 'BT-USER-RECEIPT',
    status: 'failed',
    review_status: 'rejected',
    reject_reason: 'Reupload receipt',
    payer_company: 'User Payer Co',
    has_receipt: true,
    receipt_original_name: 'previous.png',
  })
  const get = vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/user/bank-transfer/receipt/BT-USER-RECEIPT') {
      return { data: receiptBlob } as never
    }
    return { data: { success: true, data: order } } as never
  })
  const { createObjectURL, revokeObjectURL } = stubReceiptObjectUrls()
  const popup = makeReceiptPopup()
  vi.spyOn(window, 'open').mockReturnValue(popup as unknown as Window)
  const { unmount } = render(
    <I18nextProvider i18n={i18n}>
      <PanelFixture tradeNo='BT-USER-RECEIPT' />
    </I18nextProvider>
  )

  expect(await screen.findByText(/previous.png/)).toBeVisible()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'View Receipt' }))
  await waitFor(() => expect(popup.location.href).toBe('blob:receipt-preview'))
  expect(get).toHaveBeenCalledWith(
    '/api/user/bank-transfer/receipt/BT-USER-RECEIPT',
    expect.objectContaining({ responseType: 'blob' })
  )
  expect(createObjectURL).toHaveBeenCalledWith(receiptBlob)
  expect(
    document.querySelector('a[href*="/bank-transfer/receipt/"]')
  ).toBeNull()
  unmount()
  expect(revokeObjectURL).toHaveBeenCalledWith('blob:receipt-preview')
})

describe('BankTransferManagementPanel', () => {
  it('lists requests, approves with amount and transaction number, and rejects with a reason', async () => {
    const record = makeAdminRecord()
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: { total: 1, items: [record] },
      },
    } as never)
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true },
    } as never)
    const onChanged = vi.fn()
    render(
      <I18nextProvider i18n={i18n}>
        <BankTransferManagementPanel onChanged={onChanged} />
      </I18nextProvider>
    )

    expect(await screen.findAllByText('BT-ADMIN-1')).toHaveLength(2)
    expect(screen.getByText(/alice/)).toBeVisible()
    expect(screen.getByText('Payer Co')).toBeVisible()
    expect(screen.getByText('Order number:')).toBeVisible()
    expect(
      screen.getByText('Transfer remark (to be filled by user):')
    ).toBeVisible()
    const receiptLink = screen.getByRole('button', { name: 'View Receipt' })
    expect(receiptLink).not.toHaveAttribute('href')
    expect(
      document.querySelector('a[href*="/bank-transfer/receipt/"]')
    ).toBeNull()

    const user = userEvent.setup()
    await user.click(
      screen.getByRole('button', { name: 'Copy transfer remark' })
    )
    expect(copyToClipboard).toHaveBeenCalledWith('BT-ADMIN-1')

    await user.click(screen.getByRole('button', { name: 'Approve' }))
    const dialog = await screen.findByRole('dialog')
    const dialogScope = within(dialog)
    expect(dialogScope.getByText('Review information')).toBeVisible()
    expect(
      dialogScope.getByText('Transfer remark (to be filled by user)')
    ).toBeVisible()
    expect(dialogScope.getByText('Payer Co')).toBeVisible()
    expect(dialogScope.getByText('Payer Bank')).toBeVisible()
    expect(dialogScope.getByText('TXN-001')).toBeVisible()
    expect(dialogScope.getByText('20')).toBeVisible()
    expect(dialogScope.getByText(/^alice \(/)).toBeVisible()
    expect(
      dialogScope.getByText('User-submitted bank transaction number')
    ).toBeVisible()
    expect(screen.getByLabelText(/^Actual received amount/)).toHaveValue(
      '20.00'
    )
    expect(screen.getByLabelText(/^Bank transaction number/)).toHaveValue(
      'TXN-001'
    )
    await user.clear(screen.getByLabelText(/^Bank transaction number/))
    await user.type(
      screen.getByLabelText(/^Bank transaction number/),
      'BANK-TXN-001'
    )
    await user.click(screen.getByRole('button', { name: 'Confirm' }))
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/admin/topup/bank-transfer/approve',
        {
          trade_no: 'BT-ADMIN-1',
          received_amount: '20.00',
          bank_txn_no: 'BANK-TXN-001',
          remark: '',
        }
      )
    )
    await waitFor(() => expect(onChanged).toHaveBeenCalled())
    expect(
      get.mock.calls.some(([url]) =>
        String(url).startsWith('/api/admin/topup/bank-transfer/requests')
      )
    ).toBe(true)

    await user.click(screen.getByRole('button', { name: 'Reject' }))
    const confirm = screen.getByRole('button', { name: 'Confirm' })
    expect(confirm).toBeDisabled()
    await user.type(screen.getByLabelText(/^Reject Reason/), 'Invalid receipt')
    expect(confirm).toBeEnabled()
    await user.click(confirm)
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/admin/topup/bank-transfer/reject',
        { trade_no: 'BT-ADMIN-1', reason: 'Invalid receipt' }
      )
    )
  })

  it('loads admin receipts with an authenticated blob request, previews them and revokes URLs on unmount', async () => {
    const receiptBlob = new Blob([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], {
      type: 'image/png',
    })
    const get = vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
      if (url === '/api/admin/topup/bank-transfer/receipt/BT-ADMIN-1') {
        return { data: receiptBlob } as never
      }
      return {
        data: {
          success: true,
          data: { total: 1, items: [makeAdminRecord()] },
        },
      } as never
    })
    const { createObjectURL, revokeObjectURL } = stubReceiptObjectUrls()
    const popup = makeReceiptPopup()
    const open = vi
      .spyOn(window, 'open')
      .mockReturnValue(popup as unknown as Window)
    const { unmount } = render(
      <I18nextProvider i18n={i18n}>
        <BankTransferManagementPanel />
      </I18nextProvider>
    )

    const user = userEvent.setup()
    await user.click(
      await screen.findByRole('button', { name: 'View Receipt' })
    )
    await waitFor(() =>
      expect(popup.location.href).toBe('blob:receipt-preview')
    )
    expect(open).toHaveBeenCalledWith('', '_blank')
    expect(get).toHaveBeenCalledWith(
      '/api/admin/topup/bank-transfer/receipt/BT-ADMIN-1',
      expect.objectContaining({
        responseType: 'blob',
        skipBusinessError: true,
        skipErrorHandler: true,
        disableDuplicate: true,
      })
    )
    expect(createObjectURL).toHaveBeenCalledWith(receiptBlob)
    expect(
      document.querySelector('a[href*="/bank-transfer/receipt/"]')
    ).toBeNull()

    unmount()
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:receipt-preview')
  })

  it('closes the preview window and shows a server error when a receipt returns JSON', async () => {
    const receiptError = new Blob(
      [
        JSON.stringify({
          success: false,
          message_key: 'Payment receipt not found',
        }),
      ],
      { type: 'application/json' }
    )
    vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
      if (url === '/api/admin/topup/bank-transfer/receipt/BT-ADMIN-1') {
        return { data: receiptError } as never
      }
      return {
        data: {
          success: true,
          data: { total: 1, items: [makeAdminRecord()] },
        },
      } as never
    })
    const { createObjectURL } = stubReceiptObjectUrls()
    const popup = makeReceiptPopup()
    vi.spyOn(window, 'open').mockReturnValue(popup as unknown as Window)
    render(
      <I18nextProvider i18n={i18n}>
        <BankTransferManagementPanel />
      </I18nextProvider>
    )

    const user = userEvent.setup()
    await user.click(
      await screen.findByRole('button', { name: 'View Receipt' })
    )
    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith('Payment receipt not found')
    )
    expect(popup.close).toHaveBeenCalled()
    expect(createObjectURL).not.toHaveBeenCalled()
  })

  it('shows the error message for a non-2xx receipt response without opening a file', async () => {
    const errorData = new Blob(
      [
        JSON.stringify({
          success: false,
          message_key: 'Payment receipt not found',
        }),
      ],
      { type: 'application/json' }
    )
    vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
      if (url === '/api/admin/topup/bank-transfer/receipt/BT-ADMIN-1') {
        throw { response: { status: 500, data: errorData } }
      }
      return {
        data: {
          success: true,
          data: { total: 1, items: [makeAdminRecord()] },
        },
      } as never
    })
    const { createObjectURL } = stubReceiptObjectUrls()
    const popup = makeReceiptPopup()
    vi.spyOn(window, 'open').mockReturnValue(popup as unknown as Window)
    render(
      <I18nextProvider i18n={i18n}>
        <BankTransferManagementPanel />
      </I18nextProvider>
    )

    const user = userEvent.setup()
    await user.click(
      await screen.findByRole('button', { name: 'View Receipt' })
    )
    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith('Payment receipt not found')
    )
    expect(popup.close).toHaveBeenCalled()
    expect(createObjectURL).not.toHaveBeenCalled()
  })

  it('downloads the receipt blob when the preview popup is blocked', async () => {
    const receiptBlob = new Blob(['pdf'], { type: 'application/pdf' })
    vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
      if (url === '/api/admin/topup/bank-transfer/receipt/BT-ADMIN-1') {
        return { data: receiptBlob } as never
      }
      return {
        data: {
          success: true,
          data: { total: 1, items: [makeAdminRecord()] },
        },
      } as never
    })
    const { createObjectURL, revokeObjectURL } = stubReceiptObjectUrls()
    vi.spyOn(window, 'open').mockReturnValue(null)
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(() => undefined)
    render(
      <I18nextProvider i18n={i18n}>
        <BankTransferManagementPanel />
      </I18nextProvider>
    )

    const user = userEvent.setup()
    await user.click(
      await screen.findByRole('button', { name: 'View Receipt' })
    )
    await waitFor(() => expect(click).toHaveBeenCalled())
    expect(createObjectURL).toHaveBeenCalledWith(receiptBlob)
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:receipt-preview')
  })
})

it('provides bank transfer translations in all seven frontend locales', () => {
  const requiredKeys = [
    'Bank Transfer',
    'Tip: Please complete enterprise verification first. After approval, you can make bank transfer payments.',
    'Pending submission',
    'Closed',
    'Order closed',
    'Pending review',
    'Rejected',
    'Continue payment',
    'Close order',
    'Generate Transfer Order',
    'Transfer remark (to be filled by user)',
    'Review information',
    'User-submitted bank transaction number',
    'Failed to load payment receipt',
  ]
  for (const locale of [en, zh, zhTW, ja, fr, ru, viLocale]) {
    const translation = locale.translation as Record<string, string>
    for (const key of requiredKeys) {
      expect(translation[key]?.trim()).toBeTruthy()
    }
    expect(translation['Pending transfer']).toBeUndefined()
  }
  expect(
    (zh.translation as Record<string, string>)[
      'Tip: Please complete enterprise verification first. After approval, you can make bank transfer payments.'
    ]
  ).toBe('提示：请先完成 企业实名认证，通过后可进行对公打款。')
})

it('shows the bank transfer admin entry and pending badge on the recharge card', async () => {
  const onOpenBankTransferManagement = vi.fn()
  render(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        topupInfo={baseTopupInfo}
        presetAmounts={[]}
        selectedPreset={null}
        topupAmount={10}
        paymentAmount={10}
        calculating={false}
        paymentLoading={null}
        redemptionCode=''
        redeeming={false}
        onSelectPreset={vi.fn()}
        onTopupAmountChange={vi.fn()}
        onPaymentMethodSelect={vi.fn()}
        onRedemptionCodeChange={vi.fn()}
        onRedeem={vi.fn()}
        onOpenBilling={vi.fn()}
        onOpenBankTransferManagement={onOpenBankTransferManagement}
        pendingBankTransferCount={3}
      />
    </I18nextProvider>
  )

  const button = screen.getByRole('button', {
    name: /Bank Transfer Management/,
  })
  expect(button).toHaveTextContent('3')
  await userEvent.setup().click(button)
  expect(onOpenBankTransferManagement).toHaveBeenCalledOnce()
})
