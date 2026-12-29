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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { SectionPageLayout } from '@/components/layout'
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
  STATUS_QUERY_KEY,
  STATUS_STORAGE_KEY,
  statusQueryOptions,
} from '@/lib/status-query'

import {
  assignTenantOwner,
  createOwnerInvitation,
  createTenant,
  createTenantOwner,
  disableTenant,
  enableTenant,
  getPlatformTenantBrand,
  getTenantDetail,
  listTenants,
  reissueOwnerInvitation,
  removeTenantOwner,
  revokeOwnerInvitation,
  softDeleteTenant,
  updatePlatformTenantBrand,
  updateTenant,
  upsertSettlementRule,
} from './api'
import type {
  SettlementRuleItemPayload,
  Tenant,
  TenantOwnerInvitationResult,
  TenantSettingValues,
} from './types'
import {
  tenantSettingLabel,
  tenantTypeLabel,
  beneficiaryTypeLabel,
} from './labels'
import {
  ownerAccountUsernameSchema,
  ownerActivationPasswordSchema,
  ownerInvitationEmailSchema,
  settlementRuleSchema,
  tenantCreateSchema,
  translateTenantValidationIssue,
} from './validation'

const TENANTS_QUERY_KEY = ['admin', 'tenants'] as const

type NewBeneficiaryRow = {
  key: number
  type: string
  code: string
  ratio: string
}

let nextBeneficiaryKey = 1

function newBeneficiaryRow(): NewBeneficiaryRow {
  return {
    key: nextBeneficiaryKey++,
    type: 'platform',
    code: '',
    ratio: '0',
  }
}

function toBps(value: string | undefined): number {
  const parsed = Number(value ?? 0)
  return Number.isFinite(parsed) ? parsed : 0
}

function tenantStatusLabel(t: (key: string) => string, status: number): string {
  return status === 1 ? t('Enabled') : t('Disabled')
}

function tenantAddress(tenant: Tenant): string {
  const path = tenant.type === 'platform' ? '' : `/${tenant.code}`
  if (typeof window === 'undefined') return path || '/'
  return `${window.location.origin}${path}`
}

const PLATFORM_BRAND_KEYS = [
  'brand.platform_name',
  'brand.logo_url',
  'brand.docs_link',
  'brand.footer_html',
  'brand.about',
  'brand.home_page_content',
  'brand.user_agreement',
  'brand.privacy_policy',
] as const

function PlatformBrandField(props: {
  id: string
  label: string
  value: string
  onChange: (value: string) => void
  multiline?: boolean
  rows?: number
  placeholder?: string
}) {
  return (
    <div className='space-y-1'>
      <Label htmlFor={props.id}>{props.label}</Label>
      {props.multiline ? (
        <Textarea
          id={props.id}
          rows={props.rows ?? 4}
          placeholder={props.placeholder}
          value={props.value}
          onChange={(event) => props.onChange(event.target.value)}
        />
      ) : (
        <Input
          id={props.id}
          placeholder={props.placeholder}
          value={props.value}
          onChange={(event) => props.onChange(event.target.value)}
        />
      )}
    </div>
  )
}


type CreateFormState = {
  code: string
  type: 'distributor' | 'compute_center'
  name: string
  platform_name: string
  logo_url: string
  prefix: string
  root_domain: string
  site_host: string
  api_host: string
}

const emptyCreateForm: CreateFormState = {
  code: '',
  type: 'distributor',
  name: '',
  platform_name: '',
  logo_url: '',
  prefix: '',
  root_domain: '',
  site_host: '',
  api_host: '',
}

export function Tenants() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [selectedId, setSelectedId] = useState<number | null>(null)
  const [createOpen, setCreateOpen] = useState(false)
  const [createForm, setCreateForm] = useState<CreateFormState>(emptyCreateForm)
  const [createError, setCreateError] = useState('')
  const [editName, setEditName] = useState('')
  const [editPlatformName, setEditPlatformName] = useState('')
  const [editLogoUrl, setEditLogoUrl] = useState('')
  const [platformBrand, setPlatformBrand] = useState<Record<string, string>>({})
  const [platformBrandError, setPlatformBrandError] = useState('')
  const [email, setEmail] = useState('')
  const [emailError, setEmailError] = useState('')
  const [invitation, setInvitation] =
    useState<TenantOwnerInvitationResult | null>(null)
  const [ownerUsername, setOwnerUsername] = useState('')
  const [ownerPassword, setOwnerPassword] = useState('')
  const [ownerError, setOwnerError] = useState('')
  const [assignUserId, setAssignUserId] = useState('')
  const [pendingDelete, setPendingDelete] = useState<Tenant | null>(null)
  const [ratios, setRatios] = useState<Record<number, string>>({})
  const [newBeneficiaries, setNewBeneficiaries] = useState<
    NewBeneficiaryRow[]
  >([])

  const tenantsQuery = useQuery({
    queryKey: TENANTS_QUERY_KEY,
    queryFn: listTenants,
  })

  const detailQuery = useQuery({
    queryKey: ['admin', 'tenants', selectedId],
    queryFn: () => getTenantDetail(selectedId as number),
    enabled: selectedId !== null,
  })

  const detail = detailQuery.data
  const tenants = tenantsQuery.data ?? []
  const detailTenantId = detail?.tenant.id ?? null
  const isPlatformTenant = detail?.tenant.type === 'platform'

  const platformBrandQuery = useQuery({
    queryKey: ['admin', 'tenants', detailTenantId, 'brand'],
    queryFn: () => getPlatformTenantBrand(detailTenantId as number),
    enabled: isPlatformTenant && detailTenantId !== null,
  })
  const existingBeneficiaryIds = (detail?.default_rule?.beneficiaries ?? [])
    .map((beneficiary) => beneficiary.id)
    .join(',')
  const existingBeneficiaryCount =
    detail?.default_rule?.beneficiaries?.length ?? 0

  useEffect(() => {
    if (!detail) return
    setEditName(detail.tenant.name)
    setEditPlatformName(detail.tenant.platform_name)
    setEditLogoUrl(detail.tenant.logo_url)
    const nextRatios: Record<number, string> = {}
    for (const beneficiary of detail.default_rule?.beneficiaries ?? []) {
      const existing = detail.default_rule?.items?.find(
        (item) => item.beneficiary_id === beneficiary.id
      )
      nextRatios[beneficiary.id] = existing ? String(existing.ratio_bps) : '0'
    }
    setRatios(nextRatios)
  }, [detail])

  useEffect(() => {
    if (detail?.tenant.type !== 'platform') return
    const values = platformBrandQuery.data?.values ?? {}
    const next: Record<string, string> = {}
    for (const key of PLATFORM_BRAND_KEYS) {
      const value = values[key]
      next[key] = typeof value === 'string' ? value : ''
    }
    setPlatformBrand(next)
  }, [detail?.tenant.id, detail?.tenant.type, platformBrandQuery.data])

  useEffect(() => {
    if (detailTenantId === null) return
    setNewBeneficiaries((prev) => {
      if (existingBeneficiaryCount > 0) {
        return prev.length === 0 ? prev : []
      }
      return prev.length > 0 ? prev : [newBeneficiaryRow()]
    })
  }, [detailTenantId, existingBeneficiaryIds, existingBeneficiaryCount])

  const refreshAll = async (id?: number | null) => {
    await queryClient.invalidateQueries({ queryKey: TENANTS_QUERY_KEY })
    if (id) {
      await queryClient.invalidateQueries({
        queryKey: ['admin', 'tenants', id],
      })
    }
  }

  const [pending, setPending] = useState(false)
  const runAction = async <T,>(fn: () => Promise<T>): Promise<T> => {
    setPending(true)
    try {
      return await fn()
    } catch (error) {
      handleServerError(error, t('Action failed'))
      throw error
    } finally {
      setPending(false)
    }
  }

  const settlementSum = useMemo(() => {
    let sum = 0
    for (const beneficiary of detail?.default_rule?.beneficiaries ?? []) {
      sum += toBps(ratios[beneficiary.id])
    }
    for (const row of newBeneficiaries) {
      sum += toBps(row.ratio)
    }
    return sum
  }, [detail?.default_rule?.beneficiaries, ratios, newBeneficiaries])

  const handleSelect = (id: number) => {
    setSelectedId(id)
    setInvitation(null)
    setEmail('')
    setEmailError('')
    setOwnerUsername('')
    setOwnerPassword('')
    setOwnerError('')
    setRatios({})
    setNewBeneficiaries([])
    setAssignUserId('')
    setPlatformBrand({})
    setPlatformBrandError('')
  }

  const addNewBeneficiary = () => {
    setNewBeneficiaries((prev) => [...prev, newBeneficiaryRow()])
  }

  const updateNewBeneficiary = (
    key: number,
    patch: Partial<NewBeneficiaryRow>
  ) => {
    setNewBeneficiaries((prev) =>
      prev.map((row) => (row.key === key ? { ...row, ...patch } : row))
    )
  }

  const removeNewBeneficiary = (key: number) => {
    setNewBeneficiaries((prev) => prev.filter((row) => row.key !== key))
  }

  const handleCreate = async () => {
    const parsed = tenantCreateSchema.safeParse(createForm)
    if (!parsed.success) {
      setCreateError(translateTenantValidationIssue(parsed.error.issues[0], t))
      return
    }
    setCreateError('')
    try {
      const created = await runAction(() => createTenant(parsed.data))
      setCreateOpen(false)
      setCreateForm(emptyCreateForm)
      await refreshAll(created.tenant.id)
      toast.success(t('Tenant created'))
      handleSelect(created.tenant.id)
    } catch {
      /* handled by mutation */
    }
  }

  const handleUpdate = async () => {
    if (!detail) return
    const payload: {
      name: string
      platform_name?: string
      logo_url?: string
    } = { name: editName }
    if (detail.tenant.type !== 'platform') {
      payload.platform_name = editPlatformName
      payload.logo_url = editLogoUrl
    }
    try {
      await runAction(() => updateTenant(detail.tenant.id, payload))
      await refreshAll(detail.tenant.id)
      toast.success(t('Tenant updated'))
    } catch {
      /* handled */
    }
  }

  const updatePlatformBrandField = (key: string, value: string) => {
    setPlatformBrand((prev) => ({ ...prev, [key]: value }))
  }

  const handleSavePlatformBrand = async () => {
    if (!detail) return
    const platformName = (platformBrand['brand.platform_name'] ?? '').trim()
    if (platformName === '') {
      setPlatformBrandError(t('Platform name is required'))
      return
    }
    setPlatformBrandError('')
    const payload: TenantSettingValues = {}
    for (const key of PLATFORM_BRAND_KEYS) {
      payload[key] =
        key === 'brand.platform_name'
          ? platformName
          : (platformBrand[key] ?? '')
    }
    try {
      await runAction(() =>
        updatePlatformTenantBrand(detail.tenant.id, payload)
      )
      await queryClient.invalidateQueries({
        queryKey: ['admin', 'tenants', detail.tenant.id, 'brand'],
      })
      await refreshAll(detail.tenant.id)
      try {
        if (typeof window !== 'undefined') {
          window.localStorage.removeItem(STATUS_STORAGE_KEY)
        }
      } catch {
        /* storage may be unavailable */
      }
      await queryClient.invalidateQueries({ queryKey: STATUS_QUERY_KEY })
      await queryClient.fetchQuery(statusQueryOptions)
      toast.success(t('Tenant updated'))
    } catch {
      /* handled */
    }
  }

  const handleToggle = async () => {
    if (!detail) return
    const id = detail.tenant.id
    try {
      await runAction(() =>
        detail.tenant.status === 1 ? disableTenant(id) : enableTenant(id)
      )
      await refreshAll(id)
      toast.success(t('Tenant updated'))
    } catch {
      /* handled */
    }
  }

  const handleDelete = async () => {
    if (!pendingDelete) return
    try {
      await runAction(() => softDeleteTenant(pendingDelete.id))
      setPendingDelete(null)
      setSelectedId(null)
      await refreshAll()
      toast.success(t('Tenant deleted'))
    } catch {
      /* handled */
    }
  }

  const handleCreateInvitation = async () => {
    if (!detail) return
    const parsed = ownerInvitationEmailSchema.safeParse(email)
    if (!parsed.success) {
      setEmailError(translateTenantValidationIssue(parsed.error.issues[0], t))
      return
    }
    setEmailError('')
    try {
      const result = await runAction(() =>
        createOwnerInvitation(detail.tenant.id, parsed.data)
      )
      setInvitation(result as TenantOwnerInvitationResult)
      toast.success(t('Invitation created'))
      await refreshAll(detail.tenant.id)
    } catch {
      /* handled */
    }
  }

  const handleCreateOwnerAccount = async () => {
    if (!detail) return
    const usernameParsed = ownerAccountUsernameSchema.safeParse(ownerUsername)
    if (!usernameParsed.success) {
      setOwnerError(translateTenantValidationIssue(usernameParsed.error.issues[0], t))
      return
    }
    const passwordParsed = ownerActivationPasswordSchema.safeParse(ownerPassword)
    if (!passwordParsed.success) {
      setOwnerError(translateTenantValidationIssue(passwordParsed.error.issues[0], t))
      return
    }
    setOwnerError('')
    try {
      await runAction(() =>
        createTenantOwner(detail.tenant.id, {
          username: usernameParsed.data,
          password: ownerPassword,
        })
      )
      setOwnerUsername('')
      setOwnerPassword('')
      await refreshAll(detail.tenant.id)
      toast.success(t('Owner account created'))
    } catch {
      /* handled */
    }
  }

  const handleReissueInvitation = async () => {
    if (!detail) return
    try {
      const result = await runAction(() =>
        reissueOwnerInvitation(detail.tenant.id)
      )
      setInvitation(result as TenantOwnerInvitationResult)
      toast.success(t('Invitation reissued'))
    } catch {
      /* handled */
    }
  }

  const handleRevokeInvitation = async () => {
    if (!detail) return
    try {
      await runAction(() => revokeOwnerInvitation(detail.tenant.id))
      setInvitation(null)
      toast.success(t('Invitation revoked'))
    } catch {
      /* handled */
    }
  }

  const handleAssignOwner = async () => {
    if (!detail) return
    const userId = Number(assignUserId)
    if (!Number.isInteger(userId) || userId <= 0) return
    try {
      await runAction(() => assignTenantOwner(detail.tenant.id, userId))
      setAssignUserId('')
      await refreshAll(detail.tenant.id)
      toast.success(t('Owner assigned'))
    } catch {
      /* handled */
    }
  }

  const handleRemoveOwner = async (userId: number) => {
    if (!detail) return
    try {
      await runAction(() => removeTenantOwner(detail.tenant.id, userId))
      await refreshAll(detail.tenant.id)
      toast.success(t('Owner removed'))
    } catch {
      /* handled */
    }
  }

  const handleSaveSettlementRule = async () => {
    if (!detail) return
    const beneficiaries = detail.default_rule?.beneficiaries ?? []
    const items: SettlementRuleItemPayload[] = beneficiaries.map(
      (beneficiary) => ({
        beneficiary_id: beneficiary.id,
        ratio_bps: toBps(ratios[beneficiary.id]),
      })
    )
    for (const row of newBeneficiaries) {
      const code = row.code.trim()
      const ratio = toBps(row.ratio)
      if (code === '' && ratio === 0) continue
      items.push({ type: row.type, code, ratio_bps: ratio })
    }
    const parsed = settlementRuleSchema.safeParse({ items })
    if (!parsed.success) {
      toast.error(translateTenantValidationIssue(parsed.error.issues[0], t))
      return
    }
    try {
      await runAction(() =>
        upsertSettlementRule(detail.tenant.id, { items: parsed.data.items })
      )
      await refreshAll(detail.tenant.id)
      toast.success(t('Settlement rule saved'))
    } catch {
      /* handled */
    }
  }

  let listBody
  if (tenantsQuery.isLoading) {
    listBody = (
      <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
    )
  } else if (tenants.length === 0) {
    listBody = <p className='text-muted-foreground text-sm'>{t('No tenants')}</p>
  } else {
    listBody =                 tenants.map((tenant) => (
      <button
                    key={tenant.id}
                    type='button'
                    onClick={() => handleSelect(tenant.id)}
                    className={`hover:bg-muted flex w-full items-start justify-between rounded-md border px-3 py-2 text-left transition-colors ${
                      selectedId === tenant.id ? 'bg-muted border-primary' : ''
                    }`}
                  >
                    <span className='min-w-0'>
                      <span className='block truncate font-medium'>
                        {tenant.name}
                      </span>
                      <span className='text-muted-foreground block truncate text-xs'>
                        {tenant.code} · {tenantTypeLabel(t, tenant.type)}
                      </span>
                    </span>
                    <Badge variant={tenant.status === 1 ? 'default' : 'secondary'}>
                      {tenantStatusLabel(t, tenant.status)}
                    </Badge>
                  </button>
    ))
  }

  let detailBody
  if (!selectedId) {
    detailBody = (
      <Card>
        <CardContent className='text-muted-foreground py-8 text-center text-sm'>
          {t('Select a tenant to manage it.')}
        </CardContent>
      </Card>
    )
  } else if (detailQuery.isLoading) {
    detailBody = (
      <Card>
        <CardContent className='text-muted-foreground py-8 text-center text-sm'>
          {t('Loading...')}
        </CardContent>
      </Card>
    )
  } else if (!detail) {
    detailBody = (
      <Card>
        <CardContent className='text-muted-foreground py-8 text-center text-sm'>
          {t('Failed to load tenant details')}
        </CardContent>
      </Card>
    )
  } else {
    detailBody = (
      <>
                <Card>
                  <CardHeader className='flex flex-row items-center justify-between gap-2'>
                    <CardTitle>
                      {detail.tenant.name}{' '}
                      <Badge variant='outline'>{detail.tenant.code}</Badge>
                    </CardTitle>
                    <div className='flex flex-wrap gap-2'>
                      <Button
                        size='sm'
                        variant='outline'
                        onClick={handleToggle}
                        disabled={pending || detail.tenant.type === 'platform'}
                      >
                        {detail.tenant.status === 1
                          ? t('Disable')
                          : t('Enable')}
                      </Button>
                      <Button
                        size='sm'
                        variant='destructive'
                        onClick={() => setPendingDelete(detail.tenant)}
                        disabled={pending || detail.tenant.type === 'platform'}
                      >
                        {t('Delete')}
                      </Button>
                    </div>
                  </CardHeader>
                  <CardContent className='space-y-3'>
                    {detail.tenant.status !== 1 && (
                      <p className='text-muted-foreground text-xs'>
                        {t(
                          'Enable requires at least one activated owner and a valid default settlement rule totaling 10000 bps.'
                        )}
                      </p>
                    )}
                    <div className='grid gap-3 sm:grid-cols-2'>
                      <div className='space-y-1'>
                        <Label>{t('Name')}</Label>
                        <Input
                          value={editName}
                          onChange={(event) => setEditName(event.target.value)}
                        />
                      </div>
                      {detail.tenant.type !== 'platform' && (
                        <>
                          <div className='space-y-1'>
                            <Label>{t('Platform Name')}</Label>
                            <Input
                              value={editPlatformName}
                              onChange={(event) =>
                                setEditPlatformName(event.target.value)
                              }
                            />
                          </div>
                          <div className='space-y-1'>
                            <Label>{t('Logo URL')}</Label>
                            <Input
                              value={editLogoUrl}
                              onChange={(event) =>
                                setEditLogoUrl(event.target.value)
                              }
                            />
                          </div>
                        </>
                      )}
                      <div className='space-y-1'>
                        <Label>{t('Type')}</Label>
                        <div className='text-sm'>
                          {tenantTypeLabel(t, detail.tenant.type)}
                        </div>
                      </div>
                    </div>
                    <Button
                      size='sm'
                      onClick={handleUpdate}
                      disabled={pending}
                    >
                      {t('Save')}
                    </Button>
                  </CardContent>
                </Card>

                {detail.tenant.type === 'platform' && (
                  <Card>
                    <CardHeader>
                      <CardTitle>{t('Platform Brand')}</CardTitle>
                    </CardHeader>
                    <CardContent className='space-y-4'>
                      {platformBrandQuery.isLoading ? (
                        <p className='text-muted-foreground text-sm'>
                          {t('Loading...')}
                        </p>
                      ) : (
                        <>
                          <p className='text-muted-foreground text-sm'>
                            {t(
                              'Configure the platform name, logo, footer, about page, home page, docs link, user agreement, and privacy policy. Platform content supports HTML, iframe pages, and external URLs; other tenants are limited to filtered Markdown.'
                            )}
                          </p>
                          <p className='text-muted-foreground text-sm'>
                            {t(
                              'Leave fields empty to hide or disable that item. Saving an empty value does not restore the previous global setting.'
                            )}
                          </p>
                          <PlatformBrandField
                            id='platform-brand-name'
                            label={tenantSettingLabel(t, 'brand.platform_name')}
                            value={platformBrand['brand.platform_name'] ?? ''}
                            onChange={(value) =>
                              updatePlatformBrandField(
                                'brand.platform_name',
                                value
                              )
                            }
                          />
                          <PlatformBrandField
                            id='platform-brand-logo'
                            label={tenantSettingLabel(t, 'brand.logo_url')}
                            value={platformBrand['brand.logo_url'] ?? ''}
                            placeholder={t('https://example.com/logo.png')}
                            onChange={(value) =>
                              updatePlatformBrandField('brand.logo_url', value)
                            }
                          />
                          <PlatformBrandField
                            id='platform-brand-docs'
                            label={tenantSettingLabel(t, 'brand.docs_link')}
                            value={platformBrand['brand.docs_link'] ?? ''}
                            placeholder={t('https://docs.example.com')}
                            onChange={(value) =>
                              updatePlatformBrandField('brand.docs_link', value)
                            }
                          />
                          <PlatformBrandField
                            id='platform-brand-footer'
                            label={tenantSettingLabel(t, 'brand.footer_html')}
                            value={platformBrand['brand.footer_html'] ?? ''}
                            multiline
                            placeholder={t(
                              '© 2025 Your Company. All rights reserved.'
                            )}
                            onChange={(value) =>
                              updatePlatformBrandField(
                                'brand.footer_html',
                                value
                              )
                            }
                          />
                          <PlatformBrandField
                            id='platform-brand-about'
                            label={tenantSettingLabel(t, 'brand.about')}
                            value={platformBrand['brand.about'] ?? ''}
                            multiline
                            placeholder={t(
                              'Enter HTML code (e.g., <p>About us...</p>) or a URL (e.g., https://example.com) to embed as iframe'
                            )}
                            onChange={(value) =>
                              updatePlatformBrandField('brand.about', value)
                            }
                          />
                          <PlatformBrandField
                            id='platform-brand-home'
                            label={tenantSettingLabel(
                              t,
                              'brand.home_page_content'
                            )}
                            value={
                              platformBrand['brand.home_page_content'] ?? ''
                            }
                            multiline
                            rows={6}
                            placeholder={t('Welcome to our New API...')}
                            onChange={(value) =>
                              updatePlatformBrandField(
                                'brand.home_page_content',
                                value
                              )
                            }
                          />
                          <PlatformBrandField
                            id='platform-brand-user-agreement'
                            label={tenantSettingLabel(
                              t,
                              'brand.user_agreement'
                            )}
                            value={
                              platformBrand['brand.user_agreement'] ?? ''
                            }
                            multiline
                            rows={6}
                            placeholder={t(
                              'Provide Markdown, HTML, or an external URL for the user agreement'
                            )}
                            onChange={(value) =>
                              updatePlatformBrandField(
                                'brand.user_agreement',
                                value
                              )
                            }
                          />
                          <PlatformBrandField
                            id='platform-brand-privacy-policy'
                            label={tenantSettingLabel(
                              t,
                              'brand.privacy_policy'
                            )}
                            value={
                              platformBrand['brand.privacy_policy'] ?? ''
                            }
                            multiline
                            rows={6}
                            placeholder={t(
                              'Provide Markdown, HTML, or an external URL for the privacy policy'
                            )}
                            onChange={(value) =>
                              updatePlatformBrandField(
                                'brand.privacy_policy',
                                value
                              )
                            }
                          />
                          {platformBrandError && (
                            <p className='text-destructive text-sm'>
                              {platformBrandError}
                            </p>
                          )}
                          <Button
                            size='sm'
                            onClick={handleSavePlatformBrand}
                            disabled={pending}
                          >
                            {t('Save')}
                          </Button>
                        </>
                      )}
                    </CardContent>
                  </Card>
                )}

                <Card>
                  <CardHeader>
                    <CardTitle>{t('Tenant address')}</CardTitle>
                  </CardHeader>
                  <CardContent className='space-y-2'>
                    <code className='block text-sm break-all'>
                      {tenantAddress(detail.tenant)}
                    </code>
                    <p className='text-muted-foreground text-xs'>
                      {detail.tenant.type === 'platform'
                        ? t('Platform is served at the root address.')
                        : t(
                            'Tenants are reached by URL path. Domains are disabled in the first release.'
                          )}
                    </p>
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader>
                    <CardTitle>{t('Owner Invitation')}</CardTitle>
                  </CardHeader>
                  <CardContent className='space-y-3'>
                    <div className='flex flex-wrap gap-2'>
                      <Input
                        className='w-64'
                        placeholder={t('Owner email')}
                        value={email}
                        onChange={(event) => setEmail(event.target.value)}
                      />
                      <Button
                        size='sm'
                        onClick={handleCreateInvitation}
                        disabled={pending}
                      >
                        {t('Create invitation')}
                      </Button>
                      <Button
                        size='sm'
                        variant='outline'
                        onClick={handleReissueInvitation}
                        disabled={pending}
                      >
                        {t('Reissue invitation')}
                      </Button>
                      <Button
                        size='sm'
                        variant='destructive'
                        onClick={handleRevokeInvitation}
                        disabled={pending}
                      >
                        {t('Revoke invitation')}
                      </Button>
                    </div>
                    {emailError && (
                      <p className='text-destructive text-sm'>{emailError}</p>
                    )}
                    {invitation && (
                      <div className='bg-muted space-y-1 rounded-md p-3 text-sm'>
                        <div>
                          {t('Invitation link')}:{' '}
                          <code className='break-all'>
                            {invitation.site_origin}
                            {invitation.activation_path}
                          </code>
                        </div>
                        <div>
                          {t('Email')}: {invitation.invitation.normalized_email}
                        </div>
                        <Button
                          size='sm'
                          variant='outline'
                          onClick={() => {
                            void navigator.clipboard?.writeText(
                              `${invitation.site_origin}${invitation.activation_path}`
                            )
                            toast.success(t('Copied'))
                          }}
                        >
                          {t('Copy link')}
                        </Button>
                      </div>
                    )}
                    <div className='space-y-2'>
                      <Label>{t('Owners')}</Label>
                      {(detail.members ?? []).filter((member) => member.role === 'owner').length === 0 ? (
                        <p className='text-muted-foreground text-sm'>
                          {t('No owner yet')}
                        </p>
                      ) : (
                        (detail.members ?? [])
                          .filter((member) => member.role === 'owner')
                          .map((member) => (
                            <div
                              key={member.id}
                              className='flex items-center justify-between gap-2 rounded-md border px-3 py-2 text-sm'
                            >
                              <span>
                                {member.username
                                  ? `${member.username} · `
                                  : ''}
                                {t('User ID')}: {member.user_id}
                              </span>
                              <Button
                                size='sm'
                                variant='destructive'
                                onClick={() => handleRemoveOwner(member.user_id)}
                                disabled={pending}
                              >
                                {t('Remove')}
                              </Button>
                            </div>
                          ))
                      )}
                      <div className='flex gap-2'>
                        <Input
                          className='w-40'
                          placeholder={t('User ID')}
                          value={assignUserId}
                          onChange={(event) => setAssignUserId(event.target.value)}
                        />
                        <Button
                          size='sm'
                          variant='outline'
                          onClick={handleAssignOwner}
                          disabled={pending || !assignUserId.trim()}
                        >
                          {t('Assign Owner')}
                        </Button>
                      </div>
                    </div>
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader>
                    <CardTitle>{t('Create Owner Account')}</CardTitle>
                  </CardHeader>
                  <CardContent className='space-y-3'>
                    <p className='text-muted-foreground text-sm'>
                      {t(
                        'Create an owner account with a username and password. The owner can bind an email after signing in.'
                      )}
                    </p>
                    <div className='flex flex-wrap gap-2'>
                      <Input
                        className='w-48'
                        placeholder={t('Owner username')}
                        value={ownerUsername}
                        onChange={(event) => setOwnerUsername(event.target.value)}
                      />
                      <Input
                        className='w-48'
                        type='password'
                        autoComplete='new-password'
                        placeholder={t('Owner password')}
                        value={ownerPassword}
                        onChange={(event) => setOwnerPassword(event.target.value)}
                      />
                      <Button
                        size='sm'
                        onClick={handleCreateOwnerAccount}
                        disabled={
                          pending ||
                          !ownerUsername.trim() ||
                          !ownerPassword
                        }
                      >
                        {t('Create owner')}
                      </Button>
                    </div>
                    {ownerError && (
                      <p className='text-destructive text-sm'>{ownerError}</p>
                    )}
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader>
                    <CardTitle>{t('Default Settlement Rule')}</CardTitle>
                  </CardHeader>
                  <CardContent className='space-y-3'>
                    {(detail.default_rule?.beneficiaries ?? []).map(
                      (beneficiary) => (
                        <div
                          key={`existing-${beneficiary.id}`}
                          className='flex items-center justify-between gap-3'
                        >
                          <span className='min-w-0 truncate text-sm'>
                            {beneficiaryTypeLabel(t, beneficiary.type)} ·{' '}
                            {beneficiary.code}
                          </span>
                          <Input
                            className='h-8 w-28'
                            type='number'
                            min={0}
                            max={10000}
                            aria-label={`${t('Ratio (bps)')} ${beneficiary.code}`}
                            value={ratios[beneficiary.id] ?? '0'}
                            onChange={(event) =>
                              setRatios((prev) => ({
                                ...prev,
                                [beneficiary.id]: event.target.value,
                              }))
                            }
                          />
                        </div>
                      )
                    )}
                    {newBeneficiaries.map((row) => (
                      <div
                        key={`new-${row.key}`}
                        className='flex flex-wrap items-center gap-2'
                      >
                        <Select
                          value={row.type}
                          onValueChange={(value) =>
                            updateNewBeneficiary(row.key, {
                              type: value ?? 'platform',
                            })
                          }
                        >
                          <SelectTrigger
                            className='h-8 w-36'
                            aria-label={t('Beneficiary type')}
                          >
                            <SelectValue>
                              {beneficiaryTypeLabel(t, row.type)}
                            </SelectValue>
                          </SelectTrigger>
                          <SelectContent>
                            <SelectItem value='platform'>
                              {t('Platform')}
                            </SelectItem>
                            <SelectItem value='distributor'>
                              {t('Distributor')}
                            </SelectItem>
                            <SelectItem value='compute_center'>
                              {t('Compute Center')}
                            </SelectItem>
                            <SelectItem value='investor'>
                              {t('Investor')}
                            </SelectItem>
                          </SelectContent>
                        </Select>
                        <Input
                          className='h-8 min-w-0 flex-1'
                          aria-label={t('Beneficiary code')}
                          placeholder={t('Code (identifier)')}
                          value={row.code}
                          onChange={(event) =>
                            updateNewBeneficiary(row.key, {
                              code: event.target.value,
                            })
                          }
                        />
                        <Input
                          className='h-8 w-24'
                          type='number'
                          min={0}
                          max={10000}
                          aria-label={t('Ratio (bps)')}
                          value={row.ratio}
                          onChange={(event) =>
                            updateNewBeneficiary(row.key, {
                              ratio: event.target.value,
                            })
                          }
                        />
                        <Button
                          size='sm'
                          variant='outline'
                          onClick={() => removeNewBeneficiary(row.key)}
                        >
                          {t('Remove')}
                        </Button>
                      </div>
                    ))}
                    <div className='flex items-center justify-between gap-2'>
                      <Button
                        size='sm'
                        variant='outline'
                        onClick={addNewBeneficiary}
                      >
                        {t('Add beneficiary')}
                      </Button>
                      <span className='text-muted-foreground text-xs'>
                        {t('Ratio total')}: {settlementSum} / 10000
                      </span>
                    </div>
                    <Button
                      size='sm'
                      onClick={handleSaveSettlementRule}
                      disabled={pending}
                    >
                      {t('Save settlement rule')}
                    </Button>
                  </CardContent>
                </Card>
      </>
    )
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Tenants')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button size='sm' onClick={() => setCreateOpen(true)}>
          {t('Create Tenant')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='grid gap-4 lg:grid-cols-[minmax(0,22rem)_minmax(0,1fr)]'>
          <Card>
            <CardHeader>
              <CardTitle>{t('Tenant List')}</CardTitle>
            </CardHeader>
            <CardContent className='space-y-2'>{listBody}</CardContent>
          </Card>

          <div className='space-y-4'>{detailBody}</div>
        </div>

        {createOpen && (
          <div className='bg-background/80 fixed inset-0 z-50 flex items-center justify-center p-4'>
            <Card className='max-h-[90vh] w-full max-w-2xl overflow-y-auto'>
              <CardHeader>
                <CardTitle>{t('Create Tenant')}</CardTitle>
              </CardHeader>
              <CardContent className='space-y-3'>
                <div className='grid gap-3 sm:grid-cols-2'>
                  <div className='space-y-1'>
                    <Label>{t('Tenant Code')}</Label>
                    <Input
                      value={createForm.code}
                      onChange={(event) =>
                        setCreateForm((prev) => ({
                          ...prev,
                          code: event.target.value,
                        }))
                      }
                    />
                  </div>
                  <div className='space-y-1'>
                    <Label>{t('Type')}</Label>
                    <Select
                      value={createForm.type}
                      onValueChange={(value) =>
                        setCreateForm((prev) => ({
                          ...prev,
                          type: value as 'distributor' | 'compute_center',
                        }))
                      }
                    >
                      <SelectTrigger className='w-full'>
                        <SelectValue>
                          {tenantTypeLabel(t, createForm.type)}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value='distributor'>
                          {t('Distributor')}
                        </SelectItem>
                        <SelectItem value='compute_center'>
                          {t('Compute Center')}
                        </SelectItem>
                      </SelectContent>
                    </Select>
                  </div>
                  <div className='space-y-1'>
                    <Label>{t('Name')}</Label>
                    <Input
                      value={createForm.name}
                      onChange={(event) =>
                        setCreateForm((prev) => ({
                          ...prev,
                          name: event.target.value,
                        }))
                      }
                    />
                  </div>
                  <div className='space-y-1'>
                    <Label>{t('Platform Name')}</Label>
                    <Input
                      value={createForm.platform_name}
                      onChange={(event) =>
                        setCreateForm((prev) => ({
                          ...prev,
                          platform_name: event.target.value,
                        }))
                      }
                    />
                  </div>
                  <div className='space-y-1'>
                    <Label>{t('Logo URL')}</Label>
                    <Input
                      value={createForm.logo_url}
                      onChange={(event) =>
                        setCreateForm((prev) => ({
                          ...prev,
                          logo_url: event.target.value,
                        }))
                      }
                    />
                  </div>
                </div>
                {createError && (
                  <p className='text-destructive text-sm'>{createError}</p>
                )}
                <div className='flex justify-end gap-2'>
                  <Button
                    variant='outline'
                    onClick={() => {
                      setCreateOpen(false)
                      setCreateError('')
                    }}
                  >
                    {t('Cancel')}
                  </Button>
                  <Button onClick={handleCreate} disabled={pending}>
                    {t('Create')}
                  </Button>
                </div>
              </CardContent>
            </Card>
          </div>
        )}

        <ConfirmDialog
          open={pendingDelete !== null}
          onOpenChange={(open) => !open && setPendingDelete(null)}
          title={t('Delete tenant')}
          desc={t(
            'Soft-delete this tenant and retire all of its domains? This cannot be undone.'
          )}
          destructive
          confirmText={t('Delete')}
          isLoading={pending}
          handleConfirm={handleDelete}
        />

      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
