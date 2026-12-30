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

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { handleServerError } from '@/lib/handle-server-error'

import {
  createTenantChannel,
  getTenantChannels,
  updateTenantChannel,
  updateTenantChannelStatus,
  type TenantChannelPayload,
} from './api'
import type { TenantChannelRow } from './types'

const CHANNEL_STATUS_ENABLED = 1
const CHANNEL_STATUS_MANUALLY_DISABLED = 2

const CHANNEL_TYPE_OPTIONS: { value: number; label: string }[] = [
  { value: 1, label: 'OpenAI' },
  { value: 8, label: 'Custom' },
  { value: 14, label: 'Anthropic' },
  { value: 24, label: 'Gemini' },
  { value: 43, label: 'DeepSeek' },
  { value: 60, label: 'New API' },
]

interface ChannelFormState {
  id?: number
  name: string
  type: number
  base_url: string
  key: string
  models: string
  group: string
  priority: string
  remark: string
  status: number
}

function emptyForm(): ChannelFormState {
  return {
    name: '',
    type: 1,
    base_url: '',
    key: '',
    models: '',
    group: 'default',
    priority: '0',
    remark: '',
    status: CHANNEL_STATUS_MANUALLY_DISABLED,
  }
}

function formFromChannel(channel: TenantChannelRow): ChannelFormState {
  return {
    id: channel.id,
    name: channel.name,
    type: channel.type,
    base_url: channel.base_url ?? '',
    key: '',
    models: channel.models ?? '',
    group: channel.group ?? 'default',
    priority: String(channel.priority ?? 0),
    remark: channel.remark ?? '',
    status: channel.status,
  }
}

function channelStatusLabel(t: (key: string) => string, status: number) {
  switch (status) {
    case CHANNEL_STATUS_ENABLED:
      return t('Enabled')
    case CHANNEL_STATUS_MANUALLY_DISABLED:
      return t('Disabled')
    case 3:
      return t('Auto disabled')
    default:
      return String(status)
  }
}

export function TenantChannelConsole() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [form, setForm] = useState<ChannelFormState | null>(null)
  const queryKey = ['tenant', 'channels'] as const

  const channelsQuery = useQuery({
    queryKey,
    queryFn: getTenantChannels,
    retry: false,
  })

  const saveMutation = useMutation({
    mutationFn: async (input: ChannelFormState) => {
      const payload: TenantChannelPayload = {
        name: input.name,
        type: input.type,
        base_url: input.base_url,
        models: input.models,
        group: input.group,
        priority: Number(input.priority) || 0,
        remark: input.remark,
        status: input.status,
      }
      if (input.key.trim() !== '') {
        payload.key = input.key
      }
      if (input.id) {
        return updateTenantChannel(input.id, payload)
      }
      return createTenantChannel(payload)
    },
    onSuccess: async () => {
      toast.success(t('Saved'))
      setForm(null)
      await queryClient.invalidateQueries({ queryKey })
    },
    onError: (error) => handleServerError(error, t('Save failed')),
  })

  const statusMutation = useMutation({
    mutationFn: (input: { id: number; status: number }) =>
      updateTenantChannelStatus(input.id, input.status),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey })
    },
    onError: (error) => handleServerError(error, t('Operation failed')),
  })

  const updateForm = <K extends keyof ChannelFormState>(
    key: K,
    value: ChannelFormState[K]
  ) => {
    setForm((prev) => (prev ? { ...prev, [key]: value } : prev))
  }

  const channels = channelsQuery.data ?? []

  let body
  if (channelsQuery.isLoading) {
    body = <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
  } else if (channelsQuery.isError) {
    body = (
      <p className='text-destructive text-sm'>
        {t('Tenant channels are only available for compute centers.')}
      </p>
    )
  } else if (channels.length === 0) {
    body = <p className='text-muted-foreground text-sm'>{t('No channels')}</p>
  } else {
    body = (
      <div className='space-y-2'>
        {channels.map((channel) => {
          const enabled = channel.status === CHANNEL_STATUS_ENABLED
          return (
            <div
              key={channel.id}
              className='flex flex-wrap items-center justify-between gap-2 rounded-md border p-3 text-sm'
            >
              <div className='min-w-0 space-y-1'>
                <div className='flex flex-wrap items-center gap-2'>
                  <span className='font-medium'>{channel.name}</span>
                  <Badge variant='outline'>
                    {channelStatusLabel(t, channel.status)}
                  </Badge>
                  <span className='text-muted-foreground text-xs'>
                    {CHANNEL_TYPE_OPTIONS.find(
                      (option) => option.value === channel.type
                    )?.label ?? `#${channel.type}`}
                  </span>
                </div>
                <div className='text-muted-foreground truncate text-xs'>
                  {channel.models}
                </div>
                {channel.base_url ? (
                  <div className='text-muted-foreground truncate text-xs'>
                    {channel.base_url}
                  </div>
                ) : null}
              </div>
              <div className='flex flex-wrap items-center gap-2'>
                <Button
                  size='sm'
                  variant='outline'
                  onClick={() => setForm(formFromChannel(channel))}
                >
                  {t('Edit')}
                </Button>
                <Button
                  size='sm'
                  variant={enabled ? 'destructive' : 'default'}
                  disabled={statusMutation.isPending}
                  onClick={() =>
                    statusMutation.mutate({
                      id: channel.id,
                      status: enabled
                        ? CHANNEL_STATUS_MANUALLY_DISABLED
                        : CHANNEL_STATUS_ENABLED,
                    })
                  }
                >
                  {enabled ? t('Disable') : t('Enable')}
                </Button>
              </div>
            </div>
          )
        })}
      </div>
    )
  }

  return (
    <Card>
      <CardHeader className='flex flex-row items-center justify-between gap-2'>
        <CardTitle>{t('Tenant Channels')}</CardTitle>
        <Button
          size='sm'
          onClick={() => setForm(emptyForm())}
          disabled={Boolean(form)}
        >
          {t('Create Channel')}
        </Button>
      </CardHeader>
      <CardContent className='space-y-4'>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Only one channel can be enabled per compute center. Disable the current channel before enabling another.'
          )}
        </p>
        {form ? (
          <div className='space-y-3 rounded-md border p-3'>
            <div className='text-sm font-medium'>
              {form.id ? t('Edit Channel') : t('Create Channel')}
            </div>
            <div className='grid gap-3 md:grid-cols-2'>
              <div className='space-y-1'>
                <Label>{t('Name')}</Label>
                <Input
                  value={form.name}
                  onChange={(event) => updateForm('name', event.target.value)}
                />
              </div>
              <div className='space-y-1'>
                <Label>{t('Type')}</Label>
                <Select
                  value={String(form.type)}
                  onValueChange={(value) => updateForm('type', Number(value))}
                >
                  <SelectTrigger aria-label={t('Type')}>
                    <SelectValue>
                      {CHANNEL_TYPE_OPTIONS.find(
                        (option) => option.value === form.type
                      )?.label ?? `#${form.type}`}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    {CHANNEL_TYPE_OPTIONS.map((option) => (
                      <SelectItem
                        key={option.value}
                        value={String(option.value)}
                      >
                        {option.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className='space-y-1'>
                <Label>{t('Base URL')}</Label>
                <Input
                  value={form.base_url}
                  onChange={(event) =>
                    updateForm('base_url', event.target.value)
                  }
                />
              </div>
              <div className='space-y-1'>
                <Label>{t('Key')}</Label>
                <Input
                  value={form.key}
                  placeholder={form.id ? t('Leave blank to keep current key') : ''}
                  onChange={(event) => updateForm('key', event.target.value)}
                />
              </div>
              <div className='space-y-1 md:col-span-2'>
                <Label>{t('Models')}</Label>
                <Textarea
                  rows={2}
                  value={form.models}
                  placeholder='gpt-4o,claude-3-5-sonnet'
                  onChange={(event) => updateForm('models', event.target.value)}
                />
              </div>
              <div className='space-y-1'>
                <Label>{t('Group')}</Label>
                <Input
                  value={form.group}
                  onChange={(event) => updateForm('group', event.target.value)}
                />
              </div>
              <div className='space-y-1'>
                <Label>{t('Priority')}</Label>
                <Input
                  value={form.priority}
                  inputMode='numeric'
                  onChange={(event) =>
                    updateForm('priority', event.target.value)
                  }
                />
              </div>
              <div className='space-y-1'>
                <Label>{t('Status')}</Label>
                <Select
                  value={String(form.status)}
                  onValueChange={(value) =>
                    updateForm('status', Number(value))
                  }
                >
                  <SelectTrigger aria-label={t('Status')}>
                    <SelectValue>
                      {channelStatusLabel(t, form.status)}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value={String(CHANNEL_STATUS_ENABLED)}>
                      {t('Enabled')}
                    </SelectItem>
                    <SelectItem value={String(CHANNEL_STATUS_MANUALLY_DISABLED)}>
                      {t('Disabled')}
                    </SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <div className='space-y-1'>
                <Label>{t('Remark')}</Label>
                <Input
                  value={form.remark}
                  onChange={(event) => updateForm('remark', event.target.value)}
                />
              </div>
            </div>
            <div className='flex flex-wrap items-center gap-2'>
              <Button
                size='sm'
                onClick={() => saveMutation.mutate(form)}
                disabled={
                  saveMutation.isPending || form.name.trim() === ''
                }
              >
                {t('Save')}
              </Button>
              <Button
                size='sm'
                variant='outline'
                onClick={() => setForm(null)}
              >
                {t('Cancel')}
              </Button>
            </div>
          </div>
        ) : null}
        {body}
      </CardContent>
    </Card>
  )
}
