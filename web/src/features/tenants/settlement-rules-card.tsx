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
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Alert, AlertDescription } from '@/components/ui/alert'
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { markServerErrorHandled } from '@/lib/handle-server-error'
import { getServerMessage } from '@/lib/server-error-message'

import {
  disableExclusiveSettlementRule,
  getTenantSettlementRules,
  publishExclusiveSettlementRule,
  saveDefaultSettlementRule,
} from './api'
import type {
  ExclusiveSettlementRuleView,
  SettlementBeneficiary,
  SettlementRuleVersionDetail,
} from './types'

const ALL_MODELS_VALUE = '__all_models__'

interface RuleItemDraft {
  key: string
  beneficiaryId: string
  ratioBps: string
}

function beneficiaryTypeLabel(
  t: (key: string) => string,
  type: string
): string {
  switch (type) {
    case 'platform':
      return t('Platform')
    case 'distributor':
      return t('Distributor')
    case 'compute_center':
      return t('Compute Center')
    case 'investor':
      return t('Investor')
    default:
      return type
  }
}

function formatTimestamp(ts: number | null | undefined): string {
  if (!ts) return '—'
  const date = new Date(ts * 1000)
  return Number.isNaN(date.getTime()) ? String(ts) : date.toLocaleString()
}

function extractErrorDetails(
  error: unknown,
  fallback: string
): { message: string; affectedModels: string[] } {
  const responseData = (error as { response?: { data?: unknown } })?.response
    ?.data as
    | { message?: unknown; affected_models?: unknown }
    | undefined
  const affectedModels = Array.isArray(responseData?.affected_models)
    ? responseData.affected_models.filter(
        (item): item is string => typeof item === 'string' && item.length > 0
      )
    : []
  const fromResponse = getServerMessage(responseData)
  if (fromResponse) return { message: fromResponse, affectedModels }
  const direct = getServerMessage(error)
  if (direct) return { message: direct, affectedModels }
  if (error instanceof Error && error.message) {
    return { message: error.message, affectedModels }
  }
  return { message: fallback, affectedModels }
}

function draftsFromVersion(
  version: SettlementRuleVersionDetail | null | undefined
): RuleItemDraft[] {
  if (!version?.items?.length) return []
  return version.items.map((item, idx) => ({
    key: `row-${item.id || idx}-${item.beneficiary_id}`,
    beneficiaryId: String(item.beneficiary_id),
    ratioBps: String(item.ratio_bps),
  }))
}

function validateRuleDrafts(
  drafts: RuleItemDraft[],
  t: (key: string) => string
):
  | { items: Array<{ beneficiary_id: number; ratio_bps: number }> }
  | { error: string } {
  if (drafts.length === 0) {
    return { error: t('At least one beneficiary is required') }
  }
  const seen = new Set<number>()
  const items: Array<{ beneficiary_id: number; ratio_bps: number }> = []
  let total = 0
  for (const row of drafts) {
    const beneficiaryId = Number(row.beneficiaryId)
    if (!Number.isInteger(beneficiaryId) || beneficiaryId <= 0) {
      return { error: t('Please select a beneficiary for every row') }
    }
    if (seen.has(beneficiaryId)) {
      return { error: t('Duplicate beneficiaries are not allowed') }
    }
    seen.add(beneficiaryId)
    const ratioBps = Number(row.ratioBps)
    if (!Number.isInteger(ratioBps) || ratioBps <= 0 || ratioBps > 10000) {
      return {
        error: t('Each beneficiary ratio must be an integer between 1 and 10000'),
      }
    }
    total += ratioBps
    items.push({ beneficiary_id: beneficiaryId, ratio_bps: ratioBps })
  }
  if (total !== 10000) {
    return { error: t('Settlement ratios must sum to 10000 bps (100%)') }
  }
  return { items }
}

function formatBeneficiaryDisplay(
  beneficiary: SettlementBeneficiary | undefined,
  beneficiaryId: number,
  t: (key: string) => string
): string {
  if (!beneficiary) return `#${beneficiaryId}`
  return `${beneficiaryTypeLabel(t, beneficiary.type)} · ${beneficiary.code}`
}

function RuleHistoryList(props: {
  history: SettlementRuleVersionDetail[]
  beneficiaryMap: Map<number, SettlementBeneficiary>
}) {
  const { t } = useTranslation()
  if (props.history.length === 0) return null
  return (
    <div className='space-y-1.5 rounded-md border border-dashed p-2.5'>
      <div className='text-muted-foreground text-xs font-medium'>
        {t('Version history (read-only)')}
      </div>
      <div className='space-y-1.5'>
        {props.history.map((entry) => (
          <div
            key={entry.rule.id}
            className='text-muted-foreground flex flex-wrap items-center justify-between gap-2 text-xs'
          >
            <span className='font-mono'>
              v{entry.rule.version} ({entry.rule.status}) ·{' '}
              {formatTimestamp(entry.rule.valid_from)} ~{' '}
              {formatTimestamp(entry.rule.valid_to)}
            </span>
            <span className='font-mono'>
              {entry.items
                .map((item) => {
                  const b =
                    props.beneficiaryMap.get(item.beneficiary_id) ??
                    entry.beneficiaries.find(
                      (candidate) => candidate.id === item.beneficiary_id
                    )
                  return `${b?.code ?? `#${item.beneficiary_id}`}:${item.ratio_bps}`
                })
                .join(', ')}
            </span>
          </div>
        ))}
      </div>
    </div>
  )
}

export function SettlementRulesCard(props: {
  tenantId: number
  onChanged?: () => void
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const queryKey = ['admin', 'tenant-settlement-rules', props.tenantId] as const

  const rulesQuery = useQuery({
    queryKey,
    queryFn: () => getTenantSettlementRules(props.tenantId),
    enabled: props.tenantId > 0,
  })

  const [defaultDrafts, setDefaultDrafts] = useState<RuleItemDraft[]>([])
  const [defaultError, setDefaultError] = useState('')

  const [exclusiveProviderId, setExclusiveProviderId] = useState('')
  const [exclusiveModel, setExclusiveModel] = useState(ALL_MODELS_VALUE)
  const [exclusiveScopeId, setExclusiveScopeId] = useState<number | null>(null)
  const [exclusiveDrafts, setExclusiveDrafts] = useState<RuleItemDraft[]>([])
  const [exclusiveError, setExclusiveError] = useState('')
  const [affectedModels, setAffectedModels] = useState<string[]>([])
  const [confirmDisableScopeId, setConfirmDisableScopeId] = useState<
    number | null
  >(null)

  const currentDefaultRule = rulesQuery.data?.default_rule?.current_rule
  const currentDefaultRuleId = currentDefaultRule?.rule.id ?? 0

  useEffect(() => {
    setDefaultDrafts(draftsFromVersion(currentDefaultRule))
    setDefaultError('')
  }, [props.tenantId, currentDefaultRuleId, currentDefaultRule])

  useEffect(() => {
    setExclusiveProviderId('')
    setExclusiveModel(ALL_MODELS_VALUE)
    setExclusiveScopeId(null)
    setExclusiveDrafts([])
    setExclusiveError('')
    setAffectedModels([])
    setConfirmDisableScopeId(null)
  }, [props.tenantId])

  const options = rulesQuery.data?.options ?? {
    providers: [],
    models: [],
    beneficiaries: [],
  }
  const beneficiaryMap = new Map<number, SettlementBeneficiary>()
  for (const b of options.beneficiaries) {
    beneficiaryMap.set(b.id, b)
  }

  const invalidate = async () => {
    await queryClient.invalidateQueries({ queryKey })
    props.onChanged?.()
  }

  const saveDefaultMutation = useMutation({
    mutationFn: (items: Array<{ beneficiary_id: number; ratio_bps: number }>) =>
      saveDefaultSettlementRule(props.tenantId, { items }),
    onSuccess: async () => {
      setDefaultError('')
      toast.success(t('Default settlement rule saved'))
      await invalidate()
    },
    onError: (error) => {
      const details = extractErrorDetails(
        error,
        t('Failed to save default settlement rule')
      )
      setDefaultError(details.message)
      markServerErrorHandled(error)
    },
  })

  const saveExclusiveMutation = useMutation({
    mutationFn: (payload: {
      scope_id?: number
      provider_tenant_id: number
      model_name: string
      items: Array<{ beneficiary_id: number; ratio_bps: number }>
    }) => publishExclusiveSettlementRule(props.tenantId, payload),
    onSuccess: async () => {
      setExclusiveError('')
      setAffectedModels([])
      setExclusiveScopeId(null)
      toast.success(t('Exclusive settlement rule saved'))
      await invalidate()
    },
    onError: (error) => {
      const details = extractErrorDetails(
        error,
        t('Failed to save exclusive settlement rule')
      )
      setExclusiveError(details.message)
      setAffectedModels(details.affectedModels)
      markServerErrorHandled(error)
    },
  })

  const disableExclusiveMutation = useMutation({
    mutationFn: (scopeId: number) =>
      disableExclusiveSettlementRule(props.tenantId, scopeId),
    onSuccess: async () => {
      setExclusiveError('')
      setAffectedModels([])
      setConfirmDisableScopeId(null)
      toast.success(t('Exclusive settlement rule disabled'))
      await invalidate()
    },
    onError: (error) => {
      const details = extractErrorDetails(
        error,
        t('Failed to disable exclusive settlement rule')
      )
      setExclusiveError(details.message)
      setAffectedModels(details.affectedModels)
      setConfirmDisableScopeId(null)
      markServerErrorHandled(error)
    },
  })

  const pickUnusedBeneficiaryId = (drafts: RuleItemDraft[]): string => {
    const used = new Set(drafts.map((row) => row.beneficiaryId))
    const candidate = options.beneficiaries.find(
      (b) => !used.has(String(b.id))
    )
    return candidate ? String(candidate.id) : ''
  }

  const defaultTotal = defaultDrafts.reduce(
    (sum, row) => sum + (Number(row.ratioBps) || 0),
    0
  )
  const exclusiveTotal = exclusiveDrafts.reduce(
    (sum, row) => sum + (Number(row.ratioBps) || 0),
    0
  )

  const handleSaveDefault = () => {
    setDefaultError('')
    const validated = validateRuleDrafts(defaultDrafts, t)
    if ('error' in validated) {
      setDefaultError(validated.error)
      return
    }
    saveDefaultMutation.mutate(validated.items)
  }

  const handleSaveExclusive = () => {
    setExclusiveError('')
    setAffectedModels([])
    const providerId = Number(exclusiveProviderId)
    if (!Number.isInteger(providerId) || providerId <= 0) {
      setExclusiveError(t('Please select a compute center / provider'))
      return
    }
    const validated = validateRuleDrafts(exclusiveDrafts, t)
    if ('error' in validated) {
      setExclusiveError(validated.error)
      return
    }
    saveExclusiveMutation.mutate({
      ...(exclusiveScopeId !== null ? { scope_id: exclusiveScopeId } : {}),
      provider_tenant_id: providerId,
      model_name: exclusiveModel === ALL_MODELS_VALUE ? '' : exclusiveModel,
      items: validated.items,
    })
  }

  const handleEditExclusive = (entry: ExclusiveSettlementRuleView) => {
    setExclusiveError('')
    setAffectedModels([])
    setExclusiveScopeId(entry.scope.id)
    setExclusiveProviderId(
      entry.scope.provider_tenant_id
        ? String(entry.scope.provider_tenant_id)
        : ''
    )
    setExclusiveModel(entry.scope.model_name || ALL_MODELS_VALUE)
    setExclusiveDrafts(draftsFromVersion(entry.current_rule))
  }

  const handleCancelEditExclusive = () => {
    setExclusiveError('')
    setAffectedModels([])
    setExclusiveScopeId(null)
    setExclusiveProviderId('')
    setExclusiveModel(ALL_MODELS_VALUE)
    setExclusiveDrafts([])
  }

  const exclusiveRules = rulesQuery.data?.exclusive_rules ?? []
  const defaultHistory = rulesQuery.data?.default_rule?.history ?? []

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Settlement Rules')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-4'>
        {rulesQuery.isLoading ? (
          <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
        ) : null}

        {rulesQuery.isError ? (
          <Alert variant='destructive'>
            <AlertDescription>
              {
                extractErrorDetails(
                  rulesQuery.error,
                  t('Failed to load settlement rules')
                ).message
              }
            </AlertDescription>
          </Alert>
        ) : null}

        {!rulesQuery.isLoading && !rulesQuery.isError ? (
          <Tabs defaultValue='default'>
            <TabsList>
              <TabsTrigger value='default'>{t('Default Rule')}</TabsTrigger>
              <TabsTrigger value='exclusive'>
                {t('Exclusive Rules')} ({exclusiveRules.length})
              </TabsTrigger>
            </TabsList>

            <TabsContent value='default' className='space-y-3 pt-3'>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Changes take effect immediately as a new version. Historical operations retain their frozen rule snapshot.'
                )}
              </p>

              {currentDefaultRule ? (
                <div className='text-muted-foreground font-mono text-xs'>
                  {t('Current version')}: v{currentDefaultRule.rule.version} ·{' '}
                  {formatTimestamp(currentDefaultRule.rule.valid_from)}
                </div>
              ) : null}

              <div className='space-y-2'>
                {defaultDrafts.map((row) => (
                  <div
                    key={row.key}
                    className='flex flex-wrap items-center gap-2'
                  >
                    <Select
                      value={row.beneficiaryId}
                      onValueChange={(value) =>
                        setDefaultDrafts((prev) =>
                          prev.map((item) =>
                            item.key === row.key
                              ? { ...item, beneficiaryId: value ?? '' }
                              : item
                          )
                        )
                      }
                    >
                      <SelectTrigger
                        className='h-8 min-w-0 flex-1'
                        aria-label={t('Beneficiary')}
                      >
                        <SelectValue placeholder={t('Select beneficiary')}>
                          {row.beneficiaryId
                            ? formatBeneficiaryDisplay(
                                beneficiaryMap.get(Number(row.beneficiaryId)),
                                Number(row.beneficiaryId),
                                t
                              )
                            : t('Select beneficiary')}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectContent>
                        {options.beneficiaries.map((b) => (
                          <SelectItem key={b.id} value={String(b.id)}>
                            {formatBeneficiaryDisplay(b, b.id, t)}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    <Input
                      className='h-8 w-28'
                      type='number'
                      min={1}
                      max={10000}
                      aria-label={t('Ratio (bps)')}
                      value={row.ratioBps}
                      onChange={(event) =>
                        setDefaultDrafts((prev) =>
                          prev.map((item) =>
                            item.key === row.key
                              ? { ...item, ratioBps: event.target.value }
                              : item
                          )
                        )
                      }
                    />
                    <Button
                      size='sm'
                      variant='outline'
                      onClick={() =>
                        setDefaultDrafts((prev) =>
                          prev.filter((item) => item.key !== row.key)
                        )
                      }
                    >
                      {t('Remove')}
                    </Button>
                  </div>
                ))}
              </div>

              <div className='flex items-center justify-between gap-2'>
                <Button
                  size='sm'
                  variant='outline'
                  onClick={() =>
                    setDefaultDrafts((prev) => [
                      ...prev,
                      {
                        key: `default-${Date.now()}-${prev.length}`,
                        beneficiaryId: pickUnusedBeneficiaryId(prev),
                        ratioBps: '',
                      },
                    ])
                  }
                >
                  {t('Add beneficiary')}
                </Button>
                <span className='text-muted-foreground text-xs'>
                  {t('Ratio total')}: {defaultTotal} / 10000
                </span>
              </div>

              <Button
                size='sm'
                onClick={handleSaveDefault}
                disabled={saveDefaultMutation.isPending}
              >
                {t('Save default rule')}
              </Button>

              {defaultError ? (
                <Alert variant='destructive'>
                  <AlertDescription>{defaultError}</AlertDescription>
                </Alert>
              ) : null}

              <RuleHistoryList
                history={defaultHistory}
                beneficiaryMap={beneficiaryMap}
              />
            </TabsContent>

            <TabsContent value='exclusive' className='space-y-4 pt-3'>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Configure model or compute-center exclusive settlement rules. All saves take effect immediately.'
                )}
              </p>

              {/* Exclusive rule editor */}
              <div className='space-y-3 rounded-md border p-3'>
                <div className='flex items-center justify-between gap-2'>
                  <div className='text-xs font-medium'>
                    {t('Create or update exclusive rule')}
                  </div>
                  {exclusiveScopeId !== null ? (
                    <Button
                      size='sm'
                      variant='ghost'
                      className='h-7 text-xs'
                      onClick={handleCancelEditExclusive}
                    >
                      {t('Cancel')}
                    </Button>
                  ) : null}
                </div>
                {exclusiveScopeId !== null ? (
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'Editing an existing scope: provider and model are locked. Cancel to create a new scope.'
                    )}
                  </p>
                ) : null}
                <div className='grid gap-3 sm:grid-cols-2'>
                  <div className='space-y-1'>
                    <Label htmlFor='exclusive-provider-select'>
                      {t('Compute Center / Provider')}
                    </Label>
                    <Select
                      value={exclusiveProviderId}
                      onValueChange={(value) =>
                        setExclusiveProviderId(value ?? '')
                      }
                      disabled={exclusiveScopeId !== null}
                    >
                      <SelectTrigger
                        id='exclusive-provider-select'
                        aria-label={t('Compute Center / Provider')}
                        className='h-8 w-full'
                      >
                        <SelectValue placeholder={t('Select provider')}>
                          {exclusiveProviderId
                            ? (() => {
                                const p = options.providers.find(
                                  (item) =>
                                    String(item.id) === exclusiveProviderId
                                )
                                return p
                                  ? `${p.name} (${p.code})`
                                  : `#${exclusiveProviderId}`
                              })()
                            : t('Select provider')}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectContent>
                        {options.providers.map((p) => (
                          <SelectItem key={p.id} value={String(p.id)}>
                            {p.name} ({p.code})
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>

                  <div className='space-y-1'>
                    <Label htmlFor='exclusive-model-select'>{t('Model')}</Label>
                    <Select
                      value={exclusiveModel}
                      onValueChange={(value) =>
                        setExclusiveModel(value || ALL_MODELS_VALUE)
                      }
                      disabled={exclusiveScopeId !== null}
                    >
                      <SelectTrigger
                        id='exclusive-model-select'
                        aria-label={t('Model')}
                        className='h-8 w-full'
                      >
                        <SelectValue>
                          {exclusiveModel === ALL_MODELS_VALUE
                            ? t('All models')
                            : exclusiveModel}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value={ALL_MODELS_VALUE}>
                          {t('All models')}
                        </SelectItem>
                        {options.models.map((modelName) => (
                          <SelectItem key={modelName} value={modelName}>
                            {modelName}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                </div>

                <div className='space-y-2'>
                  {exclusiveDrafts.map((row) => (
                    <div
                      key={row.key}
                      className='flex flex-wrap items-center gap-2'
                    >
                      <Select
                        value={row.beneficiaryId}
                        onValueChange={(value) =>
                          setExclusiveDrafts((prev) =>
                            prev.map((item) =>
                              item.key === row.key
                                ? { ...item, beneficiaryId: value ?? '' }
                                : item
                            )
                          )
                        }
                      >
                        <SelectTrigger
                          className='h-8 min-w-0 flex-1'
                          aria-label={t('Beneficiary')}
                        >
                          <SelectValue placeholder={t('Select beneficiary')}>
                            {row.beneficiaryId
                              ? formatBeneficiaryDisplay(
                                  beneficiaryMap.get(Number(row.beneficiaryId)),
                                  Number(row.beneficiaryId),
                                  t
                                )
                              : t('Select beneficiary')}
                          </SelectValue>
                        </SelectTrigger>
                        <SelectContent>
                          {options.beneficiaries.map((b) => (
                            <SelectItem key={b.id} value={String(b.id)}>
                              {formatBeneficiaryDisplay(b, b.id, t)}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                      <Input
                        className='h-8 w-28'
                        type='number'
                        min={1}
                        max={10000}
                        aria-label={t('Ratio (bps)')}
                        value={row.ratioBps}
                        onChange={(event) =>
                          setExclusiveDrafts((prev) =>
                            prev.map((item) =>
                              item.key === row.key
                                ? { ...item, ratioBps: event.target.value }
                                : item
                            )
                          )
                        }
                      />
                      <Button
                        size='sm'
                        variant='outline'
                        onClick={() =>
                          setExclusiveDrafts((prev) =>
                            prev.filter((item) => item.key !== row.key)
                          )
                        }
                      >
                        {t('Remove')}
                      </Button>
                    </div>
                  ))}
                </div>

                <div className='flex items-center justify-between gap-2'>
                  <Button
                    size='sm'
                    variant='outline'
                    onClick={() =>
                      setExclusiveDrafts((prev) => [
                        ...prev,
                        {
                          key: `exclusive-${Date.now()}-${prev.length}`,
                          beneficiaryId: pickUnusedBeneficiaryId(prev),
                          ratioBps: '',
                        },
                      ])
                    }
                  >
                    {t('Add beneficiary')}
                  </Button>
                  <span className='text-muted-foreground text-xs'>
                    {t('Ratio total')}: {exclusiveTotal} / 10000
                  </span>
                </div>

                <Button
                  size='sm'
                  onClick={handleSaveExclusive}
                  disabled={saveExclusiveMutation.isPending}
                >
                  {t('Save exclusive rule')}
                </Button>
              </div>

              {exclusiveError ? (
                <Alert variant='destructive'>
                  <AlertDescription className='space-y-1'>
                    <div>{exclusiveError}</div>
                    {affectedModels.length > 0 ? (
                      <div className='font-mono text-xs'>
                        {t('Affected models')}: {affectedModels.join(', ')}
                      </div>
                    ) : null}
                  </AlertDescription>
                </Alert>
              ) : null}

              {/* Existing exclusive rules */}
              {exclusiveRules.length === 0 ? (
                <p className='text-muted-foreground rounded-md border py-4 text-center text-xs'>
                  {t('No exclusive settlement rules configured')}
                </p>
              ) : (
                <div className='space-y-2'>
                  {exclusiveRules.map((entry) => {
                    const isConfirming =
                      confirmDisableScopeId === entry.scope.id
                    let disableControl: React.ReactNode = null
                    if (entry.scope.status === 'active') {
                      disableControl = isConfirming ? (
                        <div className='flex items-center gap-1'>
                          <Button
                            size='sm'
                            variant='destructive'
                            className='h-7 text-xs'
                            disabled={disableExclusiveMutation.isPending}
                            onClick={() =>
                              disableExclusiveMutation.mutate(entry.scope.id)
                            }
                          >
                            {t('Confirm disable')}
                          </Button>
                          <Button
                            size='sm'
                            variant='ghost'
                            className='h-7 text-xs'
                            onClick={() => setConfirmDisableScopeId(null)}
                          >
                            {t('Cancel')}
                          </Button>
                        </div>
                      ) : (
                        <Button
                          size='sm'
                          variant='ghost'
                          className='text-destructive hover:text-destructive h-7 text-xs'
                          onClick={() =>
                            setConfirmDisableScopeId(entry.scope.id)
                          }
                        >
                          {t('Disable')}
                        </Button>
                      )
                    }
                    return (
                      <div
                        key={entry.scope.id}
                        className='space-y-2 rounded-md border p-3'
                      >
                        <div className='flex flex-wrap items-center justify-between gap-2'>
                          <div className='flex flex-wrap items-center gap-2 text-sm'>
                            <span className='font-medium'>
                              {entry.provider_name ||
                                entry.provider_code ||
                                `#${entry.scope.provider_tenant_id ?? ''}`}
                            </span>
                            <Badge variant='outline'>
                              {entry.scope.model_name || t('All models')}
                            </Badge>
                            <Badge
                              variant={
                                entry.scope.status === 'active'
                                  ? 'default'
                                  : 'secondary'
                              }
                            >
                              {entry.scope.status === 'active'
                                ? t('Active')
                                : t('Disabled')}
                            </Badge>
                          </div>
                          <div className='flex items-center gap-2'>
                            <Button
                              size='sm'
                              variant='outline'
                              className='h-7 text-xs'
                              onClick={() => handleEditExclusive(entry)}
                            >
                              {t('Edit')}
                            </Button>
                            {disableControl}
                          </div>
                        </div>

                        {entry.current_rule ? (
                          <div className='text-muted-foreground font-mono text-xs'>
                            v{entry.current_rule.rule.version} ·{' '}
                            {entry.current_rule.items
                              .map((item) => {
                                const b = beneficiaryMap.get(
                                  item.beneficiary_id
                                )
                                return `${b?.code ?? `#${item.beneficiary_id}`}: ${item.ratio_bps} bps`
                              })
                              .join(' / ')}
                          </div>
                        ) : null}

                        <RuleHistoryList
                          history={entry.history}
                          beneficiaryMap={beneficiaryMap}
                        />
                      </div>
                    )
                  })}
                </div>
              )}
            </TabsContent>
          </Tabs>
        ) : null}
      </CardContent>
    </Card>
  )
}
