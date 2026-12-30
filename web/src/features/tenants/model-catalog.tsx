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
import { Switch } from '@/components/ui/switch'
import { handleServerError } from '@/lib/handle-server-error'

import {
  deleteAdminTenantModelSource,
  getAdminTenantModels,
  getTenantModels,
  updateAdminTenantModel,
  updateTenantModel,
  upsertAdminTenantModelSource,
} from './api'
import type {
  TenantModelRow,
  TenantModelSource,
  TenantModelStatus,
  TenantModelUpdatePayload,
} from './types'

const MODEL_STATUS_OPTIONS: TenantModelStatus[] = [
  'listed',
  'hidden',
  'delisted',
]

export function tenantModelStatusLabel(
  t: (key: string) => string,
  status: string
): string {
  switch (status) {
    case 'listed':
      return t('Listed')
    case 'hidden':
      return t('Hidden')
    case 'delisted':
      return t('Delisted')
    default:
      return status
  }
}

function ModelRowEditor(props: {
  row: TenantModelRow
  admin: boolean
  tenantId?: number
  readOnly: boolean
  onUpdated: () => Promise<void> | void
}) {
  const { t } = useTranslation()
  const { row, admin, tenantId, readOnly } = props
  const [status, setStatus] = useState<TenantModelStatus>(row.status)
  const [statusReason, setStatusReason] = useState(row.status_reason ?? '')
  const [displayText, setDisplayText] = useState(row.display_text ?? '')
  const [rootLocked, setRootLocked] = useState(Boolean(row.root_locked))
  const [providerId, setProviderId] = useState('')
  const [autoDispatch, setAutoDispatch] = useState(false)
  const [confirmRef, setConfirmRef] = useState('')

  const locked = Boolean(row.root_locked) && !admin
  const globallyDisabled = row.global_status === 0
  const editable = !readOnly && !locked

  const updateMutation = useMutation({
    mutationFn: (payload: TenantModelUpdatePayload) => {
      if (admin && tenantId) {
        return updateAdminTenantModel(tenantId, row.model_name, payload)
      }
      return updateTenantModel(row.model_name, payload)
    },
    onSuccess: async () => {
      toast.success(t('Saved'))
      await props.onUpdated()
    },
    onError: (error) => handleServerError(error, t('Save failed')),
  })

  const sourceMutation = useMutation({
    mutationFn: async (input: {
      action: 'upsert' | 'delete'
      providerTenantId: number
    }) => {
      if (!tenantId) return
      if (input.action === 'delete') {
        await deleteAdminTenantModelSource(
          tenantId,
          row.model_name,
          input.providerTenantId
        )
        return
      }
      await upsertAdminTenantModelSource(
        tenantId,
        row.model_name,
        input.providerTenantId,
        {
          status: 'active',
          platform_auto_dispatch: autoDispatch,
          accept_confirm_ref: confirmRef,
        }
      )
    },
    onSuccess: async () => {
      toast.success(t('Saved'))
      setProviderId('')
      setConfirmRef('')
      setAutoDispatch(false)
      await props.onUpdated()
    },
    onError: (error) => handleServerError(error, t('Save failed')),
  })

  const handleSave = () => {
    const payload: TenantModelUpdatePayload = {
      status,
      status_reason: statusReason,
      display_text: displayText,
      sort_order: row.sort_order ?? 0,
      source_policy: row.source_policy ?? '',
      version: row.version,
    }
    if (admin) {
      payload.root_locked = rootLocked
    }
    updateMutation.mutate(payload)
  }

  const handleAddSource = () => {
    const parsed = Number(providerId)
    if (!Number.isInteger(parsed) || parsed <= 0) return
    sourceMutation.mutate({ action: 'upsert', providerTenantId: parsed })
  }

  const sources: TenantModelSource[] = row.sources ?? []

  return (
    <div className='space-y-3 rounded-md border p-3'>
      <div className='flex flex-wrap items-start justify-between gap-2'>
        <div className='min-w-0'>
          <div className='flex flex-wrap items-center gap-2'>
            <span className='font-medium'>{row.model_name}</span>
            {row.root_locked ? (
              <Badge variant='destructive'>{t('Locked by root')}</Badge>
            ) : null}
            {globallyDisabled ? (
              <Badge variant='outline'>{t('Global model disabled')}</Badge>
            ) : null}
          </div>
          {row.description ? (
            <p className='text-muted-foreground mt-1 text-xs'>
              {row.description}
            </p>
          ) : null}
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          <Badge variant='outline'>
            {tenantModelStatusLabel(t, row.status)}
          </Badge>
          {row.access?.displayable ? (
            <Badge variant='secondary'>{t('Customer visible')}</Badge>
          ) : (
            <Badge variant='outline'>{t('Not customer visible')}</Badge>
          )}
          {row.access?.allowed ? (
            <Badge variant='secondary'>{t('Callable')}</Badge>
          ) : (
            <Badge variant='outline'>{t('Not callable')}</Badge>
          )}
        </div>
      </div>

      {row.access?.reason ? (
        <p className='text-muted-foreground text-xs'>
          {t('Access reason')}: {row.access.reason}
        </p>
      ) : null}

      <div className='grid gap-3 md:grid-cols-2'>
        <div className='space-y-1'>
          <Label>{t('Status')}</Label>
          <Select
            value={status}
            onValueChange={(value) => setStatus(value as TenantModelStatus)}
            disabled={!editable}
          >
            <SelectTrigger aria-label={t('Status')}>
              <SelectValue>
                {tenantModelStatusLabel(t, status)}
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              {MODEL_STATUS_OPTIONS.map((option) => (
                <SelectItem key={option} value={option}>
                  {tenantModelStatusLabel(t, option)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className='space-y-1'>
          <Label>{t('Status reason')}</Label>
          <Input
            value={statusReason}
            disabled={!editable}
            placeholder={t('Optional reason shown on management views')}
            onChange={(event) => setStatusReason(event.target.value)}
          />
        </div>
        <div className='space-y-1'>
          <Label>{t('Display text override')}</Label>
          <Input
            value={displayText}
            disabled={!editable}
            placeholder={t('Optional customer-facing description')}
            onChange={(event) => setDisplayText(event.target.value)}
          />
        </div>
        {admin ? (
          <div className='flex items-center gap-2 pt-5'>
            <Switch
              checked={rootLocked}
              onCheckedChange={setRootLocked}
              id={`root-locked-${row.model_name}`}
            />
            <Label htmlFor={`root-locked-${row.model_name}`}>
              {t('Locked by root')}
            </Label>
          </div>
        ) : null}
      </div>

      <div className='flex flex-wrap items-center gap-2'>
        <Button
          size='sm'
          onClick={handleSave}
          disabled={!editable || updateMutation.isPending}
        >
          {t('Save')}
        </Button>
        {locked ? (
          <span className='text-muted-foreground text-xs'>
            {t('This model is locked by root and cannot be changed here.')}
          </span>
        ) : null}
      </div>

      <div className='space-y-2 rounded-md border border-dashed p-2'>
        <div className='text-xs font-medium'>{t('Supply sources')}</div>
        {sources.length === 0 ? (
          <p className='text-muted-foreground text-xs'>
            {t('No authorized sources')}
          </p>
        ) : (
          <div className='flex flex-wrap gap-2'>
            {sources.map((source) => (
              <span
                key={`${source.provider_tenant_id}-${source.status}`}
                className='flex items-center gap-1 rounded-md border px-2 py-1 text-xs'
              >
                <span>
                  {t('Provider tenant')}: {source.provider_tenant_id}
                </span>
                <Badge variant='outline'>{source.status}</Badge>
                {source.platform_auto_dispatch ? (
                  <Badge variant='secondary'>{t('Auto dispatch')}</Badge>
                ) : null}
                {admin ? (
                  <Button
                    size='sm'
                    variant='ghost'
                    className='h-5 px-1 text-xs'
                    disabled={sourceMutation.isPending}
                    onClick={() =>
                      sourceMutation.mutate({
                        action: 'delete',
                        providerTenantId: source.provider_tenant_id,
                      })
                    }
                  >
                    {t('Remove')}
                  </Button>
                ) : null}
              </span>
            ))}
          </div>
        )}
        {admin && tenantId ? (
          <div className='flex flex-wrap items-end gap-2 pt-1'>
            <div className='space-y-1'>
              <Label className='text-xs'>{t('Provider tenant ID')}</Label>
              <Input
                className='h-8 w-32'
                value={providerId}
                inputMode='numeric'
                onChange={(event) => setProviderId(event.target.value)}
              />
            </div>
            <div className='space-y-1'>
              <Label className='text-xs'>{t('Confirmation reference')}</Label>
              <Input
                className='h-8 w-44'
                value={confirmRef}
                onChange={(event) => setConfirmRef(event.target.value)}
              />
            </div>
            <div className='flex items-center gap-2 pb-1'>
              <Switch
                checked={autoDispatch}
                onCheckedChange={setAutoDispatch}
                id={`auto-dispatch-${row.model_name}`}
              />
              <Label
                htmlFor={`auto-dispatch-${row.model_name}`}
                className='text-xs'
              >
                {t('Auto dispatch')}
              </Label>
            </div>
            <Button
              size='sm'
              variant='outline'
              onClick={handleAddSource}
              disabled={sourceMutation.isPending}
            >
              {t('Authorize source')}
            </Button>
          </div>
        ) : null}
      </div>
    </div>
  )
}

export function TenantModelCatalog(props: {
  admin?: boolean
  tenantId?: number
  readOnly?: boolean
  title?: string
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const admin = Boolean(props.admin)
  const [statusFilter, setStatusFilter] = useState<'all' | TenantModelStatus>(
    'all'
  )
  const [search, setSearch] = useState('')

  const queryKey = admin
    ? (['admin', 'tenant-models', props.tenantId] as const)
    : (['tenant', 'models'] as const)

  const modelsQuery = useQuery({
    queryKey,
    queryFn: () =>
      admin && props.tenantId
        ? getAdminTenantModels(props.tenantId)
        : getTenantModels(),
    enabled: !admin || Boolean(props.tenantId),
  })

  const items = (modelsQuery.data ?? []).filter((row) => {
    if (statusFilter !== 'all' && row.status !== statusFilter) return false
    const needle = search.trim().toLowerCase()
    if (!needle) return true
    return (
      row.model_name.toLowerCase().includes(needle) ||
      (row.description ?? '').toLowerCase().includes(needle)
    )
  })

  let body
  if (modelsQuery.isLoading) {
    body = <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
  } else if (modelsQuery.isError) {
    body = (
      <p className='text-destructive text-sm'>{t('Failed to load models')}</p>
    )
  } else if (items.length === 0) {
    body = <p className='text-muted-foreground text-sm'>{t('No models')}</p>
  } else {
    body = (
      <div className='space-y-3'>
        {items.map((row) => (
          <ModelRowEditor
            key={row.model_name}
            row={row}
            admin={admin}
            tenantId={props.tenantId}
            readOnly={Boolean(props.readOnly)}
            onUpdated={async () => {
              await queryClient.invalidateQueries({ queryKey })
            }}
          />
        ))}
      </div>
    )
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{props.title ?? t('Tenant Models')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-4'>
        <div className='flex flex-wrap items-center gap-2'>
          <Input
            className='h-8 w-56'
            value={search}
            placeholder={t('Search models')}
            onChange={(event) => setSearch(event.target.value)}
          />
          <Select
            value={statusFilter}
            onValueChange={(value) =>
              setStatusFilter(value as 'all' | TenantModelStatus)
            }
          >
            <SelectTrigger className='h-8 w-40' aria-label={t('Status')}>
              <SelectValue>
                {statusFilter === 'all'
                  ? t('All statuses')
                  : tenantModelStatusLabel(t, statusFilter)}
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              <SelectItem value='all'>{t('All statuses')}</SelectItem>
              {MODEL_STATUS_OPTIONS.map((option) => (
                <SelectItem key={option} value={option}>
                  {tenantModelStatusLabel(t, option)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        {body}
      </CardContent>
    </Card>
  )
}
