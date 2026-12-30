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
import { useState } from 'react'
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
import type { TenantConsoleSection } from '@/lib/menu-capabilities'
import { handleServerError } from '@/lib/handle-server-error'
import { STATUS_QUERY_KEY } from '@/lib/status-query'

import { tenantSettingLabel } from './labels'

import {
  getTenantBrand,
  getTenantChannels,
  getTenantModels,
  getTenantRedemptions,
  getTenantReports,
  getTenantSettings,
  getTenantUsers,
  invalidateTenantRedemption,
  updateTenantBrand,
  updateTenantSettings,
} from './api'
import type { TenantSettingDefinition, TenantSettingValues } from './types'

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
    body = redemptionsQuery.data?.items.map((item) => (
      <div
        key={item.id}
        className='flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-sm'
      >
        <span className='font-medium'>{item.name}</span>
        <span>
          {t('Status')}: {item.status}
        </span>
        <span>
          {t('Quota')}: {item.quota}
        </span>
        <Button
          size='sm'
          variant='destructive'
          disabled={mutation.isPending}
          onClick={() => mutation.mutate(item.id)}
        >
          {t('Invalidate')}
        </Button>
      </div>
    ))
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Tenant Redemptions')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-2'>{body}</CardContent>
    </Card>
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
  const { t } = useTranslation()
  const modelsQuery = useQuery({
    queryKey: ['tenant', 'models'],
    queryFn: getTenantModels,
  })
  let body
  if (modelsQuery.isLoading) {
    body = <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
  } else if ((modelsQuery.data?.length ?? 0) === 0) {
    body = <p className='text-muted-foreground text-sm'>{t('No models')}</p>
  } else {
    body = (
      <div className='flex flex-wrap gap-2'>
        {modelsQuery.data?.map((model) => {
          const name = String(model.model_name ?? model.model ?? '')
          return (
            <Badge key={name} variant='outline'>
              {name}
            </Badge>
          )
        })}
      </div>
    )
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Tenant Models')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-2'>{body}</CardContent>
    </Card>
  )
}

function ChannelsSection() {
  const { t } = useTranslation()
  const channelsQuery = useQuery({
    queryKey: ['tenant', 'channels'],
    queryFn: getTenantChannels,
    retry: false,
  })
  let body
  if (channelsQuery.isLoading) {
    body = <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
  } else if (channelsQuery.isError) {
    body = (
      <p className='text-destructive text-sm'>
        {t('Tenant channels are only available for compute centers.')}
      </p>
    )
  } else if ((channelsQuery.data?.length ?? 0) === 0) {
    body = <p className='text-muted-foreground text-sm'>{t('No channels')}</p>
  } else {
    body = (
      <div className='flex flex-wrap gap-2'>
        {channelsQuery.data?.map((channel) => (
          <Badge key={JSON.stringify(channel)} variant='outline'>
            {String(channel.name ?? channel.id ?? '')}
          </Badge>
        ))}
      </div>
    )
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Tenant Channels')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-2'>{body}</CardContent>
    </Card>
  )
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
