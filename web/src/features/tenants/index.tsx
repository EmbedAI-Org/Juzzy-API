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
import { handleServerError } from '@/lib/handle-server-error'

import {
  assignTenantOwner,
  beginDomainVerification,
  bindTenantDomain,
  confirmDomainVerification,
  createOwnerInvitation,
  createTenant,
  createTenantOwner,
  disableTenant,
  enableTenant,
  getTenantDetail,
  listTenants,
  reissueOwnerInvitation,
  releaseTenantDomain,
  removeTenantOwner,
  revokeOwnerInvitation,
  softDeleteTenant,
  transferTenantDomain,
  updateTenant,
  upsertSettlementRule,
} from './api'
import type {
  DomainVerificationChallenge,
  SettlementRuleItemPayload,
  Tenant,
  TenantDomain,
  TenantOwnerInvitationResult,
} from './types'
import {
  domainPurposeLabel,
  domainStatusLabel,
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

function domainStatusVariant(
  status: string
): 'default' | 'secondary' | 'destructive' | 'outline' {
  switch (status) {
    case 'active':
      return 'default'
    case 'pending':
      return 'secondary'
    case 'grace':
      return 'outline'
    case 'retired':
    case 'released':
      return 'destructive'
    default:
      return 'outline'
  }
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
  const [email, setEmail] = useState('')
  const [emailError, setEmailError] = useState('')
  const [invitation, setInvitation] =
    useState<TenantOwnerInvitationResult | null>(null)
  const [ownerUsername, setOwnerUsername] = useState('')
  const [ownerPassword, setOwnerPassword] = useState('')
  const [ownerError, setOwnerError] = useState('')
  const [domainPurpose, setDomainPurpose] = useState<'site' | 'api'>('site')
  const [domainHost, setDomainHost] = useState('')
  const [domainOrigin, setDomainOrigin] = useState('')
  const [challenge, setChallenge] = useState<DomainVerificationChallenge | null>(
    null
  )
  const [verifyToken, setVerifyToken] = useState('')
  const [transferFrom, setTransferFrom] = useState('')
  const [transferReason, setTransferReason] = useState('')
  const [transferRef, setTransferRef] = useState('')
  const [assignUserId, setAssignUserId] = useState('')
  const [pendingDelete, setPendingDelete] = useState<Tenant | null>(null)
  const [pendingPlatformDomain, setPendingPlatformDomain] = useState<{
    host: string
    origin: string
  } | null>(null)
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
    setChallenge(null)
    setVerifyToken('')
    setInvitation(null)
    setEmail('')
    setEmailError('')
    setOwnerUsername('')
    setOwnerPassword('')
    setOwnerError('')
    setRatios({})
    setNewBeneficiaries([])
    setAssignUserId('')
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
    try {
      await runAction(() =>
        updateTenant(detail.tenant.id, {
          name: editName,
          platform_name: editPlatformName,
          logo_url: editLogoUrl,
        })
      )
      await refreshAll(detail.tenant.id)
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

  const executeBindDomain = async () => {
    if (!detail || !domainHost.trim()) return
    try {
      await runAction(() =>
        bindTenantDomain(detail.tenant.id, {
          purpose: domainPurpose,
          host: domainHost.trim(),
          public_origin: domainOrigin.trim() || undefined,
        })
      )
      setDomainHost('')
      setDomainOrigin('')
      await refreshAll(detail.tenant.id)
      toast.success(t('Domain bound'))
    } catch {
      /* handled */
    }
  }

  const handleBindDomain = async () => {
    if (!detail || !domainHost.trim()) return
    if (detail.tenant.type === 'platform') {
      setPendingPlatformDomain({
        host: domainHost.trim(),
        origin: window.location.origin,
      })
      return
    }
    await executeBindDomain()
  }

  const handleConfirmPlatformDomain = async () => {
    setPendingPlatformDomain(null)
    await executeBindDomain()
  }

  const handleBeginVerification = async (domain: TenantDomain) => {
    if (!detail) return
    try {
      const result = await runAction(() =>
        beginDomainVerification(detail.tenant.id, domain.id)
      )
      setChallenge(result as DomainVerificationChallenge)
      setVerifyToken('')
      await refreshAll(detail.tenant.id)
    } catch {
      /* handled */
    }
  }

  const handleConfirmVerification = async (domain: TenantDomain) => {
    if (!detail || !verifyToken.trim()) return
    try {
      await runAction(() =>
        confirmDomainVerification(detail.tenant.id, domain.id, verifyToken.trim())
      )
      setChallenge(null)
      setVerifyToken('')
      await refreshAll(detail.tenant.id)
      toast.success(t('Domain verified'))
    } catch {
      /* handled */
    }
  }

  const handleReleaseDomain = async (domain: TenantDomain) => {
    if (!detail) return
    try {
      await runAction(() =>
        releaseTenantDomain(detail.tenant.id, domain.id)
      )
      await refreshAll(detail.tenant.id)
      toast.success(t('Domain released'))
    } catch {
      /* handled */
    }
  }

  const handleTransferDomain = async (domain: TenantDomain) => {
    if (!detail) return
    const fromId = Number(transferFrom)
    if (!fromId) return
    try {
      await runAction(() =>
        transferTenantDomain(detail.tenant.id, {
          from_tenant_id: fromId,
          domain_id: domain.id,
          reason: transferReason.trim() || 'transfer',
          verification_ref: transferRef.trim() || 'root-transfer',
        })
      )
      await refreshAll(detail.tenant.id)
      toast.success(t('Domain transferred'))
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
                          'Enable requires verified site and API domains, at least one activated owner, and a valid default settlement rule totaling 10000 bps.'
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
                          onChange={(event) => setEditLogoUrl(event.target.value)}
                        />
                      </div>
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

                <Card>
                  <CardHeader>
                    <CardTitle>{t('Domains')}</CardTitle>
                  </CardHeader>
                  <CardContent className='space-y-3'>
                    {detail.domains.length === 0 ? (
                      <p className='text-muted-foreground text-sm'>
                        {t('No domains bound')}
                      </p>
                    ) : (
                      detail.domains.map((domain) => (
                        <div
                          key={domain.id}
                          className='space-y-2 rounded-md border p-3'
                        >
                          <div className='flex flex-wrap items-center justify-between gap-2'>
                            <div className='min-w-0'>
                              <div className='font-medium break-all'>
                                {domain.host}
                              </div>
                              <div className='text-muted-foreground text-xs'>
                                {domainPurposeLabel(t, domain.purpose)} ·{' '}
                                {domain.public_origin}
                              </div>
                            </div>
                            <Badge variant={domainStatusVariant(domain.status)}>
                              {domainStatusLabel(t, domain.status)}
                            </Badge>
                          </div>
                          <div className='flex flex-wrap items-center gap-2'>
                            <Button
                              size='sm'
                              variant='outline'
                              onClick={() => handleBeginVerification(domain)}
                              disabled={pending}
                            >
                              {t('Begin verification')}
                            </Button>
                            <Input
                              className='h-8 w-48'
                              placeholder={t('Verification token')}
                              value={verifyToken}
                              onChange={(event) =>
                                setVerifyToken(event.target.value)
                              }
                            />
                            <Button
                              size='sm'
                              onClick={() => handleConfirmVerification(domain)}
                              disabled={pending || !verifyToken.trim()}
                            >
                              {t('Confirm verification')}
                            </Button>
                            {domain.status === 'pending' && (
                              <Button
                                size='sm'
                                variant='destructive'
                                onClick={() => handleReleaseDomain(domain)}
                                disabled={pending}
                              >
                                {t('Release')}
                              </Button>
                            )}
                          </div>
                          <div className='flex flex-wrap items-center gap-2'>
                            <Input
                              className='h-8 w-28'
                              placeholder={t('From tenant ID')}
                              value={transferFrom}
                              onChange={(event) =>
                                setTransferFrom(event.target.value)
                              }
                            />
                            <Input
                              className='h-8 w-40'
                              placeholder={t('Transfer reason')}
                              value={transferReason}
                              onChange={(event) =>
                                setTransferReason(event.target.value)
                              }
                            />
                            <Input
                              className='h-8 w-40'
                              placeholder={t('Verification reference')}
                              value={transferRef}
                              onChange={(event) =>
                                setTransferRef(event.target.value)
                              }
                            />
                            <Button
                              size='sm'
                              variant='outline'
                              onClick={() => handleTransferDomain(domain)}
                              disabled={pending}
                            >
                              {t('Transfer')}
                            </Button>
                          </div>
                        </div>
                      ))
                    )}

                    {challenge && (
                      <div className='bg-muted space-y-1 rounded-md p-3 text-sm'>
                        <div className='font-medium'>
                          {t('Verification challenge')}: {challenge.host}
                        </div>
                        <div>
                          {t('Record key')}: <code>{challenge.record_key}</code>
                        </div>
                        <div>
                          {t('Token')}: <code>{challenge.token}</code>
                        </div>
                      </div>
                    )}

                    <div className='grid gap-2 sm:grid-cols-[7rem_minmax(0,1fr)_minmax(0,1fr)_auto]'>
                      <Select
                        value={domainPurpose}
                        onValueChange={(value) =>
                          setDomainPurpose(value as 'site' | 'api')
                        }
                      >
                        <SelectTrigger>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value='site'>{t('Site')}</SelectItem>
                          <SelectItem value='api'>{t('API')}</SelectItem>
                        </SelectContent>
                      </Select>
                      <Input
                        placeholder={t('Host')}
                        value={domainHost}
                        onChange={(event) => setDomainHost(event.target.value)}
                      />
                      <Input
                        placeholder={t('Public origin (optional)')}
                        value={domainOrigin}
                        onChange={(event) => setDomainOrigin(event.target.value)}
                      />
                      <Button
                        size='sm'
                        onClick={handleBindDomain}
                        disabled={pending || !domainHost.trim()}
                      >
                        {t('Bind domain')}
                      </Button>
                    </div>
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
                            {invitation.activation_path}?token=
                            {invitation.token}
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
                              `${invitation.site_origin}${invitation.activation_path}?token=${invitation.token}`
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
                            <SelectValue />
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
                          placeholder={t('Code')}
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
                        <SelectValue />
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
                  <div className='space-y-1'>
                    <Label>{t('Prefix')}</Label>
                    <Input
                      value={createForm.prefix}
                      onChange={(event) =>
                        setCreateForm((prev) => ({
                          ...prev,
                          prefix: event.target.value,
                        }))
                      }
                    />
                  </div>
                  <div className='space-y-1'>
                    <Label>{t('Root domain')}</Label>
                    <Input
                      value={createForm.root_domain}
                      onChange={(event) =>
                        setCreateForm((prev) => ({
                          ...prev,
                          root_domain: event.target.value,
                        }))
                      }
                    />
                  </div>
                  <div className='space-y-1'>
                    <Label>{t('Site host')}</Label>
                    <Input
                      value={createForm.site_host}
                      onChange={(event) =>
                        setCreateForm((prev) => ({
                          ...prev,
                          site_host: event.target.value,
                        }))
                      }
                    />
                  </div>
                  <div className='space-y-1'>
                    <Label>{t('API host')}</Label>
                    <Input
                      value={createForm.api_host}
                      onChange={(event) =>
                        setCreateForm((prev) => ({
                          ...prev,
                          api_host: event.target.value,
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

        <ConfirmDialog
          open={pendingPlatformDomain !== null}
          onOpenChange={(open) => !open && setPendingPlatformDomain(null)}
          title={t('Confirm platform domain switch')}
          desc={
            <div className='space-y-2 text-sm'>
              <p>
                {t(
                  'Binding this platform domain can switch the active site and API addresses immediately.'
                )}
              </p>
              {pendingPlatformDomain && (
                <p>
                  {t(
                    'New host: {{host}}. Current address: {{origin}}.',
                    pendingPlatformDomain
                  )}
                </p>
              )}
              <p className='text-foreground font-medium'>
                {t(
                  'Once both platform domains take effect, the current address will stop working. Make sure the new site and API domains are ready and reachable before continuing.'
                )}
              </p>
            </div>
          }
          destructive
          confirmText={t('Confirm and bind')}
          isLoading={pending}
          handleConfirm={handleConfirmPlatformDomain}
        />
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
