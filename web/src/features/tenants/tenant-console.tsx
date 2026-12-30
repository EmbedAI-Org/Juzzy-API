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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { submitPaymentForm } from '@/features/wallet/lib'
import { useTopupInfo } from '@/features/wallet/hooks'
import type { TenantConsoleSection } from '@/lib/menu-capabilities'
import { handleServerError } from '@/lib/handle-server-error'
import { STATUS_QUERY_KEY } from '@/lib/status-query'

import { tenantSettingLabel } from './labels'

import {
  createTenantPrepaidOrder,
  getTenantBrand,
  getTenantPrepaidOrders,
  getTenantRedemptions,
  getTenantReports,
  getTenantSettings,
  getTenantUsers,
  invalidateTenantRedemption,
  refundTenantPrepaidOrder,
  updateTenantBrand,
  updateTenantSettings,
} from './api'
import type {
  TenantPrepaidOrder,
  TenantSettingDefinition,
  TenantSettingValues,
} from './types'

import { TenantChannelConsole } from './channel-console'
import { TenantModelCatalog } from './model-catalog'

function formatValue(value: unknown): string {
  if (value === undefined || value === null) return ''
  if (typeof value === 'string') return value
  if (typeof value === 'boolean' || typeof value === 'number') {
    return String(value)
  }
  return JSON.stringify(value)
}

function SettingsEditor(props: {
  section: 'brand' | 'settings'
  definitions: TenantSettingDefinition[]
  values: TenantSettingValues
  onSave: (values: TenantSettingValues) => Promise<void>
  saving: boolean
}) {
  const { t } = useTranslation()
  const [draft, setDraft] = useState<TenantSettingValues>({ ...props.values })

  const updateDraft = (key: string, value: unknown) => {
    setDraft((prev) => ({ ...prev, [key]: value }))
  }

  const handleSave = async () => {
    const payload: TenantSettingValues = {}
    for (const definition of props.definitions) {
      if (definition.scope !== 'tenant_override') continue
      const value = draft[definition.key]
      if (definition.value_type === 'json' && typeof value === 'string') {
        try {
          payload[definition.key] = JSON.parse(value)
        } catch {
          payload[definition.key] = value
        }
      } else {
        payload[definition.key] = value
      }
    }
    await props.onSave(payload)
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>
          {props.section === 'brand' ? t('Brand') : t('Tenant Settings')}
        </CardTitle>
      </CardHeader>
      <CardContent className='space-y-4'>
        {props.definitions.length === 0 ? (
          <p className='text-muted-foreground text-sm'>
            {t('No configurable settings')}
          </p>
        ) : (
          props.definitions.map((definition) => {
            if (definition.scope !== 'tenant_override') {
              return (
                <div
                  key={definition.key}
                  className='flex items-center justify-between gap-2 rounded-md border px-3 py-2 text-sm'
                >
                  <span>{tenantSettingLabel(t, definition.key)}</span>
                  <Badge variant='outline'>{t('Read-only')}</Badge>
                </div>
              )
            }
            const value = draft[definition.key]
            const inputId = `tenant-setting-${definition.key}`
            let control
            if (definition.value_type === 'bool') {
              control = (
                <Switch
                  id={inputId}
                  checked={value === true}
                  onCheckedChange={(checked) =>
                    updateDraft(definition.key, checked)
                  }
                />
              )
            } else if (definition.value_type === 'json') {
              control = (
                <Textarea
                  id={inputId}
                  rows={3}
                  value={formatValue(value)}
                  onChange={(event) =>
                    updateDraft(definition.key, event.target.value)
                  }
                />
              )
            } else {
              control = (
                <Input
                  id={inputId}
                  value={formatValue(value)}
                  onChange={(event) =>
                    updateDraft(definition.key, event.target.value)
                  }
                />
              )
            }
            return (
              <div key={definition.key} className='space-y-2'>
                <Label htmlFor={inputId}>
                  {tenantSettingLabel(t, definition.key)}
                </Label>
                {control}
              </div>
            )
          })
        )}
        <Button onClick={handleSave} disabled={props.saving}>
          {t('Save')}
        </Button>
      </CardContent>
    </Card>
  )
}

function BrandSection() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const brandQuery = useQuery({
    queryKey: ['tenant', 'brand'],
    queryFn: getTenantBrand,
  })
  const settingsQuery = useQuery({
    queryKey: ['tenant', 'settings'],
    queryFn: getTenantSettings,
  })

  const brandDefinitions = (settingsQuery.data?.whitelist ?? []).filter(
    (item) => item.category === 'brand'
  )

  const mutation = useMutation({
    mutationFn: (values: TenantSettingValues) => updateTenantBrand(values),
    onSuccess: async () => {
      toast.success(t('Saved'))
      await queryClient.invalidateQueries({ queryKey: ['tenant', 'brand'] })
      await queryClient.invalidateQueries({ queryKey: ['tenant', 'settings'] })
      await queryClient.invalidateQueries({ queryKey: STATUS_QUERY_KEY })
    },
    onError: (error) => handleServerError(error, t('Save failed')),
  })

  if (brandQuery.isLoading || settingsQuery.isLoading) {
    return <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
  }

  return (
    <SettingsEditor
      section='brand'
      definitions={brandDefinitions}
      values={(brandQuery.data?.values ?? {}) as TenantSettingValues}
      onSave={async (values) => {
        await mutation.mutateAsync(values)
      }}
      saving={mutation.isPending}
    />
  )
}

function TenantSettingsSection() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const settingsQuery = useQuery({
    queryKey: ['tenant', 'settings'],
    queryFn: getTenantSettings,
  })

  const mutation = useMutation({
    mutationFn: (values: TenantSettingValues) => updateTenantSettings(values),
    onSuccess: async () => {
      toast.success(t('Saved'))
      await queryClient.invalidateQueries({ queryKey: ['tenant', 'settings'] })
      await queryClient.invalidateQueries({ queryKey: STATUS_QUERY_KEY })
    },
    onError: (error) => handleServerError(error, t('Save failed')),
  })

  if (settingsQuery.isLoading) {
    return <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
  }

  return (
    <SettingsEditor
      section='settings'
      definitions={settingsQuery.data?.whitelist ?? []}
      values={(settingsQuery.data?.values ?? {}) as TenantSettingValues}
      onSave={async (values) => {
        await mutation.mutateAsync(values)
      }}
      saving={mutation.isPending}
    />
  )
}

function UsersSection() {
  const { t } = useTranslation()
  const usersQuery = useQuery({
    queryKey: ['tenant', 'users'],
    queryFn: () => getTenantUsers(1, 50),
  })

  let body
  if (usersQuery.isLoading) {
    body = <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
  } else if ((usersQuery.data?.items.length ?? 0) === 0) {
    body = <p className='text-muted-foreground text-sm'>{t('No users')}</p>
  } else {
    body = usersQuery.data?.items.map((user) => (
      <div
        key={user.id}
        className='flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-sm'
      >
        <span className='font-medium'>{user.username}</span>
        <span className='text-muted-foreground'>{user.email}</span>
        <span>
          {t('Balance')}: {user.quota}
        </span>
        <span>
          {t('Used')}: {user.used_quota}
        </span>
      </div>
    ))
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Tenant Users')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-2'>{body}</CardContent>
    </Card>
  )
}

function redemptionStatusLabel(status: number, t: (key: string) => string) {
  switch (status) {
    case 1:
      return t('Enabled')
    case 2:
      return t('Disabled')
    case 3:
      return t('Used')
    default:
      return String(status)
  }
}

function prepaidOrderStatusLabel(status: string, t: (key: string) => string) {
  switch (status) {
    case 'pending':
      return t('Pending payment')
    case 'paid':
      return t('Paid')
    case 'failed':
      return t('Failed')
    case 'refunded':
      return t('Refunded')
    case 'partial_refunded':
      return t('Partially refunded')
    case 'expired':
      return t('Expired')
    default:
      return status
  }
}

function PrepaidOrdersCard() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { topupInfo } = useTopupInfo()
  const payMethods = useMemo(
    () => topupInfo?.pay_methods ?? [],
    [topupInfo]
  )
  const [name, setName] = useState('')
  const [count, setCount] = useState('1')
  const [unitAmount, setUnitAmount] = useState('')
  const [expiresAt, setExpiresAt] = useState('')
  const [paymentMethod, setPaymentMethod] = useState('')
  const [expandedOrderId, setExpandedOrderId] = useState<number | null>(null)

  const ordersQuery = useQuery({
    queryKey: ['tenant', 'prepaid-orders'],
    queryFn: () => getTenantPrepaidOrders(1, 50),
  })
  const prepaidRedemptionsQuery = useQuery({
    queryKey: ['tenant', 'redemptions', 'prepaid'],
    queryFn: () => getTenantRedemptions(1, 200),
  })

  useEffect(() => {
    if (!paymentMethod && payMethods.length > 0) {
      setPaymentMethod(payMethods[0].type)
    }
  }, [payMethods, paymentMethod])

  const createMutation = useMutation({
    mutationFn: () => {
      const unitMinor = Math.round(Number(unitAmount) * 100)
      const expiresUnix = expiresAt
        ? Math.floor(new Date(expiresAt).getTime() / 1000)
        : 0
      return createTenantPrepaidOrder({
        name: name.trim(),
        count: Number(count),
        unit_amount_minor: unitMinor,
        expired_time: expiresUnix,
        payment_method: paymentMethod,
      })
    },
    onSuccess: async (result) => {
      toast.success(t('Prepaid order created'))
      if (result.pay_url && result.pay_params) {
        submitPaymentForm(result.pay_url, result.pay_params)
      }
      setName('')
      setCount('1')
      setUnitAmount('')
      setExpiresAt('')
      await queryClient.invalidateQueries({
        queryKey: ['tenant', 'prepaid-orders'],
      })
    },
    onError: (error) =>
      handleServerError(error, t('Create prepaid order failed')),
  })

  const refundMutation = useMutation({
    mutationFn: (id: number) => refundTenantPrepaidOrder(id),
    onSuccess: async () => {
      toast.success(t('Prepaid order refunded'))
      await Promise.all([
        queryClient.invalidateQueries({
          queryKey: ['tenant', 'prepaid-orders'],
        }),
        queryClient.invalidateQueries({
          queryKey: ['tenant', 'redemptions'],
        }),
      ])
    },
    onError: (error) =>
      handleServerError(error, t('Refund prepaid order failed')),
  })

  const copyCode = (value: string) => {
    if (!value) return
    void navigator.clipboard?.writeText(value)
    toast.success(t('Copied'))
  }

  const unitMinor = Math.round(Number(unitAmount) * 100)
  const canSubmit =
    name.trim().length > 0 &&
    Number.isInteger(Number(count)) &&
    Number(count) > 0 &&
    unitMinor > 0 &&
    paymentMethod.length > 0 &&
    !createMutation.isPending

  const renderOrders = () => {
    if (ordersQuery.isLoading) {
      return <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
    }
    const orders: TenantPrepaidOrder[] = ordersQuery.data?.items ?? []
    if (orders.length === 0) {
      return (
        <p className='text-muted-foreground text-sm'>
          {t('No prepaid orders')}
        </p>
      )
    }
    const allCodes = prepaidRedemptionsQuery.data?.items ?? []
    return orders.map((order) => {
      const refundable =
        order.status === 'paid' || order.status === 'partial_refunded'
      const hasCodes =
        refundable || order.status === 'refunded'
      const orderCodes = allCodes.filter(
        (code) => code.source_order_id === order.id
      )
      const expanded = expandedOrderId === order.id
      return (
        <div key={order.id} className='rounded-md border'>
          <div className='flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-sm'>
            <span className='font-medium'>{order.name || order.trade_no}</span>
            <span>
              {t('Status')}: {prepaidOrderStatusLabel(order.status, t)}
            </span>
            <span>
              {t('Quantity')}: {order.count}
            </span>
            <span>
              {t('Unit price')}: ¥{(order.unit_amount_minor / 100).toFixed(2)}
            </span>
            <div className='flex items-center gap-2'>
              {hasCodes && (
                <Button
                  size='sm'
                  variant='outline'
                  onClick={() =>
                    setExpandedOrderId(expanded ? null : order.id)
                  }
                >
                  {expanded ? t('Hide codes') : t('View codes')}
                </Button>
              )}
              {refundable && (
                <Button
                  size='sm'
                  variant='outline'
                  disabled={refundMutation.isPending}
                  onClick={() => refundMutation.mutate(order.id)}
                >
                  {t('Refund')}
                </Button>
              )}
            </div>
          </div>
          {expanded && (
            <div className='space-y-1 border-t px-3 py-2 text-xs'>
              {orderCodes.length === 0 ? (
                <p className='text-muted-foreground'>
                  {t('No redemption codes')}
                </p>
              ) : (
                orderCodes.map((code) => {
                  const enabled =
                    code.status === 1 &&
                    code.redeemed_time === 0 &&
                    code.used_user_id === 0
                  return (
                    <div
                      key={code.id}
                      className='flex flex-wrap items-center justify-between gap-2'
                    >
                      <code className='font-mono break-all'>{code.key}</code>
                      <span>
                        {t('Status')}: {redemptionStatusLabel(code.status, t)}
                      </span>
                      <span>
                        {t('Quota')}: {code.quota}
                      </span>
                      {enabled && (
                        <Button
                          size='sm'
                          variant='outline'
                          onClick={() => copyCode(code.key)}
                        >
                          {t('Copy')}
                        </Button>
                      )}
                    </div>
                  )
                })
              )}
            </div>
          )}
        </div>
      )
    })
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Prepaid Orders')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-4'>
        <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-3'>
          <div className='space-y-1'>
            <Label htmlFor='prepaid-order-name'>{t('Name')}</Label>
            <Input
              id='prepaid-order-name'
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder={t('Prepaid order name')}
            />
          </div>
          <div className='space-y-1'>
            <Label htmlFor='prepaid-order-count'>{t('Quantity')}</Label>
            <Input
              id='prepaid-order-count'
              type='number'
              min={1}
              value={count}
              onChange={(event) => setCount(event.target.value)}
            />
          </div>
          <div className='space-y-1'>
            <Label htmlFor='prepaid-order-unit'>
              {t('Unit price (CNY)')}
            </Label>
            <Input
              id='prepaid-order-unit'
              type='number'
              min={0.01}
              step={0.01}
              value={unitAmount}
              onChange={(event) => setUnitAmount(event.target.value)}
            />
          </div>
          <div className='space-y-1'>
            <Label htmlFor='prepaid-order-expiry'>
              {t('Expiration time (optional)')}
            </Label>
            <Input
              id='prepaid-order-expiry'
              type='datetime-local'
              value={expiresAt}
              onChange={(event) => setExpiresAt(event.target.value)}
            />
          </div>
          <div className='space-y-1'>
            <Label htmlFor='prepaid-order-method'>{t('Payment method')}</Label>
            <select
              id='prepaid-order-method'
              className='border-input h-9 w-full rounded-md border bg-transparent px-2 text-sm'
              value={paymentMethod}
              onChange={(event) => setPaymentMethod(event.target.value)}
            >
              {payMethods.length === 0 && (
                <option value=''>{t('No payment methods available')}</option>
              )}
              {payMethods.map((method) => (
                <option key={method.type} value={method.type}>
                  {method.name}
                </option>
              ))}
            </select>
          </div>
        </div>
        <Button
          size='sm'
          disabled={!canSubmit}
          onClick={() => createMutation.mutate()}
        >
          {t('Create prepaid order')}
        </Button>
        <div className='space-y-2'>{renderOrders()}</div>
      </CardContent>
    </Card>
  )
}

function RedemptionsSection() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const redemptionsQuery = useQuery({
    queryKey: ['tenant', 'redemptions'],
    queryFn: () => getTenantRedemptions(1, 50),
  })
  const mutation = useMutation({
    mutationFn: (id: number) => invalidateTenantRedemption(id),
    onSuccess: async () => {
      toast.success(t('Redemption invalidated'))
      await queryClient.invalidateQueries({
        queryKey: ['tenant', 'redemptions'],
      })
    },
    onError: (error) =>
      handleServerError(error, t('Invalidate redemption failed')),
  })

  let body
  if (redemptionsQuery.isLoading) {
    body = <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
  } else if ((redemptionsQuery.data?.items.length ?? 0) === 0) {
    body = (
      <p className='text-muted-foreground text-sm'>
        {t('No redemption codes')}
      </p>
    )
  } else {
    body = redemptionsQuery.data?.items.map((item) => {
      const invalidatable =
        item.status === 1 && item.redeemed_time === 0 && item.used_user_id === 0
      return (
        <div
          key={item.id}
          className='flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-sm'
        >
          <span className='font-medium'>{item.name}</span>
          {item.key && (
            <div className='flex items-center gap-2'>
              <code className='font-mono break-all text-xs'>{item.key}</code>
              {invalidatable && (
                <Button
                  size='sm'
                  variant='outline'
                  onClick={() => {
                    if (!item.key) return
                    void navigator.clipboard?.writeText(item.key)
                    toast.success(t('Copied'))
                  }}
                >
                  {t('Copy')}
                </Button>
              )}
            </div>
          )}
          <span>
            {t('Status')}: {redemptionStatusLabel(item.status, t)}
          </span>
          <span>
            {t('Quota')}: {item.quota}
          </span>
          {invalidatable && (
            <Button
              size='sm'
              variant='destructive'
              disabled={mutation.isPending}
              onClick={() => mutation.mutate(item.id)}
            >
              {t('Invalidate')}
            </Button>
          )}
        </div>
      )
    })
  }

  return (
    <div className='space-y-4'>
      <PrepaidOrdersCard />
      <Card>
        <CardHeader>
          <CardTitle>{t('Tenant Redemptions')}</CardTitle>
        </CardHeader>
        <CardContent className='space-y-2'>{body}</CardContent>
      </Card>
    </div>
  )
}

function ReportsSection() {
  const { t } = useTranslation()
  const reportsQuery = useQuery({
    queryKey: ['tenant', 'reports'],
    queryFn: getTenantReports,
  })
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Tenant Reports')}</CardTitle>
      </CardHeader>
      <CardContent className='grid gap-3 sm:grid-cols-3'>
        {reportsQuery.isLoading ? (
          <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
        ) : (
          <>
            <div className='rounded-md border p-3'>
              <div className='text-muted-foreground text-xs'>{t('Users')}</div>
              <div className='text-lg font-medium'>
                {reportsQuery.data?.user_count ?? 0}
              </div>
            </div>
            <div className='rounded-md border p-3'>
              <div className='text-muted-foreground text-xs'>
                {t('Balance')}
              </div>
              <div className='text-lg font-medium'>
                {reportsQuery.data?.quota_sum ?? 0}
              </div>
            </div>
            <div className='rounded-md border p-3'>
              <div className='text-muted-foreground text-xs'>
                {t('Used')}
              </div>
              <div className='text-lg font-medium'>
                {reportsQuery.data?.used_quota_sum ?? 0}
              </div>
            </div>
          </>
        )}
      </CardContent>
    </Card>
  )
}

function ModelsSection() {
  return <TenantModelCatalog />
}

function ChannelsSection() {
  return <TenantChannelConsole />
}

const SECTION_TITLES: Record<TenantConsoleSection, string> = {
  brand: 'Brand',
  settings: 'Tenant Settings',
  users: 'Tenant Users',
  redemptions: 'Tenant Redemptions',
  reports: 'Tenant Reports',
  models: 'Tenant Models',
  channels: 'Tenant Channels',
}

export function TenantConsole(props: { section: TenantConsoleSection }) {
  const { t } = useTranslation()
  let content
  switch (props.section) {
    case 'brand':
      content = <BrandSection />
      break
    case 'settings':
      content = <TenantSettingsSection />
      break
    case 'users':
      content = <UsersSection />
      break
    case 'redemptions':
      content = <RedemptionsSection />
      break
    case 'reports':
      content = <ReportsSection />
      break
    case 'models':
      content = <ModelsSection />
      break
    case 'channels':
      content = <ChannelsSection />
      break
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t(SECTION_TITLES[props.section])}
      </SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='mx-auto w-full max-w-5xl'>{content}</div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
