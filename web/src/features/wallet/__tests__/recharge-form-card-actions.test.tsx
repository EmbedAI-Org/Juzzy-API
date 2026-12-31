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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import type { ComponentProps } from 'react'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { beforeEach, expect, it, vi } from 'vitest'

import { RechargeFormCard } from '@/features/wallet/components/recharge-form-card'
import en from '@/i18n/locales/en.json'

const i18n = createInstance()

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en },
    interpolation: { escapeValue: false },
  })
})

function renderCard(
  props: Partial<ComponentProps<typeof RechargeFormCard>> = {}
) {
  return render(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        topupInfo={{
          enable_online_topup: false,
          enable_stripe_topup: false,
          pay_methods: [],
          min_topup: 1,
          stripe_min_topup: 1,
          amount_options: [],
          discount: {},
          enable_redemption: false,
        }}
        presetAmounts={[]}
        selectedPreset={null}
        topupAmount={1}
        paymentAmount={1}
        calculating={false}
        paymentLoading={null}
        redemptionCode=''
        redeeming={false}
        onSelectPreset={vi.fn()}
        onTopupAmountChange={vi.fn()}
        onPaymentMethodSelect={vi.fn()}
        onRedemptionCodeChange={vi.fn()}
        onRedeem={vi.fn()}
        {...props}
      />
    </I18nextProvider>
  )
}

it('places Refund Management left of Order History and shows pending badge only when positive', async () => {
  const onOpenRefundManagement = vi.fn()
  const onOpenBilling = vi.fn()
  renderCard({
    onOpenRefundManagement,
    onOpenBilling,
    pendingRefundCount: 2,
  })

  const refundButton = screen.getByRole('button', {
    name: /Refund Management/,
  })
  const historyButton = screen.getByRole('button', { name: 'Order History' })
  expect(refundButton).toHaveTextContent('2')
  expect(
    refundButton.compareDocumentPosition(historyButton) &
      Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()

  const user = userEvent.setup()
  await user.click(refundButton)
  expect(onOpenRefundManagement).toHaveBeenCalledOnce()
  await user.click(historyButton)
  expect(onOpenBilling).toHaveBeenCalledOnce()
})

it('hides the pending badge when the count is zero', () => {
  renderCard({
    onOpenRefundManagement: vi.fn(),
    onOpenBilling: vi.fn(),
    pendingRefundCount: 0,
  })

  const refundButton = screen.getByRole('button', {
    name: 'Refund Management',
  })
  expect(refundButton).not.toHaveTextContent('0')
})

it('does not show Refund Management for non-admin cards', () => {
  renderCard({ onOpenBilling: vi.fn() })

  expect(
    screen.queryByRole('button', { name: /Refund Management/ })
  ).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Order History' })).toBeVisible()
})

it('keeps the bank transfer method clickable below its minimum and only disables other methods', async () => {
  const onPaymentMethodSelect = vi.fn()
  renderCard({
    topupInfo: {
      enable_online_topup: true,
      enable_bank_transfer_topup: true,
      bank_transfer_min_topup: 5,
      bank_transfer_eligible: true,
      bank_transfer_ineligible_reason: '',
      enable_stripe_topup: false,
      pay_methods: [
        { name: 'Alipay', type: 'alipay_direct', min_topup: 5 },
        { name: 'Bank Transfer', type: 'bank_transfer', min_topup: 5 },
      ],
      min_topup: 5,
      stripe_min_topup: 1,
      amount_options: [],
      discount: {},
      enable_redemption: false,
    },
    topupAmount: 1,
    onPaymentMethodSelect,
  })

  const alipayButton = screen.getByRole('button', { name: /^Alipay/ })
  const bankButton = screen.getByRole('button', { name: 'Bank Transfer' })
  expect(alipayButton).toBeDisabled()
  expect(bankButton).toBeEnabled()
  await userEvent.setup().click(bankButton)
  expect(onPaymentMethodSelect).toHaveBeenCalledWith(
    expect.objectContaining({ type: 'bank_transfer' })
  )
})

it('replaces presets with the inline bank transfer panel while bank mode is active', () => {
  renderCard({
    topupInfo: {
      enable_online_topup: true,
      enable_bank_transfer_topup: true,
      bank_transfer_min_topup: 2,
      bank_transfer_eligible: true,
      bank_transfer_ineligible_reason: '',
      enable_stripe_topup: false,
      pay_methods: [
        { name: 'Alipay', type: 'alipay_direct', min_topup: 1 },
        { name: 'Bank Transfer', type: 'bank_transfer', min_topup: 2 },
      ],
      min_topup: 1,
      stripe_min_topup: 1,
      amount_options: [],
      discount: {},
      enable_redemption: false,
    },
    presetAmounts: [{ value: 77, discount: 1 }],
    topupAmount: 10,
    paymentAmount: 10,
    bankTransferMode: true,
  })

  expect(screen.queryByText('77')).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Generate Transfer Order' })
  ).toBeVisible()
  const input = screen.getByRole('spinbutton')
  expect(input).toHaveValue(10)
  expect(input).toHaveClass('w-full', 'sm:w-52')
  expect(input.parentElement).toHaveClass('flex', 'flex-wrap', 'items-center')
  expect(input.parentElement).not.toHaveClass('grid')
  const payableLabel = screen.getByText('Amount to pay:')
  expect(payableLabel.parentElement).toHaveClass('sm:w-48')
})

it('keeps the compact custom amount row and shows the calculating state', () => {
  renderCard({
    topupInfo: {
      enable_online_topup: true,
      enable_bank_transfer_topup: false,
      enable_stripe_topup: false,
      pay_methods: [{ name: 'Alipay', type: 'alipay_direct', min_topup: 1 }],
      min_topup: 1,
      stripe_min_topup: 1,
      amount_options: [],
      discount: {},
      enable_redemption: false,
    },
    topupAmount: 10,
    paymentAmount: 12.5,
    calculating: true,
  })

  const input = screen.getByRole('spinbutton')
  expect(input).toHaveClass('w-full', 'sm:w-52')
  expect(input.parentElement).toHaveClass('flex', 'flex-wrap', 'items-center')
  const payableBox = screen.getByText('Amount to pay:').parentElement
  expect(payableBox).toHaveClass('sm:w-48')
  expect(screen.getByText('Amount to pay:')).toBeVisible()
  expect(payableBox?.querySelector('[data-slot="skeleton"]')).toBeTruthy()
})
