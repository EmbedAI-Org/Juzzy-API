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
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import {
  DEFAULT_QUOTA_PER_UNIT,
  RATIO_PRICE_ITEM_KEYS,
  cnyPriceToModelRatio,
  deriveTokenUnitPrices,
  formatCnyUnitPrice,
  formatDecimalInput,
  priceItemLabelKey,
  readFiniteNumber,
} from '@/features/model-pricing/token-price'
import { markServerErrorHandled } from '@/lib/handle-server-error'
import { getServerMessage } from '@/lib/server-error-message'

import {
  getAdminTenantPricing,
  getTenantPricing,
  updateAdminTenantPricing,
  updateTenantPricing,
  type TenantPricingItem,
} from './pricing-api'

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

function parseExistingConfig(raw: string | undefined): Record<string, unknown> {
  if (!raw) return {}
  try {
    const parsed = JSON.parse(raw)
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed)
      ? (parsed as Record<string, unknown>)
      : {}
  } catch {
    return {}
  }
}

export function TenantModelPricingPanel(props: {
  admin?: boolean
  tenantId?: number
  readOnly?: boolean
}) {
  const { t } = useTranslation()
  const admin = Boolean(props.admin)
  const queryKey = admin
    ? (['admin', 'tenant-pricing', props.tenantId] as const)
    : (['tenant', 'pricing'] as const)

  const pricingQuery = useQuery({
    queryKey,
    queryFn: () =>
      admin && props.tenantId
        ? getAdminTenantPricing(props.tenantId)
        : getTenantPricing(),
    enabled: !admin || Boolean(props.tenantId),
  })

  const queryClient = useQueryClient()
  const items = pricingQuery.data?.items ?? []
  const quotaPerUnit =
    pricingQuery.data?.quota_per_unit || DEFAULT_QUOTA_PER_UNIT

  let body
  if (pricingQuery.isLoading) {
    body = <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
  } else if (pricingQuery.isError) {
    body = (
      <Alert variant='destructive'>
        <AlertDescription>
          {extractErrorText(pricingQuery.error, t('Failed to load tenant pricing'))}
        </AlertDescription>
      </Alert>
    )
  } else if (items.length === 0) {
    body = (
      <p className='text-muted-foreground rounded-md border py-6 text-center text-sm'>
        {t('No models available for pricing')}
      </p>
    )
  } else {
    body = (
      <div className='space-y-3'>
        {items.map((item) => (
          <TenantPricingRow
            key={`${item.model_name}:${item.version ?? 0}:${item.price_config ?? ''}:${item.token_price_policy_version}`}
            item={item}
            quotaPerUnit={quotaPerUnit}
            admin={admin}
            tenantId={props.tenantId}
            readOnly={Boolean(props.readOnly)}
            onInvalidate={async () => {
              await queryClient.invalidateQueries({ queryKey })
              await queryClient.invalidateQueries({ queryKey: ['tenant', 'models'] })
            }}
          />
        ))}
      </div>
    )
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Token Sale Prices')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-4'>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Token prices can only be set within the CNY / 1M token bounds configured by Root. Bounds are read-only here.'
          )}
        </p>
        {body}
      </CardContent>
    </Card>
  )
}

function TenantPricingRow(props: {
  item: TenantPricingItem
  quotaPerUnit: number
  admin: boolean
  tenantId?: number
  readOnly: boolean
  onInvalidate: () => Promise<void>
}) {
  const { t, i18n } = useTranslation()
  const language = i18n.resolvedLanguage || i18n.language
  const { item, quotaPerUnit } = props
  const derived = deriveTokenUnitPrices(item.effective, quotaPerUnit)
  const [promptPrice, setPromptPrice] = useState(
    formatDecimalInput(derived.p)
  )
  const [completionPrice, setCompletionPrice] = useState(
    formatDecimalInput(derived.c)
  )
  const [exprPrices, setExprPrices] = useState<Record<string, string>>(
    () => ({ ...item.expr_items })
  )
  const [complexExpr, setComplexExpr] = useState(
    () => item.billing_expr || ''
  )
  const [perCallPrice, setPerCallPrice] = useState(() => {
    const mp = readFiniteNumber(item.effective.ModelPrice)
    return mp !== null ? formatDecimalInput(mp) : ''
  })
  const [formError, setFormError] = useState('')

  const hasModelPrice =
    readFiniteNumber(item.effective.ModelPrice) !== null &&
    item.billing_mode !== 'tiered_expr'
  const hasExpression =
    item.billing_mode === 'tiered_expr' || Boolean(item.billing_expr)
  let inferredPricingKind: 'token_expr' | 'per_call' | 'token_ratio' =
    'token_ratio'
  if (hasExpression) {
    inferredPricingKind = 'token_expr'
  } else if (hasModelPrice) {
    inferredPricingKind = 'per_call'
  }
  const pricingKind = hasExpression
    ? 'token_expr'
    : (item.pricing_kind ?? inferredPricingKind)
  const isTokenRatio = pricingKind === 'token_ratio'
  const isTokenExpr = pricingKind === 'token_expr'
  const isPerCall = pricingKind === 'per_call'
  const isExprEditable =
    isTokenExpr &&
    Boolean(item.expr_editable) &&
    Object.keys(item.expr_items ?? {}).length > 0
  const isComplexExpr = isTokenExpr && !isExprEditable
  const hasOverride = Boolean(item.price_config && item.price_config.trim())
  const activeBounds = new Map(
    item.bounds
      .filter((bound) => bound.status === 'active')
      .map((bound) => [bound.price_item, bound])
  )
  const missingRatioBounds = (['p', 'c'] as const).filter(
    (key) => !activeBounds.has(key)
  )

  const saveMutation = useMutation({
    mutationFn: async (payload: {
      price_config?: Record<string, unknown> | ''
      token_prices?: Record<string, string>
    }) => {
      const entry = {
        model_name: item.model_name,
        ...payload,
        constraint_version: item.constraint_version,
      }
      if (props.admin && props.tenantId) {
        return updateAdminTenantPricing(props.tenantId, entry)
      }
      return updateTenantPricing(entry)
    },
    onSuccess: async () => {
      setFormError('')
      toast.success(t('Model pricing saved'))
      await props.onInvalidate()
    },
    onError: (error) => {
      setFormError(extractErrorText(error, t('Failed to save pricing')))
      markServerErrorHandled(error)
    },
  })

  const validatePrice = (
    raw: string,
    labelKey: string
  ): { value: number } | { error: string } => {
    const trimmed = raw.trim()
    if (!/^\d+(?:\.\d{1,6})?$/.test(trimmed)) {
      return {
        error: t(
          '{{item}} must be a non-negative decimal with at most 6 decimal places',
          { item: t(labelKey) }
        ),
      }
    }
    const value = Number(trimmed)
    if (!Number.isFinite(value)) {
      return { error: t('{{item}} is invalid', { item: t(labelKey) }) }
    }
    return { value }
  }

  const checkBound = (
    price: number,
    priceItem: string,
    labelKey: string
  ): string | null => {
    const bound = activeBounds.get(priceItem)
    if (!bound) return null
    const min = Number(bound.min_price)
    const max = Number(bound.max_price)
    if (price < min - 1e-9 || price > max + 1e-9) {
      return t(
        '{{item}} must be between {{min}} and {{max}} CNY / 1M tokens',
        {
          item: t(labelKey),
          min: formatCnyUnitPrice(bound.min_price, language),
          max: formatCnyUnitPrice(bound.max_price, language),
        }
      )
    }
    return null
  }

  const handleSave = () => {
    setFormError('')
    if (isExprEditable) {
      const keys = Object.keys(item.expr_items ?? {})
      if (activeBounds.size === 0) {
        setFormError(
          t(
            'No active token price bounds are configured for this model. Ask Root to configure bounds first.'
          )
        )
        return
      }
      const missingExprBounds = keys.filter((key) => !activeBounds.has(key))
      if (missingExprBounds.length > 0) {
        setFormError(
          t('Missing active bounds for: {{items}}', {
            items: missingExprBounds
              .map((key) => t(priceItemLabelKey(key)))
              .join(', '),
          })
        )
        return
      }
      const nextTokenPrices: Record<string, string> = {}
      for (const key of keys) {
        const raw = (exprPrices[key] ?? '').trim()
        const labelKey = priceItemLabelKey(key)
        const parsed = validatePrice(raw, labelKey)
        if ('error' in parsed) {
          setFormError(parsed.error)
          return
        }
        const boundErr = checkBound(parsed.value, key, labelKey)
        if (boundErr) {
          setFormError(boundErr)
          return
        }
        nextTokenPrices[key] = raw
      }
      saveMutation.mutate({ token_prices: nextTokenPrices })
      return
    }
    if (isComplexExpr) {
      const trimmedExpr = complexExpr.trim()
      if (!trimmedExpr) {
        setFormError(t('Billing expression is required'))
        return
      }
      saveMutation.mutate({
        price_config: {
          'billing_setting.billing_mode': 'tiered_expr',
          'billing_setting.billing_expr': trimmedExpr,
        },
      })
      return
    }
    if (isPerCall) {
      const parsedPerCall = validatePrice(
        perCallPrice,
        'Per-request price (CNY)'
      )
      if ('error' in parsedPerCall) {
        setFormError(parsedPerCall.error)
        return
      }
      saveMutation.mutate({
        price_config: {
          ModelPrice: parsedPerCall.value,
        },
      })
      return
    }
    if (!isTokenRatio) {
      setFormError(
        t('This model is unpriced and cannot be edited here.')
      )
      return
    }
    if (activeBounds.size === 0) {
      setFormError(
        t(
          'No active token price bounds are configured for this model. Ask Root to configure bounds first.'
        )
      )
      return
    }
    if (missingRatioBounds.length > 0) {
      setFormError(
        t('Missing active bounds for: {{items}}', {
          items: missingRatioBounds
            .map((key) => t(priceItemLabelKey(key)))
            .join(', '),
        })
      )
      return
    }
    const prompt = validatePrice(promptPrice, 'Prompt price (CNY / 1M tokens)')
    if ('error' in prompt) {
      setFormError(prompt.error)
      return
    }
    const promptError = checkBound(
      prompt.value,
      'p',
      'Prompt price (CNY / 1M tokens)'
    )
    if (promptError) {
      setFormError(promptError)
      return
    }
    const config = parseExistingConfig(item.price_config)
    config.ModelRatio = cnyPriceToModelRatio(prompt.value, quotaPerUnit)
    if (completionPrice.trim() === '') {
      delete config.CompletionRatio
      saveMutation.mutate({ price_config: config })
      return
    }
    const parsedCompletion = validatePrice(
      completionPrice,
      'Completion price (CNY / 1M tokens)'
    )
    if ('error' in parsedCompletion) {
      setFormError(parsedCompletion.error)
      return
    }
    const completion = parsedCompletion.value
    const completionError = checkBound(
      completion,
      'c',
      'Completion price (CNY / 1M tokens)'
    )
    if (completionError) {
      setFormError(completionError)
      return
    }
    if (prompt.value === 0 && completion > 0) {
      setFormError(t('Completion price requires a positive prompt price'))
      return
    }
    if (prompt.value > 0) {
      config.CompletionRatio = Number((completion / prompt.value).toFixed(12))
    }
    saveMutation.mutate({ price_config: config })
  }

  const handleRestore = () => {
    setFormError('')
    saveMutation.mutate({ price_config: '' })
  }

  let pricingKindLabel = t('Token ratio')
  if (pricingKind === 'token_expr') {
    pricingKindLabel = t('Token expression')
  } else if (pricingKind === 'per_call') {
    pricingKindLabel = t('Per-request')
  }

  let editorBody: React.ReactNode
  if (isExprEditable) {
    editorBody = (
      <div className='space-y-2'>
        <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-3'>
          {Object.keys(item.expr_items ?? {}).map((key) => (
            <div key={key} className='space-y-1'>
              <Label htmlFor={`tenant-expr-${item.model_name}-${key}`}>
                {t(priceItemLabelKey(key))} ({t('CNY / 1M tokens')})
              </Label>
              <Input
                id={`tenant-expr-${item.model_name}-${key}`}
                inputMode='decimal'
                value={exprPrices[key] ?? ''}
                disabled={props.readOnly || saveMutation.isPending}
                onChange={(event) =>
                  setExprPrices((prev) => ({
                    ...prev,
                    [key]: event.target.value,
                  }))
                }
              />
            </div>
          ))}
        </div>
        {!props.readOnly ? (
          <div className='flex flex-wrap gap-2'>
            <Button
              size='sm'
              onClick={handleSave}
              disabled={saveMutation.isPending}
            >
              {t('Save tenant price')}
            </Button>
            {hasOverride ? (
              <Button
                size='sm'
                variant='outline'
                onClick={handleRestore}
                disabled={saveMutation.isPending}
              >
                {t('Use platform default price')}
              </Button>
            ) : null}
          </div>
        ) : null}
      </div>
    )
  } else if (isTokenRatio) {
    editorBody = (
      <div className='space-y-2'>
        <div className='grid gap-3 sm:grid-cols-2'>
          <div className='space-y-1'>
            <Label htmlFor={`tenant-prompt-${item.model_name}`}>
              {t('Prompt price (CNY / 1M tokens)')}
            </Label>
            <Input
              id={`tenant-prompt-${item.model_name}`}
              inputMode='decimal'
              value={promptPrice}
              disabled={props.readOnly || saveMutation.isPending}
              onChange={(event) => setPromptPrice(event.target.value)}
            />
          </div>
          <div className='space-y-1'>
            <Label htmlFor={`tenant-completion-${item.model_name}`}>
              {t('Completion price (CNY / 1M tokens)')}
            </Label>
            <Input
              id={`tenant-completion-${item.model_name}`}
              inputMode='decimal'
              value={completionPrice}
              disabled={props.readOnly || saveMutation.isPending}
              onChange={(event) => setCompletionPrice(event.target.value)}
            />
          </div>
        </div>
        {!props.readOnly ? (
          <div className='flex flex-wrap gap-2'>
            <Button
              size='sm'
              onClick={handleSave}
              disabled={saveMutation.isPending}
            >
              {t('Save tenant price')}
            </Button>
            {hasOverride ? (
              <Button
                size='sm'
                variant='outline'
                onClick={handleRestore}
                disabled={saveMutation.isPending}
              >
                {t('Use platform default price')}
              </Button>
            ) : null}
          </div>
        ) : null}
      </div>
    )
  } else if (isComplexExpr) {
    editorBody = (
      <div className='space-y-2'>
        <div className='space-y-1'>
          <Label htmlFor={`tenant-complex-expr-${item.model_name}`}>
            {t('Billing expression')}
          </Label>
          <Textarea
            id={`tenant-complex-expr-${item.model_name}`}
            className='min-h-20 font-mono text-xs'
            value={complexExpr}
            disabled={props.readOnly || saveMutation.isPending}
            onChange={(event) => setComplexExpr(event.target.value)}
          />
          <p className='text-muted-foreground text-xs'>
            {t(
              'All branches are preserved and validated against Root token price bounds on save.'
            )}
          </p>
        </div>
        {!props.readOnly ? (
          <div className='flex flex-wrap gap-2'>
            <Button
              size='sm'
              onClick={handleSave}
              disabled={saveMutation.isPending}
            >
              {t('Save tenant price')}
            </Button>
            {hasOverride ? (
              <Button
                size='sm'
                variant='outline'
                onClick={handleRestore}
                disabled={saveMutation.isPending}
              >
                {t('Use platform default price')}
              </Button>
            ) : null}
          </div>
        ) : null}
      </div>
    )
  } else if (isPerCall) {
    editorBody = (
      <div className='space-y-2'>
        <div className='max-w-xs space-y-1'>
          <Label htmlFor={`tenant-per-call-${item.model_name}`}>
            {t('Per-request price (CNY)')}
          </Label>
          <Input
            id={`tenant-per-call-${item.model_name}`}
            inputMode='decimal'
            value={perCallPrice}
            disabled={props.readOnly || saveMutation.isPending}
            onChange={(event) => setPerCallPrice(event.target.value)}
          />
        </div>
        {!props.readOnly ? (
          <div className='flex flex-wrap gap-2'>
            <Button
              size='sm'
              onClick={handleSave}
              disabled={saveMutation.isPending}
            >
              {t('Save tenant price')}
            </Button>
            {hasOverride ? (
              <Button
                size='sm'
                variant='outline'
                onClick={handleRestore}
                disabled={saveMutation.isPending}
              >
                {t('Use platform default price')}
              </Button>
            ) : null}
          </div>
        ) : null}
      </div>
    )
  } else {
    editorBody = (
      <div className='space-y-2'>
        <p className='text-muted-foreground text-xs'>
          {t('This model is unpriced and cannot be edited here.')}
        </p>
        {!props.readOnly && hasOverride ? (
          <Button
            size='sm'
            variant='outline'
            onClick={handleRestore}
            disabled={saveMutation.isPending}
          >
            {t('Use platform default price')}
          </Button>
        ) : null}
      </div>
    )
  }

  return (
    <div className='space-y-3 rounded-md border p-3'>
      <div className='flex flex-wrap items-start justify-between gap-2'>
        <div className='min-w-0'>
          <div className='flex flex-wrap items-center gap-2'>
            <span className='font-medium'>{item.model_name}</span>
            {hasOverride ? (
              <Badge variant='secondary'>{t('Tenant price override')}</Badge>
            ) : (
              <Badge variant='outline'>{t('Inherited platform price')}</Badge>
            )}
            <Badge variant='outline'>{pricingKindLabel}</Badge>
          </div>
          {item.billing_model_name &&
          item.billing_model_name !== item.model_name ? (
            <p className='text-muted-foreground mt-1 text-xs'>
              {t('Billing model')}: {item.billing_model_name}
            </p>
          ) : null}
        </div>
        <div className='text-muted-foreground text-right font-mono text-xs'>
          {item.token_price_policy_version
            ? `${t('Policy version')}: ${item.token_price_policy_version.slice(0, 12)}`
            : null}
        </div>
      </div>

      <div className='space-y-2 rounded-md border border-dashed p-2'>
        <div className='text-xs font-medium'>{t('Token price bounds')}</div>
        {item.bounds.length === 0 ? (
          <p className='text-muted-foreground text-xs'>
            {t('No token price bounds configured')}
          </p>
        ) : (
          <div className='overflow-x-auto'>
            <table className='w-full text-xs'>
              <thead>
                <tr className='text-muted-foreground border-b text-left'>
                  <th className='py-1 pr-2 font-medium'>{t('Price item')}</th>
                  <th className='py-1 pr-2 text-right font-medium'>
                    {t('Min price (CNY / 1M tokens)')}
                  </th>
                  <th className='py-1 pr-2 text-right font-medium'>
                    {t('Max price (CNY / 1M tokens)')}
                  </th>
                  <th className='py-1 font-medium'>{t('Status')}</th>
                </tr>
              </thead>
              <tbody className='divide-y'>
                {item.bounds.map((bound) => (
                  <tr key={bound.price_item}>
                    <td className='py-1 pr-2 font-mono'>
                      {t(priceItemLabelKey(bound.price_item))}
                    </td>
                    <td className='py-1 pr-2 text-right font-mono tabular-nums'>
                      {formatCnyUnitPrice(bound.min_price, language)}
                    </td>
                    <td className='py-1 pr-2 text-right font-mono tabular-nums'>
                      {formatCnyUnitPrice(bound.max_price, language)}
                    </td>
                    <td className='py-1'>
                      <Badge
                        variant={
                          bound.status === 'active' ? 'secondary' : 'outline'
                        }
                      >
                        {bound.status === 'active'
                          ? t('Active')
                          : t('Disabled')}
                      </Badge>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {Object.keys(derived).length > 0 ? (
        <div className='space-y-1 text-xs'>
          <div className='text-muted-foreground'>
            {t('Current effective price (CNY / 1M tokens)')}
          </div>
          <div className='flex flex-wrap gap-x-4 gap-y-1 font-mono'>
            {RATIO_PRICE_ITEM_KEYS.map((key) => (
              <span key={key}>
                {key}: {formatCnyUnitPrice(derived[key], language)}
              </span>
            ))}
          </div>
        </div>
      ) : null}

      {editorBody}

      {formError ? (
        <Alert variant='destructive'>
          <AlertDescription>{formError}</AlertDescription>
        </Alert>
      ) : null}
    </div>
  )
}
