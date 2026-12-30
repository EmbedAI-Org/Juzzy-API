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
import { formatCnyUnitPrice } from '@/features/model-pricing/token-price'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerMessage } from '@/lib/server-error-message'

import {
  deleteModelPricePolicy,
  listModelPricePolicies,
  upsertModelPricePolicy,
  type ModelPricePolicyStatus,
  type ModelTokenPricePolicy,
  type UpsertModelPricePolicyPayload,
} from './token-price-policy-api'

const STANDARD_PRICE_ITEMS = [
  { value: 'p', labelKey: 'Prompt token (p)' },
  { value: 'c', labelKey: 'Completion token (c)' },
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

const QUERY_KEY = ['admin', 'model-price-policies'] as const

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
  const [priceItem, setPriceItem] = useState('p')
  const [minPrice, setMinPrice] = useState('')
  const [maxPrice, setMaxPrice] = useState('')
  const [status, setStatus] = useState<ModelPricePolicyStatus>('active')
  const [formError, setFormError] = useState('')

  const policiesQuery = useQuery({
    queryKey: [...QUERY_KEY, appliedFilter],
    queryFn: () => listModelPricePolicies(appliedFilter),
  })

  const refresh = () =>
    queryClient.invalidateQueries({ queryKey: [...QUERY_KEY] })

  const upsertMutation = useMutation({
    mutationFn: (payload: UpsertModelPricePolicyPayload) =>
      upsertModelPricePolicy(payload),
    onSuccess: async () => {
      setFormError('')
      toast.success(t('Token price bound saved'))
      await refresh()
    },
    onError: (error) => {
      const message = extractErrorText(
        error,
        t('Failed to save token price bound')
      )
      setFormError(message)
      handleServerError(error, t('Failed to save token price bound'))
    },
  })

  const deleteMutation = useMutation({
    mutationFn: (input: { modelName: string; priceItem: string }) =>
      deleteModelPricePolicy(input.modelName, input.priceItem),
    onSuccess: async () => {
      setFormError('')
      toast.success(t('Token price bound deleted'))
      await refresh()
    },
    onError: (error) => {
      const message = extractErrorText(
        error,
        t('Failed to delete token price bound')
      )
      setFormError(message)
      handleServerError(error, t('Failed to delete token price bound'))
    },
  })

  const handleSave = () => {
    setFormError('')
    const trimmedModel = modelName.trim()
    const trimmedItem = priceItem.trim()
    const trimmedMin = minPrice.trim()
    const trimmedMax = maxPrice.trim()
    if (!trimmedModel || !trimmedItem) {
      setFormError(t('Model name and price item are required'))
      return
    }
    if (trimmedMin === '' || trimmedMax === '') {
      setFormError(t('Both minimum and maximum CNY prices are required'))
      return
    }
    upsertMutation.mutate({
      model_name: trimmedModel,
      price_item: trimmedItem,
      min_price: trimmedMin,
      max_price: trimmedMax,
      status,
    })
  }

  const handleEdit = (row: ModelTokenPricePolicy) => {
    setFormError('')
    setModelName(row.model_name)
    setPriceItem(row.price_item)
    setMinPrice(row.min_price)
    setMaxPrice(row.max_price)
    setStatus(row.status)
  }

  const handleToggleStatus = (row: ModelTokenPricePolicy) => {
    setFormError('')
    upsertMutation.mutate({
      model_name: row.model_name,
      price_item: row.price_item,
      min_price: row.min_price,
      max_price: row.max_price,
      status: row.status === 'active' ? 'disabled' : 'active',
    })
  }

  const items = policiesQuery.data?.items ?? []
  const policyVersion = policiesQuery.data?.token_price_policy_version ?? ''
  const selectedStandardItem = STANDARD_PRICE_ITEMS.find(
    (item) => item.value === priceItem
  )
  const isPolicyListReady = !policiesQuery.isLoading && !policiesQuery.isError

  return (
    <div className='space-y-6'>
      <div className='space-y-1'>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Configure CNY per million tokens minimum and maximum price bounds for each model and price item (up to 6 decimal places, 0 <= min <= max).'
          )}
        </p>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Ratio-based models require active bounds for every reachable item (p, c, cr, cc, cc1h, cc12h, img, ai, ao) before tenant prices can be saved.'
          )}
        </p>
      </div>

      {/* Create / Update Form */}
      <div className='space-y-3 rounded-lg border p-4'>
        <div className='text-sm font-medium'>
          {t('Add or update token price bound')}
        </div>

        <div className='flex flex-wrap items-end gap-3'>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='policy-model-name' className='text-xs leading-4'>
              {t('Model name')}
            </Label>
            <Input
              id='policy-model-name'
              className='h-8 w-52'
              placeholder='gpt-4o'
              value={modelName}
              onChange={(event) => setModelName(event.target.value)}
            />
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='policy-price-item' className='text-xs leading-4'>
              {t('Price item')}
            </Label>
            <div className='flex items-center gap-1.5'>
              <Select
                value={
                  STANDARD_PRICE_ITEMS.some((item) => item.value === priceItem)
                    ? priceItem
                    : '__custom__'
                }
                onValueChange={(value) => {
                  if (value && value !== '__custom__') {
                    setPriceItem(value)
                  }
                }}
              >
                <SelectTrigger
                  className='h-8 w-44'
                  aria-label={t('Standard price item')}
                >
                  <SelectValue>
                    {selectedStandardItem
                      ? t(selectedStandardItem.labelKey)
                      : t('Custom item')}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {STANDARD_PRICE_ITEMS.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {t(item.labelKey)}
                    </SelectItem>
                  ))}
                  <SelectItem value='__custom__'>
                    {t('Custom item')}
                  </SelectItem>
                </SelectContent>
              </Select>
              <Input
                id='policy-price-item'
                className='h-8 w-36'
                placeholder='p / task_token:...'
                value={priceItem}
                onChange={(event) => setPriceItem(event.target.value)}
              />
            </div>
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='policy-min-price' className='text-xs leading-4'>
              {t('Min price (CNY / 1M tokens)')}
            </Label>
            <Input
              id='policy-min-price'
              className='h-8 w-36'
              inputMode='decimal'
              placeholder='0.000000'
              value={minPrice}
              onChange={(event) => setMinPrice(event.target.value)}
            />
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='policy-max-price' className='text-xs leading-4'>
              {t('Max price (CNY / 1M tokens)')}
            </Label>
            <Input
              id='policy-max-price'
              className='h-8 w-36'
              inputMode='decimal'
              placeholder='100.000000'
              value={maxPrice}
              onChange={(event) => setMaxPrice(event.target.value)}
            />
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label className='text-xs leading-4'>{t('Status')}</Label>
            <Select
              value={status}
              onValueChange={(value) => {
                if (value === 'active' || value === 'disabled') {
                  setStatus(value)
                }
              }}
            >
              <SelectTrigger className='h-8 w-28' aria-label={t('Status')}>
                <SelectValue>
                  {status === 'active' ? t('Active') : t('Disabled')}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value='active'>{t('Active')}</SelectItem>
                <SelectItem value='disabled'>{t('Disabled')}</SelectItem>
              </SelectContent>
            </Select>
          </div>

          <Button
            className='h-8'
            disabled={upsertMutation.isPending}
            onClick={handleSave}
          >
            {t('Save bound')}
          </Button>
        </div>

        {formError ? (
          <Alert variant='destructive'>
            <AlertDescription>{formError}</AlertDescription>
          </Alert>
        ) : null}
      </div>

      {/* Filter & Table */}
      <div className='space-y-3'>
        <div className='flex flex-wrap items-end justify-between gap-3'>
          <div className='flex flex-wrap items-end gap-2'>
            <div className='flex flex-col gap-1.5'>
              <Label
                htmlFor='policy-filter-model'
                className='text-xs leading-4'
              >
                {t('Filter by model')}
              </Label>
              <Input
                id='policy-filter-model'
                className='h-8 w-56'
                placeholder={t('All models')}
                value={filterModel}
                onChange={(event) => setFilterModel(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Enter') {
                    setAppliedFilter(filterModel.trim())
                  }
                }}
              />
            </div>
            <Button
              size='sm'
              variant='outline'
              className='h-8'
              onClick={() => setAppliedFilter(filterModel.trim())}
            >
              {t('Search')}
            </Button>
            {appliedFilter ? (
              <Button
                size='sm'
                variant='ghost'
                className='h-8'
                onClick={() => {
                  setFilterModel('')
                  setAppliedFilter('')
                }}
              >
                {t('Clear')}
              </Button>
            ) : null}
          </div>

          {policyVersion ? (
            <div className='text-muted-foreground font-mono text-xs'>
              {t('Policy version')}: {policyVersion.slice(0, 12)}
            </div>
          ) : null}
        </div>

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
        {isPolicyListReady && items.length === 0 ? (
          <p className='text-muted-foreground rounded-md border py-6 text-center text-sm'>
            {t('No token price bounds configured')}
          </p>
        ) : null}
        {isPolicyListReady && items.length > 0 ? (
          <div className='overflow-x-auto rounded-md border'>
            <table className='w-full text-sm'>
              <thead>
                <tr className='bg-muted/40 text-muted-foreground border-b text-left text-xs'>
                  <th className='px-3 py-2 font-medium'>{t('Model name')}</th>
                  <th className='px-3 py-2 font-medium'>{t('Price item')}</th>
                  <th className='px-3 py-2 text-right font-medium'>
                    {t('Min price (CNY / 1M tokens)')}
                  </th>
                  <th className='px-3 py-2 text-right font-medium'>
                    {t('Max price (CNY / 1M tokens)')}
                  </th>
                  <th className='px-3 py-2 font-medium'>{t('Status')}</th>
                  <th className='px-3 py-2 font-medium'>{t('Version')}</th>
                  <th className='px-3 py-2 font-medium'>{t('Actions')}</th>
                </tr>
              </thead>
              <tbody className='divide-y'>
                {items.map((row) => (
                  <tr key={`${row.model_name}:${row.price_item}`}>
                    <td className='px-3 py-2 font-mono font-medium'>
                      {row.model_name}
                    </td>
                    <td className='px-3 py-2 font-mono'>{row.price_item}</td>
                    <td className='px-3 py-2 text-right font-mono tabular-nums'>
                      {formatCnyUnitPrice(row.min_price, language)}
                    </td>
                    <td className='px-3 py-2 text-right font-mono tabular-nums'>
                      {formatCnyUnitPrice(row.max_price, language)}
                    </td>
                    <td className='px-3 py-2'>
                      <Badge
                        variant={
                          row.status === 'active' ? 'secondary' : 'outline'
                        }
                      >
                        {row.status === 'active' ? t('Active') : t('Disabled')}
                      </Badge>
                    </td>
                    <td className='text-muted-foreground px-3 py-2 font-mono text-xs'>
                      v{row.row_version}
                    </td>
                    <td className='px-3 py-2'>
                      <div className='flex flex-wrap gap-1.5'>
                        <Button
                          size='sm'
                          variant='outline'
                          className='h-7 px-2 text-xs'
                          onClick={() => handleEdit(row)}
                        >
                          {t('Edit')}
                        </Button>
                        <Button
                          size='sm'
                          variant='outline'
                          className='h-7 px-2 text-xs'
                          disabled={upsertMutation.isPending}
                          onClick={() => handleToggleStatus(row)}
                        >
                          {row.status === 'active' ? t('Disable') : t('Enable')}
                        </Button>
                        <Button
                          size='sm'
                          variant='destructive'
                          className='h-7 px-2 text-xs'
                          disabled={deleteMutation.isPending}
                          onClick={() =>
                            deleteMutation.mutate({
                              modelName: row.model_name,
                              priceItem: row.price_item,
                            })
                          }
                        >
                          {t('Delete')}
                        </Button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : null}
      </div>
    </div>
  )
}
