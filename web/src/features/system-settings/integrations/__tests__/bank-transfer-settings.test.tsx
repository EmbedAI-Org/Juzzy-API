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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState, type ComponentProps } from 'react'
import { toast } from 'sonner'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { PaymentSettingsSection } from '../payment-settings-section'

type PaymentProps = ComponentProps<typeof PaymentSettingsSection>
type PaymentValues = PaymentProps['defaultValues']

const defaults: PaymentValues = {
  PayAddress: '',
  EpayId: '',
  EpayKey: '',
  EpaySignType: 'MD5',
  EpayMerchantPrivateKey: '',
  EpayPlatformPublicKey: '',
  Price: 1,
  MinTopUp: 1,
  CustomCallbackAddress: '',
  PayMethods: '[]',
  AmountOptions: '[]',
  AmountDiscount: '{}',
  AlipayEnabled: false,
  AlipaySandbox: true,
  AlipayAppID: '',
  AlipayPrivateKey: '',
  AlipayAppCert: '',
  AlipayRootCert: '',
  AlipayPublicCert: '',
  AlipayNotifyURL: '',
  AlipayMinTopUp: 1,
  AlipayLatePaymentGraceHours: 24,
  WechatPayEnabled: false,
  WechatPayMchID: '',
  WechatPayAppID: '',
  WechatPaySerialNo: '',
  WechatPayPrivateKey: '',
  WechatPayAPIv3Key: '',
  WechatPayPublicKeyPEM: '',
  WechatPayPublicKeyID: '',
  WechatNotifyURL: '',
  WechatRefundNotifyURL: '',
  WechatMinTopUp: 1,
  WechatLatePaymentGraceHours: 24,
  WechatPayPrivateKeyConfigured: false,
  WechatPayAPIv3KeyConfigured: false,
  WechatPayPublicKeyPEMConfigured: false,
  WechatNotifyURLValid: false,
  WechatServerAddressNotifyURLValid: false,
  BankTransferEnabled: false,
  BankTransferAccountName: '',
  BankTransferBankName: '',
  BankTransferAccountNumber: '',
  BankTransferBankCode: '',
  BankTransferInstructions: '',
  BankTransferMinTopUp: 1,
  StripeApiSecret: '',
  StripeWebhookSecret: '',
  StripePriceId: '',
  StripeUnitPrice: 8,
  StripeMinTopUp: 1,
  StripePromotionCodesEnabled: false,
  CreemApiKey: '',
  CreemWebhookSecret: '',
  CreemTestMode: false,
  CreemProducts: '[]',
}

function PaymentFixture(props: { values: PaymentValues }) {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  return (
    <SettingsPageProvider actionsContainer={actions}>
      <div ref={setActions} />
      <PaymentSettingsSection
        defaultValues={props.values}
        waffoDefaultValues={{
          WaffoEnabled: false,
          WaffoApiKey: '',
          WaffoPrivateKey: '',
          WaffoPublicCert: '',
          WaffoSandboxPublicCert: '',
          WaffoSandboxApiKey: '',
          WaffoSandboxPrivateKey: '',
          WaffoSandbox: false,
          WaffoMerchantId: '',
          WaffoCurrency: 'USD',
          WaffoUnitPrice: 1,
          WaffoMinTopUp: 1,
          WaffoNotifyUrl: '',
          WaffoReturnUrl: '',
          WaffoPayMethods: '[]',
        }}
        waffoPancakeDefaultValues={{
          WaffoPancakeMerchantID: '',
          WaffoPancakePrivateKey: '',
          WaffoPancakeReturnURL: '',
        }}
        complianceDefaults={{
          confirmed: true,
          termsVersion: 'v1',
          confirmedAt: 1,
          confirmedBy: 1,
        }}
      />
    </SettingsPageProvider>
  )
}

async function openBankTransferTab(values: Partial<PaymentValues> = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <PaymentFixture values={{ ...defaults, ...values }} />
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('tab', { name: 'Bank Transfer' }))
  return user
}

afterEach(() => vi.restoreAllMocks())

describe('Bank Transfer settings', () => {
  it('marks required fields with red stars and shows the legend', async () => {
    await openBankTransferTab()

    expect(screen.getByText('* Required field')).toBeVisible()
    for (const field of [
      'Receiving account name',
      'Bank name',
      'Receiving account number',
    ]) {
      const escaped = field.replaceAll(/[.*+?^${}()|[\]\\]/g, '\\$&')
      const input = screen.getByLabelText(new RegExp(`^${escaped}\\s*\\*$`))
      const label = input.id
        ? document.querySelector(`label[for="${input.id}"]`)
        : input.closest('label')
      const indicator = label?.querySelector('[data-slot="required-indicator"]')
      expect(indicator).toHaveTextContent('*')
      expect(indicator).toHaveClass('text-destructive')
    }
    for (const field of [
      'Bank code',
      'Transfer instructions',
      'Minimum top-up',
    ]) {
      const input = screen.getByLabelText(new RegExp(`^${field}$`))
      const label = input.id
        ? document.querySelector(`label[for="${input.id}"]`)
        : input.closest('label')
      expect(
        label?.querySelector('[data-slot="required-indicator"]')
      ).toBeNull()
    }
  })

  it('blocks enabling when required fields are missing and lists them', async () => {
    const errorToast = vi.spyOn(toast, 'error').mockImplementation(() => '')
    const user = await openBankTransferTab()
    const toggle = screen.getByRole('switch', { name: 'Enable Bank Transfer' })

    await user.click(toggle)

    expect(toggle).not.toBeChecked()
    expect(errorToast).toHaveBeenCalledTimes(1)
    const message = String(errorToast.mock.calls[0][0])
    expect(message).toContain('Receiving account name')
    expect(message).toContain('Bank name')
    expect(message).toContain('Receiving account number')
  })

  it('saves complete configuration and enables last', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openBankTransferTab()

    await user.type(
      screen.getByLabelText(/^Receiving account name/),
      'Example Co., Ltd.'
    )
    await user.type(screen.getByLabelText(/^Bank name/), 'Example Bank')
    await user.type(
      screen.getByLabelText(/^Receiving account number/),
      '6222021234567890123'
    )
    await user.type(screen.getByLabelText('Bank code'), '102100099996')
    await user.type(
      screen.getByLabelText('Transfer instructions'),
      'Include order number'
    )
    const toggle = screen.getByRole('switch', { name: 'Enable Bank Transfer' })
    await user.click(toggle)
    expect(toggle).toBeChecked()

    await user.click(screen.getByRole('button', { name: 'Save all settings' }))
    await waitFor(() => {
      const updates = request.mock.calls.map(
        (call) => call[1] as { key: string; value: unknown }
      )
      expect(updates).toContainEqual({
        key: 'BankTransferAccountName',
        value: 'Example Co., Ltd.',
      })
      expect(updates).toContainEqual({
        key: 'BankTransferAccountNumber',
        value: '6222021234567890123',
      })
      expect(updates.at(-1)).toEqual({
        key: 'BankTransferEnabled',
        value: true,
      })
    })
  })

  it('always allows disabling and saves it before clearing fields', async () => {
    const errorToast = vi.spyOn(toast, 'error').mockImplementation(() => '')
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openBankTransferTab({
      BankTransferEnabled: true,
      BankTransferAccountName: 'Example Co., Ltd.',
    })
    const toggle = screen.getByRole('switch', { name: 'Enable Bank Transfer' })
    await user.click(toggle)
    expect(toggle).not.toBeChecked()
    expect(errorToast).not.toHaveBeenCalled()
    await user.clear(screen.getByLabelText(/^Receiving account name/))
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))
    await waitFor(() =>
      expect(request.mock.calls.map((call) => call[1])).toEqual([
        { key: 'BankTransferEnabled', value: false },
        { key: 'BankTransferAccountName', value: '' },
      ])
    )
  })
})
