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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState, type ComponentProps } from 'react'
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
  AlipaySandbox: false,
  AlipayAppID: '',
  AlipayPrivateKey: '',
  AlipayAppCert: '',
  AlipayRootCert: '',
  AlipayPublicCert: '',
  AlipayNotifyURL: '',
  AlipayMinTopUp: 1,
  AlipayLatePaymentGraceHours: 24,
  AlipayRefundBalanceThresholdPercent: 98,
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

async function openAlipayTab(values: Partial<PaymentValues> = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <PaymentFixture values={{ ...defaults, ...values }} />
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('tab', { name: 'Alipay' }))
  return user
}

afterEach(() => vi.restoreAllMocks())

describe('Alipay direct settings', () => {
  it('describes PC website payment and its required product', async () => {
    await openAlipayTab()

    expect(
      screen.getByText('Configuration for Alipay direct (PC website payment)')
    ).toBeVisible()
    expect(
      screen.getByText(
        'The Alipay merchant application must have the PC website payment product enabled.'
      )
    ).toBeVisible()
  })

  it('rejects a Notify URL with query parameters before submitting', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openAlipayTab({ AlipayEnabled: true })

    await user.type(
      screen.getByRole('textbox', { name: 'Notify URL' }),
      'https://pay.example.com/api/alipay/notify?channel=alipay'
    )
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))

    expect(
      await screen.findByText(
        'Enter a valid http(s) Notify URL without query parameters or fragment'
      )
    ).toBeVisible()
    expect(request).not.toHaveBeenCalled()
  })

  it('saves the Notify URL before enabling production Alipay', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openAlipayTab({
      AlipayEnabled: false,
      AlipaySandbox: false,
    })

    await user.type(
      screen.getByRole('textbox', { name: 'Notify URL' }),
      'https://pay.example.com/api/alipay/notify'
    )
    await user.click(
      screen.getByRole('switch', { name: 'Enable Alipay direct' })
    )
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))

    await waitFor(() =>
      expect(request.mock.calls.map((call) => call[1])).toEqual([
        {
          key: 'AlipayNotifyURL',
          value: 'https://pay.example.com/api/alipay/notify',
        },
        { key: 'AlipayEnabled', value: true },
      ])
    )
  })

  it('shows the sandbox callback warning when Notify URL is optional', async () => {
    await openAlipayTab({ AlipaySandbox: true })

    expect(
      screen.getByText(
        'In sandbox mode an empty Notify URL is allowed, but settlement then relies on the backend reconciliation task. Configure a public HTTPS URL to test asynchronous notifications.'
      )
    ).toBeVisible()
  })

  it('rejects a fractional late payment grace period', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openAlipayTab()

    const input = screen.getByRole('spinbutton', {
      name: 'Late payment grace period (hours)',
    })
    await user.clear(input)
    await user.type(input, '1.5')
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))

    expect(
      await screen.findByText('Enter a whole number between 0 and 720')
    ).toBeVisible()
    expect(request).not.toHaveBeenCalled()
  })

  it('saves the late payment grace period', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openAlipayTab()

    const input = screen.getByRole('spinbutton', {
      name: 'Late payment grace period (hours)',
    })
    fireEvent.change(input, { target: { value: '12' } })
    expect(input).toHaveValue(12)
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))

    await waitFor(() =>
      expect(request.mock.calls.map((call) => call[1])).toContainEqual({
        key: 'AlipayLatePaymentGraceHours',
        value: 12,
      })
    )
  })

  it('validates and saves the refund balance threshold percent', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openAlipayTab()

    const input = screen.getByRole('spinbutton', {
      name: 'Refund balance threshold (%)',
    })
    await user.clear(input)
    await user.type(input, '101')
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))
    expect(
      await screen.findByText('Enter a whole number between 1 and 100')
    ).toBeVisible()
    expect(request).not.toHaveBeenCalled()

    fireEvent.change(input, { target: { value: '95' } })
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))
    await waitFor(() =>
      expect(request.mock.calls.map((call) => call[1])).toContainEqual({
        key: 'AlipayRefundBalanceThresholdPercent',
        value: 95,
      })
    )
  })
})
