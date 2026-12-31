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

async function openWechatTab(values: Partial<PaymentValues> = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <PaymentFixture values={{ ...defaults, ...values }} />
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('tab', { name: 'WeChat Pay' }))
  return user
}

afterEach(() => vi.restoreAllMocks())

describe('WeChat Pay settings', () => {
  it('shows WeChat callback hints and configuration fields', async () => {
    await openWechatTab()

    expect(screen.getByText('WeChat Pay Native Gateway')).toBeVisible()
    expect(
      screen.getByText(
        'Configuration for WeChat Pay Native (ordinary merchant APIv3)'
      )
    ).toBeVisible()
    expect(screen.getByText('<ServerAddress>/api/wechat/notify')).toBeVisible()
    expect(
      screen.getByText('<ServerAddress>/api/wechat/refund-notify')
    ).toBeVisible()
    expect(
      screen.getByRole('textbox', { name: /^Merchant ID \(mchid\)/ })
    ).toBeVisible()
    expect(
      screen.getByRole('textbox', { name: /^App ID \(appid\)/ })
    ).toBeVisible()
    expect(screen.getByLabelText(/^Merchant API private key/)).toBeVisible()
  })

  it('rejects a non-HTTPS or parameterized WeChat Notify URL before submitting', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openWechatTab()

    await user.type(
      screen.getByLabelText('Notify URL'),
      'http://pay.example.com/api/wechat/notify'
    )
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))
    expect(
      await screen.findByText(
        'Enter a valid HTTPS Notify URL without query parameters or fragment'
      )
    ).toBeVisible()
    expect(request).not.toHaveBeenCalled()

    await user.clear(screen.getByLabelText('Notify URL'))
    await user.type(
      screen.getByLabelText('Notify URL'),
      'https://pay.example.com/api/wechat/notify?x=1'
    )
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))
    expect(request).not.toHaveBeenCalled()
  })

  it('validates APIv3 key length and public key ID format', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openWechatTab()

    await user.type(screen.getByLabelText(/^APIv3 key/), 'too-short')
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))
    expect(
      await screen.findByText('The WeChat Pay APIv3 key must be 32 bytes')
    ).toBeVisible()
    expect(request).not.toHaveBeenCalled()

    await user.clear(screen.getByLabelText(/^APIv3 key/))
    await user.type(
      screen.getByLabelText(/^APIv3 key/),
      '0123456789abcdef0123456789abcdef'
    )
    await user.type(
      screen.getByLabelText(/^WeChat Pay public key ID/),
      'BAD_ID'
    )
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))
    expect(
      await screen.findByText(
        'The WeChat Pay public key ID must start with PUB_KEY_ID_ and contain only letters, digits, or underscores'
      )
    ).toBeVisible()
    expect(request).not.toHaveBeenCalled()
  })

  it('saves WeChat fields and treats secrets as write-only updates', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openWechatTab()

    await user.type(
      screen.getByLabelText(/^Merchant ID \(mchid\)/),
      '1900000109'
    )
    await user.type(
      screen.getByLabelText(/^App ID \(appid\)/),
      'wx0000000000000000'
    )
    await user.type(
      screen.getByLabelText(/^Merchant certificate serial number/),
      '0123456789ABCDEF0123456789ABCDEF01234567'
    )
    await user.type(
      screen.getByLabelText(/^WeChat Pay public key ID/),
      'PUB_KEY_ID_3000000001'
    )
    await user.type(
      screen.getByLabelText('Notify URL'),
      'https://pay.example.com/api/wechat/notify'
    )
    await user.type(
      screen.getByLabelText('Refund Notify URL'),
      'https://pay.example.com/api/wechat/refund-notify'
    )
    await user.type(
      screen.getByLabelText(/^APIv3 key/),
      '0123456789abcdef0123456789abcdef'
    )
    fireEvent.change(screen.getByLabelText(/^Merchant API private key/), {
      target: {
        value: '-----BEGIN PRIVATE KEY----- key -----END PRIVATE KEY-----',
      },
    })
    fireEvent.change(screen.getByLabelText(/^WeChat Pay public key\s*\*$/), {
      target: {
        value: '-----BEGIN PUBLIC KEY-----\npublic\n-----END PUBLIC KEY-----',
      },
    })
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))

    await waitFor(() => {
      const updates = request.mock.calls.map(
        (call) => call[1] as { key: string; value: unknown }
      )
      expect(updates).toContainEqual({
        key: 'WechatPayMchID',
        value: '1900000109',
      })
      expect(updates).toContainEqual({
        key: 'WechatPayAppID',
        value: 'wx0000000000000000',
      })
      expect(updates).toContainEqual({
        key: 'WechatPaySerialNo',
        value: '0123456789ABCDEF0123456789ABCDEF01234567',
      })
      expect(updates).toContainEqual({
        key: 'WechatPayPublicKeyID',
        value: 'PUB_KEY_ID_3000000001',
      })
      expect(updates).toContainEqual({
        key: 'WechatNotifyURL',
        value: 'https://pay.example.com/api/wechat/notify',
      })
      expect(updates).toContainEqual({
        key: 'WechatRefundNotifyURL',
        value: 'https://pay.example.com/api/wechat/refund-notify',
      })
      expect(updates).toContainEqual({
        key: 'WechatPayAPIv3Key',
        value: '0123456789abcdef0123456789abcdef',
      })
      expect(updates).toContainEqual({
        key: 'WechatPayPrivateKey',
        value: '-----BEGIN PRIVATE KEY----- key -----END PRIVATE KEY-----',
      })
      expect(updates).toContainEqual({
        key: 'WechatPayPublicKeyPEM',
        value: '-----BEGIN PUBLIC KEY-----\npublic\n-----END PUBLIC KEY-----',
      })
    })
  })

  it('marks required WeChat fields with a red star and shows the legend', async () => {
    await openWechatTab()

    expect(screen.getByText('* Required field')).toBeVisible()
    const requiredFields = [
      'Merchant ID (mchid)',
      'App ID (appid)',
      'Merchant certificate serial number',
      'Merchant API private key',
      'APIv3 key',
      'WeChat Pay public key',
      'WeChat Pay public key ID',
    ]
    for (const field of requiredFields) {
      const escaped = field.replaceAll(/[.*+?^${}()|[\]\\]/g, '\\$&')
      const input = screen.getByLabelText(new RegExp(`^${escaped}\\s*\\*$`))
      expect(input).toBeVisible()
      const label = input.id
        ? document.querySelector(`label[for="${input.id}"]`)
        : input.closest('label')
      const indicator = label?.querySelector('[data-slot="required-indicator"]')
      expect(indicator).toHaveTextContent('*')
      expect(indicator).toHaveClass('text-destructive')
    }
    const notifyInput = screen.getByLabelText('Notify URL')
    const notifyLabel = notifyInput.id
      ? document.querySelector(`label[for="${notifyInput.id}"]`)
      : notifyInput.closest('label')
    expect(
      notifyLabel?.querySelector('[data-slot="required-indicator"]')
    ).toBeNull()
  })

  it('blocks enabling when required fields are missing and lists them in a toast', async () => {
    const errorToast = vi.spyOn(toast, 'error').mockImplementation(() => '')
    const user = await openWechatTab()
    const toggle = screen.getByRole('switch', { name: 'Enable WeChat Pay' })

    await user.click(toggle)

    expect(toggle).not.toBeChecked()
    expect(errorToast).toHaveBeenCalledTimes(1)
    const message = String(errorToast.mock.calls[0][0])
    for (const field of [
      'Merchant ID (mchid)',
      'App ID (appid)',
      'Merchant certificate serial number',
      'Merchant API private key',
      'APIv3 key',
      'WeChat Pay public key',
      'WeChat Pay public key ID',
      'WeChat Pay Notify URL',
    ]) {
      expect(message).toContain(field)
    }
  })

  it('allows enabling with complete form values and saves the switch last', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openWechatTab({
      CustomCallbackAddress: 'https://cb.example.com',
    })

    await user.type(
      screen.getByLabelText(/^Merchant ID \(mchid\)/),
      '1900000109'
    )
    await user.type(
      screen.getByLabelText(/^App ID \(appid\)/),
      'wx0000000000000000'
    )
    await user.type(
      screen.getByLabelText(/^Merchant certificate serial number/),
      '0123456789ABCDEF0123456789ABCDEF01234567'
    )
    await user.type(
      screen.getByLabelText(/^WeChat Pay public key ID/),
      'PUB_KEY_ID_3000000001'
    )
    await user.type(
      screen.getByLabelText(/^APIv3 key/),
      '0123456789abcdef0123456789abcdef'
    )
    fireEvent.change(screen.getByLabelText(/^Merchant API private key/), {
      target: {
        value: '-----BEGIN PRIVATE KEY----- key -----END PRIVATE KEY-----',
      },
    })
    fireEvent.change(screen.getByLabelText(/^WeChat Pay public key\s*\*$/), {
      target: {
        value: '-----BEGIN PUBLIC KEY-----\npublic\n-----END PUBLIC KEY-----',
      },
    })

    const toggle = screen.getByRole('switch', { name: 'Enable WeChat Pay' })
    await user.click(toggle)
    expect(toggle).toBeChecked()
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))

    await waitFor(() => {
      const updates = request.mock.calls.map(
        (call) => call[1] as { key: string; value: unknown }
      )
      expect(updates).toContainEqual({ key: 'WechatPayEnabled', value: true })
      expect(updates.at(-1)).toEqual({
        key: 'WechatPayEnabled',
        value: true,
      })
    })
  })

  it('treats saved write-only secrets and valid callback address as configured', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openWechatTab({
      WechatPayMchID: '1900000109',
      WechatPayAppID: 'wx0000000000000000',
      WechatPaySerialNo: '0123456789ABCDEF0123456789ABCDEF01234567',
      WechatPayPublicKeyID: 'PUB_KEY_ID_3000000001',
      WechatPayPrivateKeyConfigured: true,
      WechatPayAPIv3KeyConfigured: true,
      WechatPayPublicKeyPEMConfigured: true,
      WechatServerAddressNotifyURLValid: true,
    })
    const toggle = screen.getByRole('switch', { name: 'Enable WeChat Pay' })

    await user.click(toggle)

    expect(toggle).toBeChecked()
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))
    await waitFor(() =>
      expect(request.mock.calls.map((call) => call[1])).toEqual([
        { key: 'WechatPayEnabled', value: true },
      ])
    )
  })

  it('accepts a public form callback address when server address flag is false', async () => {
    const user = await openWechatTab({
      WechatPayMchID: '1900000109',
      WechatPayAppID: 'wx0000000000000000',
      WechatPaySerialNo: '0123456789ABCDEF0123456789ABCDEF01234567',
      WechatPayPublicKeyID: 'PUB_KEY_ID_3000000001',
      WechatPayPrivateKeyConfigured: true,
      WechatPayAPIv3KeyConfigured: true,
      WechatPayPublicKeyPEMConfigured: true,
      CustomCallbackAddress: 'https://cb.example.com',
      WechatServerAddressNotifyURLValid: false,
    })
    const toggle = screen.getByRole('switch', { name: 'Enable WeChat Pay' })

    await user.click(toggle)

    expect(toggle).toBeChecked()
  })

  it('blocks enabling when explicit notify URL is not public HTTPS', async () => {
    const errorToast = vi.spyOn(toast, 'error').mockImplementation(() => '')
    const user = await openWechatTab({
      WechatPayMchID: '1900000109',
      WechatPayAppID: 'wx0000000000000000',
      WechatPaySerialNo: '0123456789ABCDEF0123456789ABCDEF01234567',
      WechatPayPublicKeyID: 'PUB_KEY_ID_3000000001',
      WechatPayPrivateKeyConfigured: true,
      WechatPayAPIv3KeyConfigured: true,
      WechatPayPublicKeyPEMConfigured: true,
      WechatServerAddressNotifyURLValid: true,
    })
    await user.type(
      screen.getByLabelText('Notify URL'),
      'https://localhost/api/wechat/notify'
    )
    const toggle = screen.getByRole('switch', { name: 'Enable WeChat Pay' })

    await user.click(toggle)

    expect(toggle).not.toBeChecked()
    expect(errorToast).toHaveBeenCalledTimes(1)
    expect(String(errorToast.mock.calls[0][0])).toContain(
      'WeChat Pay Notify URL'
    )
  })

  it('always allows disabling without validation and saves it before clearing fields', async () => {
    const errorToast = vi.spyOn(toast, 'error').mockImplementation(() => '')
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openWechatTab({
      WechatPayEnabled: true,
      WechatPayMchID: '1900000109',
    })
    const toggle = screen.getByRole('switch', { name: 'Enable WeChat Pay' })

    await user.click(toggle)
    expect(toggle).not.toBeChecked()
    expect(errorToast).not.toHaveBeenCalled()

    await user.clear(screen.getByLabelText(/^Merchant ID \(mchid\)/))
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))
    await waitFor(() =>
      expect(request.mock.calls.map((call) => call[1])).toEqual([
        { key: 'WechatPayEnabled', value: false },
        { key: 'WechatPayMchID', value: '' },
      ])
    )
  })

  it('does not send blank secret fields when updating other settings', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openWechatTab()

    fireEvent.change(screen.getByLabelText('Minimum top-up'), {
      target: { value: '2' },
    })
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))

    await waitFor(() =>
      expect(request.mock.calls.map((call) => call[1])).toEqual([
        { key: 'WechatMinTopUp', value: 2 },
      ])
    )
  })

  it('keeps the enable switch next to its label in a compact row above the description', async () => {
    await openWechatTab()

    const toggle = screen.getByRole('switch', { name: 'Enable WeChat Pay' })
    const label = screen.getByText('Enable WeChat Pay')
    const row = label.parentElement

    expect(row).toContainElement(toggle)
    expect(row).toHaveClass('flex', 'items-center', 'gap-3')
    expect(row).not.toHaveClass('justify-between')

    const description = screen.getByText(
      'Show WeChat Pay as a top-up method when enabled and configuration is complete'
    )
    const formItem = label.closest('[data-slot="form-item"]')
    expect(formItem).toContainElement(description)
    expect(row).not.toContainElement(description)
  })
})
