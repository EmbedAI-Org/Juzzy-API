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
import { useQuery } from '@tanstack/react-query'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Combobox } from '@/components/ui/combobox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { getModels } from '@/features/models/api'
import { CompactDateTimeRangePicker } from '@/features/usage-logs/components/compact-date-time-range-picker'
import { formatMicroMinorAmount } from '@/lib/currency'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import {
  downloadAdminRevenueReport,
  downloadTenantRevenueReport,
  getAdminRevenueReport,
  getTenantModels,
  getTenantRevenueReport,
} from './api'
import type {
  RevenueEventReportRow,
  RevenueProviderEntryReportRow,
  RevenueReportQuery,
  RevenueReportView,
  RevenueShareReportRow,
} from './types'

const PAGE_SIZE = 20

const VIEW_OPTIONS: { value: RevenueReportView; label: string }[] = [
  { value: 'events', label: 'Events' },
  { value: 'shares', label: 'Shares' },
  { value: 'provider_entries', label: 'Provider Entries' },
]

const EVENT_TYPE_OPTIONS: { value: string; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'final', label: 'Final' },
  { value: 'adjustment', label: 'Adjustment' },
  { value: 'refund', label: 'Refund' },
]

function eventTypeLabel(t: (key: string) => string, eventType: string): string {
  switch (eventType) {
    case 'final':
      return t('Final')
    case 'adjustment':
      return t('Adjustment')
    case 'refund':
      return t('Refund')
    default:
      return eventType
  }
}

function entryTypeLabel(t: (key: string) => string, entryType: string): string {
  switch (entryType) {
    case 'debt_recovery':
      return t('Debt Recovery')
    case 'compensation_cost':
      return t('Compensation Cost')
    default:
      return entryType
  }
}

const ENTRY_TYPE_OPTIONS: { value: string; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'debt_recovery', label: 'Debt Recovery' },
  { value: 'compensation_cost', label: 'Compensation Cost' },
]

interface FilterDraft {
  startTime?: Date
  endTime?: Date
  modelName: string
  operationId: string
  eventType: string
  entryType: string
  customerTenantId: string
  providerTenantId: string
  beneficiaryId: string
}

function emptyDraft(): FilterDraft {
  return {
    modelName: '',
    operationId: '',
    eventType: 'all',
    entryType: 'all',
    customerTenantId: '',
    providerTenantId: '',
    beneficiaryId: '',
  }
}

function positiveInt(value: string): number | undefined {
  const trimmed = value.trim()
  if (!/^\d+$/.test(trimmed)) return undefined
  const parsed = Number(trimmed)
  return Number.isSafeInteger(parsed) && parsed > 0 ? parsed : undefined
}

function buildReportFilter(
  view: RevenueReportView,
  draft: FilterDraft,
  mode: 'tenant' | 'root'
): RevenueReportQuery {
  const filter: RevenueReportQuery = { view }
  if (draft.startTime) {
    filter.start_timestamp = Math.floor(draft.startTime.getTime() / 1000)
  }
  if (draft.endTime) {
    filter.end_timestamp = Math.floor(draft.endTime.getTime() / 1000)
  }
  const modelName = draft.modelName.trim()
  if (modelName) filter.model_name = modelName
  const operationId = draft.operationId.trim()
  if (operationId) filter.operation_id = operationId
  if (view === 'events' && draft.eventType !== 'all') {
    filter.event_type = draft.eventType
  }
  if (view === 'provider_entries' && draft.entryType !== 'all') {
    filter.entry_type = draft.entryType
  }
  if (mode === 'root') {
    const customer = positiveInt(draft.customerTenantId)
    if (customer !== undefined) filter.customer_tenant_id = customer
    const provider = positiveInt(draft.providerTenantId)
    if (provider !== undefined) filter.provider_tenant_id = provider
    const beneficiary = positiveInt(draft.beneficiaryId)
    if (beneficiary !== undefined) filter.beneficiary_id = beneficiary
  }
  return filter
}

function beneficiaryLabel(row: {
  beneficiary_type: string
  beneficiary_code: string
  beneficiary_tenant_id?: number | null
}): string {
  const parts = [row.beneficiary_type, row.beneficiary_code].filter(Boolean)
  if (
    row.beneficiary_tenant_id !== undefined &&
    row.beneficiary_tenant_id !== null
  ) {
    parts.push(`#${row.beneficiary_tenant_id}`)
  }
  return parts.length > 0 ? parts.join(' · ') : '—'
}

function userLabel(row: { username?: string; user_id?: number }): string {
  const username = (row.username ?? '').trim()
  if (username) return username
  const userId = Number(row.user_id ?? 0)
  if (userId > 0) return `#${userId}`
  return '—'
}

function operationTimeLabel(timestamp?: number): string {
  if (!timestamp || timestamp <= 0) return '—'
  return formatTimestampToDate(timestamp)
}

function SummaryCard(props: { label: string; value: string }) {
  return (
    <div className='rounded-md border p-3'>
      <div className='text-muted-foreground text-xs'>{props.label}</div>
      <div className='truncate text-sm font-medium' title={props.value}>
        {props.value}
      </div>
    </div>
  )
}

function EventsTable(props: { rows: RevenueEventReportRow[] }) {
  const { t } = useTranslation()
  return (
    <table className='w-full text-left text-xs'>
      <thead className='text-muted-foreground'>
        <tr>
          <th className='py-2 pr-3 font-medium'>{t('Operation ID')}</th>
          <th className='py-2 pr-3 font-medium'>{t('User')}</th>
          <th className='py-2 pr-3 font-medium'>{t('Time')}</th>
          <th className='py-2 pr-3 font-medium'>{t('Type')}</th>
          <th className='py-2 pr-3 font-medium'>{t('Model')}</th>
          <th className='py-2 pr-3 font-medium'>{t('Usage Period')}</th>
          <th className='py-2 pr-3 text-right font-medium'>
            {t('Quota (quota)')}
          </th>
          <th className='py-2 pr-3 text-right font-medium'>
            {t('Consumption Fee (CNY)')}
          </th>
          <th className='py-2 text-right font-medium'>
            {t('Commissionable Fee (CNY)')}
          </th>
        </tr>
      </thead>
      <tbody>
        {props.rows.map((row) => (
          <tr key={row.id} className='border-t'>
            <td className='py-2 pr-3 font-mono'>{row.operation_id}</td>
            <td className='py-2 pr-3'>{userLabel(row)}</td>
            <td className='py-2 pr-3 whitespace-nowrap tabular-nums'>
              {operationTimeLabel(row.operation_created_at)}
            </td>
            <td className='py-2 pr-3'>
              <Badge variant='outline'>
                {eventTypeLabel(t, row.event_type)}
              </Badge>
            </td>
            <td className='py-2 pr-3'>{row.model_name || '—'}</td>
            <td className='py-2 pr-3'>{row.usage_period || '—'}</td>
            <td className='py-2 pr-3 text-right'>
              {row.amount.toLocaleString()}
            </td>
            <td className='py-2 pr-3 text-right font-mono'>
              {formatMicroMinorAmount(row.consumption_micro_minor)}
            </td>
            <td className='py-2 text-right font-mono'>
              {formatMicroMinorAmount(row.commissionable_micro_minor)}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

function SharesTable(props: { rows: RevenueShareReportRow[] }) {
  const { t } = useTranslation()
  return (
    <table className='w-full text-left text-xs'>
      <thead className='text-muted-foreground'>
        <tr>
          <th className='py-2 pr-3 font-medium'>{t('Operation ID')}</th>
          <th className='py-2 pr-3 font-medium'>{t('User')}</th>
          <th className='py-2 pr-3 font-medium'>{t('Time')}</th>
          <th className='py-2 pr-3 font-medium'>{t('Type')}</th>
          <th className='py-2 pr-3 font-medium'>{t('Beneficiary')}</th>
          <th className='py-2 pr-3 text-right font-medium'>{t('Ratio')}</th>
          <th className='py-2 pr-3 text-right font-medium'>
            {t('Payable Fee (CNY)')}
          </th>
          <th className='py-2 pr-3 font-medium'>{t('Usage Period')}</th>
          <th className='py-2 font-medium'>{t('Settlement Period')}</th>
        </tr>
      </thead>
      <tbody>
        {props.rows.map((row) => (
          <tr key={row.id} className='border-t'>
            <td className='py-2 pr-3 font-mono'>{row.operation_id}</td>
            <td className='py-2 pr-3'>{userLabel(row)}</td>
            <td className='py-2 pr-3 whitespace-nowrap tabular-nums'>
              {operationTimeLabel(row.operation_created_at)}
            </td>
            <td className='py-2 pr-3'>
              <Badge variant='outline'>
                {eventTypeLabel(t, row.event_type)}
              </Badge>
            </td>
            <td className='py-2 pr-3'>{beneficiaryLabel(row)}</td>
            <td className='py-2 pr-3 text-right'>{row.ratio_bps} bps</td>
            <td className='py-2 pr-3 text-right font-mono'>
              {formatMicroMinorAmount(row.payable_micro_minor)}
            </td>
            <td className='py-2 pr-3'>{row.usage_period || '—'}</td>
            <td className='py-2'>{row.settlement_period ?? '—'}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

function ProviderEntriesTable(props: {
  rows: RevenueProviderEntryReportRow[]
}) {
  const { t } = useTranslation()
  return (
    <table className='w-full text-left text-xs'>
      <thead className='text-muted-foreground'>
        <tr>
          <th className='py-2 pr-3 font-medium'>{t('Operation ID')}</th>
          <th className='py-2 pr-3 font-medium'>{t('User')}</th>
          <th className='py-2 pr-3 font-medium'>{t('Time')}</th>
          <th className='py-2 pr-3 font-medium'>{t('Type')}</th>
          <th className='py-2 pr-3 font-medium'>{t('Beneficiary')}</th>
          <th className='py-2 pr-3 text-right font-medium'>{t('Ratio')}</th>
          <th className='py-2 pr-3 text-right font-medium'>
            {t('Fee (CNY)')}
          </th>
          <th className='py-2 pr-3 font-medium'>{t('Usage Period')}</th>
          <th className='py-2 font-medium'>{t('Settlement Period')}</th>
        </tr>
      </thead>
      <tbody>
        {props.rows.map((row) => (
          <tr key={row.id} className='border-t'>
            <td className='py-2 pr-3 font-mono'>{row.operation_id}</td>
            <td className='py-2 pr-3'>{userLabel(row)}</td>
            <td className='py-2 pr-3 whitespace-nowrap tabular-nums'>
              {operationTimeLabel(row.operation_created_at)}
            </td>
            <td className='py-2 pr-3'>
              <Badge variant='outline'>
                {entryTypeLabel(t, row.entry_type)}
              </Badge>
            </td>
            <td className='py-2 pr-3'>{beneficiaryLabel(row)}</td>
            <td className='py-2 pr-3 text-right'>{row.ratio_bps} bps</td>
            <td className='py-2 pr-3 text-right font-mono'>
              {formatMicroMinorAmount(row.amount_micro_minor)}
            </td>
            <td className='py-2 pr-3'>{row.usage_period || '—'}</td>
            <td className='py-2'>{row.settlement_period ?? '—'}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

export function RevenueReportPanel(props: { mode: 'tenant' | 'root' }) {
  const { t } = useTranslation()
  const [view, setView] = useState<RevenueReportView>('events')
  const [draft, setDraft] = useState<FilterDraft>(emptyDraft)
  const [applied, setApplied] = useState<FilterDraft>(emptyDraft)
  const [page, setPage] = useState(1)
  const [exporting, setExporting] = useState(false)

  const queryParams = useMemo(() => {
    const filter = buildReportFilter(view, applied, props.mode)
    return { ...filter, page, page_size: PAGE_SIZE }
  }, [view, applied, page, props.mode])

  const reportQuery = useQuery({
    queryKey: ['revenue-report', props.mode, queryParams],
    queryFn: () =>
      props.mode === 'root'
        ? getAdminRevenueReport(queryParams)
        : getTenantRevenueReport(queryParams),
    retry: false,
  })

  const modelsQuery = useQuery({
    queryKey: ['revenue-report-models', props.mode],
    queryFn: async () => {
      if (props.mode === 'tenant') {
        const rows = (await getTenantModels()) ?? []
        return rows
          .map((row) => row.model_name)
          .filter((name): name is string => Boolean(name))
      }
      const response = await getModels({ p: 1, page_size: 200 })
      return (response?.data?.items ?? [])
        .map((item) => item.model_name)
        .filter((name): name is string => Boolean(name))
    },
    retry: false,
    staleTime: 60_000,
  })

  const modelOptions = useMemo(
    () => (modelsQuery.data ?? []).map((name) => ({ value: name, label: name })),
    [modelsQuery.data]
  )

  const result = reportQuery.data
  const summary = result?.summary

  const updateDraft = (key: keyof FilterDraft, value: string) => {
    setDraft((prev) => ({ ...prev, [key]: value }))
  }

  const applyFilters = () => {
    setApplied({ ...draft })
    setPage(1)
  }

  const resetFilters = () => {
    const next = emptyDraft()
    setDraft(next)
    setApplied(next)
    setPage(1)
  }

  const switchView = (next: RevenueReportView) => {
    setView(next)
    setPage(1)
  }

  const handleExport = async () => {
    setExporting(true)
    try {
      const filter = buildReportFilter(view, applied, props.mode)
      if (props.mode === 'root') {
        await downloadAdminRevenueReport(filter)
      } else {
        await downloadTenantRevenueReport(filter)
      }
    } catch (error) {
      handleServerError(error, t('Export failed'))
      toast.error(t('Export failed'))
    } finally {
      setExporting(false)
    }
  }

  let body
  if (reportQuery.isLoading) {
    body = <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
  } else if (reportQuery.isError) {
    body = (
      <p className='text-destructive text-sm'>
        {t('Failed to load revenue report')}
      </p>
    )
  } else if ((result?.items.length ?? 0) === 0) {
    body = (
      <p className='text-muted-foreground py-6 text-center text-sm'>
        {t('No data')}
      </p>
    )
  } else if (view === 'events') {
    body = (
      <EventsTable rows={(result?.items ?? []) as RevenueEventReportRow[]} />
    )
  } else if (view === 'shares') {
    body = (
      <SharesTable rows={(result?.items ?? []) as RevenueShareReportRow[]} />
    )
  } else {
    body = (
      <ProviderEntriesTable
        rows={(result?.items ?? []) as RevenueProviderEntryReportRow[]}
      />
    )
  }

  const totalPages = result
    ? Math.max(1, Math.ceil(result.total / PAGE_SIZE))
    : 1

  return (
    <Card>
      <CardHeader className='flex flex-row flex-wrap items-center justify-between gap-2'>
        <div>
          <CardTitle>{t('Revenue Reports')}</CardTitle>
          <p className='text-muted-foreground mt-1 text-xs'>
            {t(
              'Transaction-level revenue events, shares and provider entries. This version does not include batch payables, settlement confirmation or payouts.'
            )}
          </p>
        </div>
      </CardHeader>
      <CardContent className='space-y-4'>
        <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-4'>
          <div className='space-y-1'>
            <Label>{t('Report View')}</Label>
            <Select
              value={view}
              onValueChange={(value) => {
                if (value) switchView(value as RevenueReportView)
              }}
            >
              <SelectTrigger
                className='w-full'
                aria-label={t('Report View')}
              >
                <SelectValue>
                  {t(
                    VIEW_OPTIONS.find((option) => option.value === view)
                      ?.label ?? 'Events'
                  )}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                {VIEW_OPTIONS.map((option) => (
                  <SelectItem key={option.value} value={option.value}>
                    {t(option.label)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className='space-y-1'>
            <Label>{t('Operation Time')}</Label>
            <CompactDateTimeRangePicker
              start={draft.startTime}
              end={draft.endTime}
              onChange={({ start, end }) => {
                setDraft((prev) => ({
                  ...prev,
                  startTime: start,
                  endTime: end,
                }))
              }}
            />
          </div>
          <div className='space-y-1'>
            <Label htmlFor='revenue-model'>{t('Model')}</Label>
            <Combobox
              id='revenue-model'
              options={modelOptions}
              allowCustomValue
              value={draft.modelName}
              onValueChange={(value) => updateDraft('modelName', value ?? '')}
              placeholder={t('Model')}
              aria-label={t('Model')}
              emptyText={t('No data')}
              className='h-8 min-w-0 text-sm leading-5'
            />
          </div>
          <div className='space-y-1'>
            <Label htmlFor='revenue-operation'>{t('Operation ID')}</Label>
            <Input
              id='revenue-operation'
              value={draft.operationId}
              onChange={(event) =>
                updateDraft('operationId', event.target.value)
              }
            />
          </div>
          {view === 'events' && (
            <div className='space-y-1'>
              <Label>{t('Event Type')}</Label>
              <Select
                value={draft.eventType}
                onValueChange={(value) => {
                  if (value) updateDraft('eventType', value)
                }}
              >
                <SelectTrigger className='w-full'>
                  <SelectValue>
                    {t(
                      EVENT_TYPE_OPTIONS.find(
                        (option) => option.value === draft.eventType
                      )?.label ?? 'All'
                    )}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {EVENT_TYPE_OPTIONS.map((option) => (
                    <SelectItem key={option.value} value={option.value}>
                      {t(option.label)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          )}
          {view === 'provider_entries' && (
            <div className='space-y-1'>
              <Label>{t('Entry Type')}</Label>
              <Select
                value={draft.entryType}
                onValueChange={(value) => {
                  if (value) updateDraft('entryType', value)
                }}
              >
                <SelectTrigger className='w-full'>
                  <SelectValue>
                    {t(
                      ENTRY_TYPE_OPTIONS.find(
                        (option) => option.value === draft.entryType
                      )?.label ?? 'All'
                    )}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {ENTRY_TYPE_OPTIONS.map((option) => (
                    <SelectItem key={option.value} value={option.value}>
                      {t(option.label)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          )}
        </div>

        {props.mode === 'root' && (
          <div className='grid gap-3 sm:grid-cols-3'>
            <div className='space-y-1'>
              <Label htmlFor='revenue-customer-tenant'>
                {t('Customer Tenant')}
              </Label>
              <Input
                id='revenue-customer-tenant'
                inputMode='numeric'
                value={draft.customerTenantId}
                onChange={(event) =>
                  updateDraft('customerTenantId', event.target.value)
                }
              />
            </div>
            <div className='space-y-1'>
              <Label htmlFor='revenue-provider-tenant'>
                {t('Provider Tenant')}
              </Label>
              <Input
                id='revenue-provider-tenant'
                inputMode='numeric'
                value={draft.providerTenantId}
                onChange={(event) =>
                  updateDraft('providerTenantId', event.target.value)
                }
              />
            </div>
            <div className='space-y-1'>
              <Label htmlFor='revenue-beneficiary'>{t('Beneficiary ID')}</Label>
              <Input
                id='revenue-beneficiary'
                inputMode='numeric'
                value={draft.beneficiaryId}
                onChange={(event) =>
                  updateDraft('beneficiaryId', event.target.value)
                }
              />
            </div>
          </div>
        )}

        <div className='flex flex-wrap gap-2'>
          <Button size='sm' onClick={applyFilters}>
            {t('Search')}
          </Button>
          <Button size='sm' variant='outline' onClick={resetFilters}>
            {t('Reset')}
          </Button>
          <Button
            size='sm'
            variant='outline'
            onClick={() => void handleExport()}
            disabled={exporting}
          >
            {t('Export CSV')}
          </Button>
        </div>

        {summary && (
          <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-4'>
            <SummaryCard
              label={t('Events')}
              value={String(summary.event_count)}
            />
            <SummaryCard
              label={t('Quota (quota)')}
              value={summary.total_amount_quota.toLocaleString()}
            />
            <SummaryCard
              label={t('Consumption Fee (CNY)')}
              value={formatMicroMinorAmount(
                summary.total_consumption_micro_minor
              )}
            />
            <SummaryCard
              label={t('Commissionable Fee (CNY)')}
              value={formatMicroMinorAmount(
                summary.total_commissionable_micro_minor
              )}
            />
            <SummaryCard
              label={t('Payable Fee (CNY)')}
              value={formatMicroMinorAmount(
                summary.total_share_payable_micro_minor
              )}
            />
            <SummaryCard
              label={t('Debt Recovery')}
              value={formatMicroMinorAmount(summary.debt_recovery_micro_minor)}
            />
            <SummaryCard
              label={t('Compensation Cost')}
              value={formatMicroMinorAmount(
                summary.compensation_cost_micro_minor
              )}
            />
          </div>
        )}

        <div className='overflow-x-auto'>{body}</div>

        <p className='text-muted-foreground text-xs'>
          {t(
            'Settlement period is reserved and remains empty in this version. Refund events are ledger reversals only; no payment-channel refund is initiated.'
          )}
        </p>

        <div className='flex items-center justify-between gap-2'>
          <span className='text-muted-foreground text-xs'>
            {t('Total')}: {result?.total ?? 0} · {t('Page')} {page} /{' '}
            {totalPages}
          </span>
          <div className='flex gap-2'>
            <Button
              size='sm'
              variant='outline'
              disabled={page <= 1}
              onClick={() => setPage((prev) => Math.max(1, prev - 1))}
            >
              {t('Previous')}
            </Button>
            <Button
              size='sm'
              variant='outline'
              disabled={page >= totalPages}
              onClick={() => setPage((prev) => prev + 1)}
            >
              {t('Next')}
            </Button>
          </div>
        </div>
      </CardContent>
    </Card>
  )
}
