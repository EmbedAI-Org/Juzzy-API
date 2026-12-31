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
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  formatCnyUnitPrice,
  priceItemLabelKey,
} from '@/features/model-pricing/token-price'
import { markServerErrorHandled } from '@/lib/handle-server-error'
import { getServerMessage } from '@/lib/server-error-message'

import {
  listModelPricePolicies,
  replaceModelPricePolicies,
  type ModelPricePolicyStatus,
  type ModelTokenPricePolicy,
  type ReplaceModelPricePoliciesItem,
  type ReplaceModelPricePoliciesPayload,
} from './token-price-policy-api'

const REQUIRED_PRICE_ITEMS = [
  { value: 'p', labelKey: 'Prompt token (p)' },
  { value: 'c', labelKey: 'Completion token (c)' },
] as const

const OPTIONAL_PRICE_ITEMS = [
  { value: 'cr', labelKey: 'Cache read (cr)' },
  { value: 'cc', labelKey: 'Cache create (cc)' },
  { value: 'cc1h', labelKey: 'Cache create 1h (cc1h)' },
  { value: 'cc12h', labelKey: 'Cache create 12h (cc12h)' },
  { value: 'img', labelKey: 'Image input (img)' },
  { value: 'img_o', labelKey: 'Image output (img_o)' },
  { value: 'img_cr', labelKey: 'Image cache read (img_cr)' },
  { value: 'ai', labelKey: 'Audio input (ai)' },
  { value: 'ao', labelKey: 'Audio output (ao)' },
] as const

const ALL_STANDARD_ITEMS = [
  ...REQUIRED_PRICE_ITEMS,
  ...OPTIONAL_PRICE_ITEMS,
] as const

const STANDARD_ITEM_SET = new Set<string>(
  ALL_STANDARD_ITEMS.map((item) => item.value)
)

const QUERY_KEY = ['admin', 'model-price-policies'] as const

interface BoundDraft {
  min: string
  max: string
}

function emptyDrafts(): Record<string, BoundDraft> {
  const result: Record<string, BoundDraft> = {}
  for (const item of ALL_STANDARD_ITEMS) {
    result[item.value] = { min: '', max: '' }
  }
  return result
}

function extractErrorText(error: unknown, fallback: string): string {
  const responseData = (error as { response?: { data?: unknown } })?.response
    ?.data
  const fromResponse = getServerMessage(responseData)
  if (fromResponse) return fromResponse
  const direct = getServerMessage(error)
  if (direct) return direct
  if (error instanceof Error && error.message) return error.message
  return fallback
}

export function TokenPricePolicySettings() {
  const { t, i18n } = useTranslation()
  const language = i18n.resolvedLanguage || i18n.language
  const queryClient = useQueryClient()

  const [filterModel, setFilterModel] = useState('')
  const [appliedFilter, setAppliedFilter] = useState('')
  const [modelName, setModelName] = useState('')
  const [groupStatus, setGroupStatus] =
    useState<ModelPricePolicyStatus>('active')
  const [drafts, setDrafts] = useState<Record<string, BoundDraft>>(emptyDrafts)
  const [extraItems, setExtraItems] = useState<string[]>([])
  const [formError, setFormError] = useState('')

  const policiesQuery = useQuery({
    queryKey: [...QUERY_KEY, appliedFilter],
    queryFn: () => listModelPricePolicies(appliedFilter),
  })

  const refresh = () =>
    queryClient.invalidateQueries({ queryKey: [...QUERY_KEY] })

  const saveMutation = useMutation({
    mutationFn: (payload: ReplaceModelPricePoliciesPayload) =>
      replaceModelPricePolicies(payload),
    onSuccess: async () => {
      setFormError('')
      toast.success(t('Token price bounds saved'))
      await refresh()
    },
    onError: (error) => {
      const message = extractErrorText(
        error,
        t('Failed to save token price bounds')
      )
      setFormError(message)
      markServerErrorHandled(error)
    },
  })

  const updateDraft = (key: string, field: 'min' | 'max', value: string) => {
    setDrafts((prev) => ({
      ...prev,
      [key]: {
        min: prev[key]?.min ?? '',
        max: prev[key]?.max ?? '',
        [field]: value,
      },
    }))
  }

  const handleResetForm = () => {
    setFormError('')
    setModelName('')
    setGroupStatus('active')
    setDrafts(emptyDrafts())
    setExtraItems([])
  }

  const handleSave = () => {
    setFormError('')
    const trimmedModel = modelName.trim()
    if (!trimmedModel) {
      setFormError(t('Model name is required'))
      return
    }

    const items: ReplaceModelPricePoliciesItem[] = []

    for (const req of REQUIRED_PRICE_ITEMS) {
      const draft = drafts[req.value] ?? { min: '', max: '' }
      const min = draft.min.trim()
      const max = draft.max.trim()
      if (min === '' || max === '') {
        setFormError(
          t('Both minimum and maximum CNY prices are required for {{item}}', {
            item: t(req.labelKey),
          })
        )
        return
      }
      items.push({
        price_item: req.value,
        min_price: min,
        max_price: max,
        status: groupStatus,
      })
    }

    for (const opt of OPTIONAL_PRICE_ITEMS) {
      const draft = drafts[opt.value] ?? { min: '', max: '' }
      const min = draft.min.trim()
      const max = draft.max.trim()
      if ((min === '') !== (max === '')) {
        setFormError(
          t(
            'Optional item {{item}} must have both minimum and maximum prices, or leave both blank',
            { item: t(opt.labelKey) }
          )
        )
        return
      }
      items.push({
        price_item: opt.value,
        min_price: min,
        max_price: max,
        status: groupStatus,
      })
    }

    for (const customKey of extraItems) {
      const draft = drafts[customKey] ?? { min: '', max: '' }
      const min = draft.min.trim()
      const max = draft.max.trim()
      if ((min === '') !== (max === '')) {
        setFormError(
          t(
            'Optional item {{item}} must have both minimum and maximum prices, or leave both blank',
            { item: customKey }
          )
        )
        return
      }
      items.push({
        price_item: customKey,
        min_price: min,
        max_price: max,
        status: groupStatus,
      })
    }

    saveMutation.mutate({
      model_name: trimmedModel,
      items,
    })
  }

  const rawItems = policiesQuery.data?.items
  const policyVersion = policiesQuery.data?.token_price_policy_version ?? ''
  const isPolicyListReady = !policiesQuery.isLoading && !policiesQuery.isError

  const groupedByModel = useMemo(() => {
    const map = new Map<string, ModelTokenPricePolicy[]>()
    for (const row of rawItems ?? []) {
      const list = map.get(row.model_name) ?? []
      list.push(row)
      map.set(row.model_name, list)
    }
    return [...map.entries()].map(([name, rows]) => ({
      modelName: name,
      rows,
    }))
  }, [rawItems])

  const handleEditModel = (name: string, rows: ModelTokenPricePolicy[]) => {
    setFormError('')
    setModelName(name)
    const next = emptyDrafts()
    const extras: string[] = []
    let detectedStatus: ModelPricePolicyStatus = 'active'
    for (const row of rows) {
      next[row.price_item] = {
        min: row.min_price,
        max: row.max_price,
      }
      if (!STANDARD_ITEM_SET.has(row.price_item)) {
        extras.push(row.price_item)
      }
      if (row.price_item === 'p' || row.price_item === 'c') {
        detectedStatus = row.status
      }
    }
    setGroupStatus(detectedStatus)
    setExtraItems(extras)
    setDrafts(next)
  }

  return (
    <div className='space-y-6'>
      <div className='space-y-1'>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Configure CNY per million tokens minimum and maximum price bounds per model in one save (up to 6 decimal places, 0 <= min <= max).'
          )}
        </p>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Prompt (p) and Completion (c) are required. Optional items left blank are not configured (existing bounds for cleared optional items are removed on save).'
          )}
        </p>
      </div>

      {/* Unified Model-Level Form */}
      <div className='space-y-4 rounded-lg border p-4'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <div className='text-sm font-medium'>
            {t('Configure model token price bounds')}
          </div>
          <Button
            type='button'
            size='sm'
            variant='ghost'
            onClick={handleResetForm}
            disabled={saveMutation.isPending}
          >
            {t('Reset')}
          </Button>
        </div>

        <div className='flex flex-wrap items-end gap-4'>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='policy-model-name' className='text-xs leading-4'>
              {t('Model name')}
            </Label>
            <Input
              id='policy-model-name'
              className='h-8 w-64'
              placeholder='gpt-4o'
              value={modelName}
              onChange={(event) => setModelName(event.target.value)}
            />
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='policy-group-status' className='text-xs leading-4'>
              {t('Status')}
            </Label>
            <Select
              value={groupStatus}
              onValueChange={(value) => {
                if (value === 'active' || value === 'disabled') {
                  setGroupStatus(value)
                }
              }}
            >
              <SelectTrigger
                id='policy-group-status'
                aria-label={t('Status')}
                className='h-8 w-36'
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value='active'>{t('Active')}</SelectItem>
                <SelectItem value='disabled'>{t('Disabled')}</SelectItem>
              </SelectContent>
            </Select>
          </div>
        </div>

        {/* Required items */}
        <div className='space-y-2'>
          <div className='flex items-center gap-2'>
            <span className='text-xs font-medium'>
              {t('Required price items')}
            </span>
            <Badge variant='default' className='text-[10px]'>
              {t('Required')}
            </Badge>
          </div>
          <div className='grid gap-3 sm:grid-cols-2'>
            {REQUIRED_PRICE_ITEMS.map((item) => {
              const draft = drafts[item.value] ?? { min: '', max: '' }
              return (
                <div
                  key={item.value}
                  className='space-y-2 rounded-md border p-3'
                >
                  <div className='text-xs font-medium'>
                    {t(item.labelKey)}
                  </div>
                  <div className='grid grid-cols-2 gap-2'>
                    <div className='flex flex-col gap-1'>
                      <Label
                        htmlFor={`policy-${item.value}-min`}
                        className='text-muted-foreground text-xs'
                      >
                        {t('Min (CNY / 1M)')}
                      </Label>
                      <Input
                        id={`policy-${item.value}-min`}
                        aria-label={`${t(item.labelKey)} ${t('Min (CNY / 1M)')}`}
                        className='h-8'
                        inputMode='decimal'
                        placeholder='0.00'
                        value={draft.min}
                        onChange={(event) =>
                          updateDraft(item.value, 'min', event.target.value)
                        }
                      />
                    </div>
                    <div className='flex flex-col gap-1'>
                      <Label
                        htmlFor={`policy-${item.value}-max`}
                        className='text-muted-foreground text-xs'
                      >
                        {t('Max (CNY / 1M)')}
                      </Label>
                      <Input
                        id={`policy-${item.value}-max`}
                        aria-label={`${t(item.labelKey)} ${t('Max (CNY / 1M)')}`}
                        className='h-8'
                        inputMode='decimal'
                        placeholder='100.00'
                        value={draft.max}
                        onChange={(event) =>
                          updateDraft(item.value, 'max', event.target.value)
                        }
                      />
                    </div>
                  </div>
                </div>
              )
            })}
          </div>
        </div>

        {/* Optional items */}
        <div className='space-y-2'>
          <div className='flex items-center gap-2'>
            <span className='text-xs font-medium'>
              {t('Optional price items')}
            </span>
            <Badge variant='secondary' className='text-[10px]'>
              {t('Optional')}
            </Badge>
            <span className='text-muted-foreground text-xs'>
              {t('Leave both blank if not configured')}
            </span>
          </div>
          <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-3'>
            {OPTIONAL_PRICE_ITEMS.map((item) => {
              const draft = drafts[item.value] ?? { min: '', max: '' }
              return (
                <div
                  key={item.value}
                  className='space-y-2 rounded-md border border-dashed p-3'
                >
                  <div className='text-xs font-medium'>
                    {t(item.labelKey)}
                  </div>
                  <div className='grid grid-cols-2 gap-2'>
                    <div className='flex flex-col gap-1'>
                      <Label
                        htmlFor={`policy-${item.value}-min`}
                        className='text-muted-foreground text-xs'
                      >
                        {t('Min (CNY / 1M)')}
                      </Label>
                      <Input
                        id={`policy-${item.value}-min`}
                        aria-label={`${t(item.labelKey)} ${t('Min (CNY / 1M)')}`}
                        className='h-8'
                        inputMode='decimal'
                        placeholder='—'
                        value={draft.min}
                        onChange={(event) =>
                          updateDraft(item.value, 'min', event.target.value)
                        }
                      />
                    </div>
                    <div className='flex flex-col gap-1'>
                      <Label
                        htmlFor={`policy-${item.value}-max`}
                        className='text-muted-foreground text-xs'
                      >
                        {t('Max (CNY / 1M)')}
                      </Label>
                      <Input
                        id={`policy-${item.value}-max`}
                        aria-label={`${t(item.labelKey)} ${t('Max (CNY / 1M)')}`}
                        className='h-8'
                        inputMode='decimal'
                        placeholder='—'
                        value={draft.max}
                        onChange={(event) =>
                          updateDraft(item.value, 'max', event.target.value)
                        }
                      />
                    </div>
                  </div>
                </div>
              )
            })}
            {extraItems.map((customKey) => {
              const draft = drafts[customKey] ?? { min: '', max: '' }
              return (
                <div
                  key={customKey}
                  className='space-y-2 rounded-md border border-dashed p-3'
                >
                  <div className='font-mono text-xs font-medium'>
                    {customKey}
                  </div>
                  <div className='grid grid-cols-2 gap-2'>
                    <div className='flex flex-col gap-1'>
                      <Label
                        htmlFor={`policy-${customKey}-min`}
                        className='text-muted-foreground text-xs'
                      >
                        {t('Min (CNY / 1M)')}
                      </Label>
                      <Input
                        id={`policy-${customKey}-min`}
                        aria-label={`${customKey} ${t('Min (CNY / 1M)')}`}
                        className='h-8'
                        inputMode='decimal'
                        placeholder='—'
                        value={draft.min}
                        onChange={(event) =>
                          updateDraft(customKey, 'min', event.target.value)
                        }
                      />
                    </div>
                    <div className='flex flex-col gap-1'>
                      <Label
                        htmlFor={`policy-${customKey}-max`}
                        className='text-muted-foreground text-xs'
                      >
                        {t('Max (CNY / 1M)')}
                      </Label>
                      <Input
                        id={`policy-${customKey}-max`}
                        aria-label={`${customKey} ${t('Max (CNY / 1M)')}`}
                        className='h-8'
                        inputMode='decimal'
                        placeholder='—'
                        value={draft.max}
                        onChange={(event) =>
                          updateDraft(customKey, 'max', event.target.value)
                        }
                      />
                    </div>
                  </div>
                </div>
              )
            })}
          </div>
        </div>

        <div className='flex items-center gap-2'>
          <Button
            type='button'
            size='sm'
            className='h-8'
            onClick={handleSave}
            disabled={saveMutation.isPending}
          >
            {saveMutation.isPending ? t('Saving...') : t('Save model bounds')}
          </Button>
        </div>

        {formError && (
          <Alert variant='destructive'>
            <AlertDescription>{formError}</AlertDescription>
          </Alert>
        )}
      </div>

      {/* Filter & Version Bar */}
      <div className='flex flex-wrap items-end justify-between gap-3'>
        <div className='flex items-end gap-2'>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='policy-filter-model' className='text-xs leading-4'>
              {t('Filter by model')}
            </Label>
            <Input
              id='policy-filter-model'
              className='h-8 w-56'
              placeholder={t('Filter by model name')}
              value={filterModel}
              onChange={(event) => setFilterModel(event.target.value)}
            />
          </div>
          <Button
            type='button'
            size='sm'
            variant='outline'
            className='h-8'
            onClick={() => setAppliedFilter(filterModel.trim())}
          >
            {t('Search')}
          </Button>
          {appliedFilter && (
            <Button
              type='button'
              size='sm'
              variant='ghost'
              className='h-8'
              onClick={() => {
                setFilterModel('')
                setAppliedFilter('')
              }}
            >
              {t('Reset')}
            </Button>
          )}
        </div>

        {policyVersion && (
          <span className='text-muted-foreground font-mono text-xs'>
            {t('Policy version')}: {policyVersion.slice(0, 12)}
          </span>
        )}
      </div>

      {/* Policies List Grouped by Model */}
      {policiesQuery.isLoading ? (
        <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
      ) : null}

      {policiesQuery.isError ? (
        <Alert variant='destructive'>
          <AlertDescription>
            {extractErrorText(
              policiesQuery.error,
              t('Failed to load token price bounds')
            )}
          </AlertDescription>
        </Alert>
      ) : null}

      {isPolicyListReady && groupedByModel.length === 0 ? (
        <p className='text-muted-foreground rounded-md border py-6 text-center text-sm'>
          {t('No token price bounds configured')}
        </p>
      ) : null}

      {isPolicyListReady && groupedByModel.length > 0 ? (
        <div className='space-y-3'>
          {groupedByModel.map((group) => (
            <div key={group.modelName} className='rounded-md border'>
              <div className='bg-muted/40 flex items-center justify-between border-b px-3 py-2'>
                <span className='font-mono text-sm font-medium'>
                  {group.modelName}
                </span>
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  className='h-7 text-xs'
                  onClick={() => handleEditModel(group.modelName, group.rows)}
                >
                  {t('Edit')}
                </Button>
              </div>
              <div className='overflow-x-auto'>
                <table className='w-full text-sm'>
                  <thead className='text-muted-foreground border-b text-xs'>
                    <tr>
                      <th className='px-3 py-1.5 text-left font-medium'>
                        {t('Price item')}
                      </th>
                      <th className='px-3 py-1.5 text-right font-medium'>
                        {t('Min (CNY / 1M)')}
                      </th>
                      <th className='px-3 py-1.5 text-right font-medium'>
                        {t('Max (CNY / 1M)')}
                      </th>
                      <th className='px-3 py-1.5 text-left font-medium'>
                        {t('Status')}
                      </th>
                    </tr>
                  </thead>
                  <tbody className='divide-y'>
                    {group.rows.map((row) => (
                      <tr key={`${row.model_name}:${row.price_item}`}>
                        <td className='px-3 py-1.5'>
                          {t(priceItemLabelKey(row.price_item))}
                        </td>
                        <td className='px-3 py-1.5 text-right font-mono'>
                          {formatCnyUnitPrice(row.min_price, language)}
                        </td>
                        <td className='px-3 py-1.5 text-right font-mono'>
                          {formatCnyUnitPrice(row.max_price, language)}
                        </td>
                        <td className='px-3 py-1.5'>
                          <Badge
                            variant={
                              row.status === 'active' ? 'default' : 'secondary'
                            }
                          >
                            {row.status === 'active'
                              ? t('Active')
                              : t('Disabled')}
                          </Badge>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          ))}
        </div>
      ) : null}
    </div>
  )
}
