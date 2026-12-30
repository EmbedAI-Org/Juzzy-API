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

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
  useComboboxAnchor,
} from '@/components/ui/combobox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { listTenants } from '@/features/tenants/api'
import type { Tenant } from '@/features/tenants/types'
import { listRootUsers, type RootUserRow } from '@/features/users/root-api'
import { useDebounce } from '@/hooks/use-debounce'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  getCompensationLimits,
  issueManualCompensation,
  listManualCompensations,
  listWalletHolds,
  reconcileWalletProjection,
  resolveWalletHold,
  updateCompensationLimits,
} from '../admin-api'

const QUOTA_PER_MINOR = 5000
const COMPENSATION_PAGE_SIZE = 10
const MAX_COMPENSATION_MINOR = Math.floor(
  Number.MAX_SAFE_INTEGER / QUOTA_PER_MINOR
)

function parseNonNegativeCnyToMinor(raw: string): number | null {
  const trimmed = raw.trim()
  if (!/^\d+(?:\.\d{1,2})?$/.test(trimmed)) {
    return null
  }
  const [yuanPart, fracPart = ''] = trimmed.split('.')
  const minor = Number(yuanPart) * 100 + Number(fracPart.padEnd(2, '0'))
  if (
    !Number.isSafeInteger(minor) ||
    minor < 0 ||
    minor > MAX_COMPENSATION_MINOR
  ) {
    return null
  }
  return minor
}

function parsePositiveCnyToMinor(raw: string): number | null {
  const minor = parseNonNegativeCnyToMinor(raw)
  return minor !== null && minor > 0 ? minor : null
}

function formatMinorAsCnyInput(minor: number): string {
  const safe = Math.max(0, Math.trunc(minor))
  const yuan = Math.floor(safe / 100)
  const fen = String(safe % 100).padStart(2, '0')
  return `${yuan}.${fen}`
}

function formatMinorAsCny(minor: number): string {
  const sign = minor < 0 ? '-' : ''
  const abs = Math.abs(Math.trunc(minor))
  const yuan = Math.floor(abs / 100)
  const fen = String(abs % 100).padStart(2, '0')
  return `${sign}¥${yuan}.${fen}`
}

function formatQuotaAsCny(quota: number): string {
  const sign = quota < 0 ? '-' : ''
  const abs = Math.abs(Math.trunc(quota))
  const minor = Math.round(abs / QUOTA_PER_MINOR)
  const yuan = Math.floor(minor / 100)
  const fen = String(minor % 100).padStart(2, '0')
  return `${sign}¥${yuan}.${fen}`
}

export function RootWalletAdmin() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const isRoot = useAuthStore(
    (state) => state.auth.user?.role === ROLE.SUPER_ADMIN
  )
  const [singleLimit, setSingleLimit] = useState('')
  const [monthlyLimit, setMonthlyLimit] = useState('')
  const [compTenant, setCompTenant] = useState('')
  const [compUser, setCompUser] = useState('')
  const [compUserOpen, setCompUserOpen] = useState(false)
  const [compUserSearch, setCompUserSearch] = useState('')
  const [selectedCompUserLabel, setSelectedCompUserLabel] = useState('')
  const [compAmountCny, setCompAmountCny] = useState('')
  const [compReason, setCompReason] = useState('')
  const [compPage, setCompPage] = useState(1)
  const [reconcileTenant, setReconcileTenant] = useState('')
  const [reconcileUser, setReconcileUser] = useState('')
  const [reconcileResult, setReconcileResult] = useState<string | null>(null)
  const [resolveTarget, setResolveTarget] = useState<number | null>(null)
  const [resolveReason, setResolveReason] = useState('')
  const [resolveNote, setResolveNote] = useState('')
  const compUserAnchor = useComboboxAnchor()
  const debouncedCompUserSearch = useDebounce(compUserSearch, 250)

  const tenantsQuery = useQuery({
    queryKey: ['admin', 'tenants'],
    queryFn: listTenants,
    enabled: isRoot,
  })
  const tenants: Tenant[] = useMemo(
    () => tenantsQuery.data ?? [],
    [tenantsQuery.data]
  )
  const tenantOptions = useMemo(
    () =>
      tenants.map((tenant) => ({
        value: String(tenant.id),
        label: `${tenant.name} (${tenant.code} #${tenant.id})`,
      })),
    [tenants]
  )

  const compUsersQuery = useQuery({
    queryKey: [
      'admin',
      'wallet',
      'compensation-users',
      compTenant,
      debouncedCompUserSearch,
    ],
    queryFn: () =>
      listRootUsers({
        tenant_id: Number(compTenant),
        keyword: debouncedCompUserSearch.trim() || undefined,
        p: 1,
        page_size: 50,
      }),
    enabled: isRoot && compTenant !== '',
  })
  const compUsers: RootUserRow[] = useMemo(
    () => compUsersQuery.data?.items ?? [],
    [compUsersQuery.data]
  )
  const selectedCompUser = useMemo(
    () => compUsers.find((u) => String(u.id) === compUser) ?? null,
    [compUsers, compUser]
  )
  const selectedCompUserDisplay = selectedCompUser
    ? `${selectedCompUser.username} (#${selectedCompUser.id})`
    : selectedCompUserLabel
  const compUserInputValue = compUserOpen
    ? compUserSearch
    : selectedCompUserDisplay

  const limitsQuery = useQuery({
    queryKey: ['admin', 'wallet', 'compensation-limits'],
    queryFn: getCompensationLimits,
    enabled: isRoot,
  })
  const compensationsQuery = useQuery({
    queryKey: ['admin', 'wallet', 'compensations', compPage],
    queryFn: () =>
      listManualCompensations({
        p: compPage,
        page_size: COMPENSATION_PAGE_SIZE,
      }),
    enabled: isRoot,
  })
  const holdsQuery = useQuery({
    queryKey: ['admin', 'wallet', 'holds'],
    queryFn: () => listWalletHolds({ p: 1, page_size: 20 }),
    enabled: isRoot,
  })

  const refresh = () =>
    queryClient.invalidateQueries({ queryKey: ['admin', 'wallet'] })

  const limitsMutation = useMutation({
    mutationFn: (payload: {
      single_limit_minor: number
      monthly_limit_minor: number
    }) => updateCompensationLimits(payload),
    onSuccess: async () => {
      toast.success(t('Saved'))
      setSingleLimit('')
      setMonthlyLimit('')
      await refresh()
    },
    onError: (error) => handleServerError(error, t('Save failed')),
  })

  const compensateMutation = useMutation({
    mutationFn: (payload: {
      tenant_id: number
      user_id: number
      quota: number
      reason: string
      idempotency_key: string
    }) => issueManualCompensation(payload),
    onSuccess: async () => {
      toast.success(t('Compensation issued'))
      setCompAmountCny('')
      setCompReason('')
      setCompPage(1)
      await refresh()
    },
    onError: (error) => handleServerError(error, t('Operation failed')),
  })

  const reconcileMutation = useMutation({
    mutationFn: (payload: { tenant_id?: number; user_id?: number }) =>
      reconcileWalletProjection(payload),
    onSuccess: async (result) => {
      setReconcileResult(
        `${t('Findings')}: ${result.total}, ${t('Newly frozen')}: ${result.frozen_count}`
      )
      await refresh()
    },
    onError: (error) => handleServerError(error, t('Operation failed')),
  })

  const resolveMutation = useMutation({
    mutationFn: (input: { id: number; reason: string; note: string }) =>
      resolveWalletHold(input.id, {
        reason: input.reason,
        adjustment_note: input.note,
      }),
    onSuccess: async () => {
      toast.success(t('Saved'))
      setResolveTarget(null)
      setResolveReason('')
      setResolveNote('')
      await refresh()
    },
    onError: (error) => handleServerError(error, t('Operation failed')),
  })

  if (!isRoot) return null

  const limits = limitsQuery.data
  const compensations = compensationsQuery.data?.items ?? []
  const compensationsTotal = compensationsQuery.data?.total ?? 0
  const compensationsTotalPages = Math.max(
    1,
    Math.ceil(compensationsTotal / COMPENSATION_PAGE_SIZE)
  )
  const holds = holdsQuery.data?.items ?? []

  return (
    <Card className='mt-4'>
      <CardHeader>
        <CardTitle>{t('Wallet administration (Root)')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-6'>
        <section className='space-y-2'>
          <div className='text-sm font-medium'>
            {t('Manual compensation limits')}
          </div>
          {limits ? (
            <p className='text-muted-foreground text-xs'>
              {t('Current limits')}: {formatMinorAsCny(limits.single_limit_minor)}{' '}
              / {formatMinorAsCny(limits.monthly_limit_minor)} ·{' '}
              {t('Used this month')}: {formatQuotaAsCny(limits.used_quota)}
            </p>
          ) : null}
          <div className='flex flex-wrap items-end gap-2'>
            <div className='space-y-1'>
              <Label>{t('Single limit (CNY)')}</Label>
              <Input
                className='w-36'
                inputMode='decimal'
                placeholder='100.00'
                value={
                  singleLimit !== ''
                    ? singleLimit
                    : formatMinorAsCnyInput(limits?.single_limit_minor ?? 0)
                }
                onChange={(event) => setSingleLimit(event.target.value)}
              />
            </div>
            <div className='space-y-1'>
              <Label>{t('Monthly limit (CNY)')}</Label>
              <Input
                className='w-36'
                inputMode='decimal'
                placeholder='1000.00'
                value={
                  monthlyLimit !== ''
                    ? monthlyLimit
                    : formatMinorAsCnyInput(limits?.monthly_limit_minor ?? 0)
                }
                onChange={(event) => setMonthlyLimit(event.target.value)}
              />
            </div>
            <Button
              size='sm'
              disabled={limitsMutation.isPending}
              onClick={() => {
                const singleRaw =
                  singleLimit !== ''
                    ? singleLimit
                    : formatMinorAsCnyInput(limits?.single_limit_minor ?? 0)
                const monthlyRaw =
                  monthlyLimit !== ''
                    ? monthlyLimit
                    : formatMinorAsCnyInput(limits?.monthly_limit_minor ?? 0)
                const singleMinor = parseNonNegativeCnyToMinor(singleRaw)
                const monthlyMinor = parseNonNegativeCnyToMinor(monthlyRaw)
                if (singleMinor === null || monthlyMinor === null) {
                  toast.error(
                    t(
                      'Enter a non-negative CNY amount with at most 2 decimal places'
                    )
                  )
                  return
                }
                if (singleMinor > monthlyMinor) {
                  toast.error(t('Single limit cannot exceed monthly limit'))
                  return
                }
                limitsMutation.mutate({
                  single_limit_minor: singleMinor,
                  monthly_limit_minor: monthlyMinor,
                })
              }}
            >
              {t('Save limits')}
            </Button>
          </div>
        </section>

        <section className='space-y-2'>
          <div className='text-sm font-medium'>
            {t('Issue manual compensation')}
          </div>
          <div className='flex flex-wrap items-end gap-2'>
            <div className='flex flex-col gap-1.5'>
              <Label className='text-xs leading-4'>{t('Tenant')}</Label>
              <Combobox
                className='h-8 w-60'
                options={tenantOptions}
                value={compTenant}
                onValueChange={(value) => {
                  const next = value ?? ''
                  setCompTenant(next)
                  setCompUser('')
                  setCompUserSearch('')
                  setSelectedCompUserLabel('')
                }}
                placeholder={t('Select tenant')}
                searchPlaceholder={t('Search tenant by name, code or ID')}
                emptyText={t('No matching tenants')}
                aria-label={t('Tenant')}
                openOnFocus
              />
            </div>
            <div className='flex flex-col gap-1.5'>
              <Label className='text-xs leading-4'>{t('User')}</Label>
              <Combobox<RootUserRow>
                items={compUsers}
                value={selectedCompUser}
                disabled={!compTenant}
                open={compUserOpen && Boolean(compTenant)}
                inputValue={compUserInputValue}
                onInputValueChange={(value, details) => {
                  if (details.reason === 'input-change') {
                    setCompUserSearch(value)
                  }
                }}
                onOpenChange={(nextOpen, details) => {
                  setCompUserOpen(nextOpen)
                  if (details.reason !== 'input-change') {
                    setCompUserSearch('')
                  }
                }}
                onValueChange={(user) => {
                  if (user) {
                    setCompUser(String(user.id))
                    setSelectedCompUserLabel(`${user.username} (#${user.id})`)
                  }
                }}
                filter={(user, query) => {
                  const term = query.trim().toLowerCase()
                  if (!term) return true
                  return (
                    user.username.toLowerCase().includes(term) ||
                    String(user.id).includes(term) ||
                    (user.email?.toLowerCase().includes(term) ?? false) ||
                    (user.display_name?.toLowerCase().includes(term) ?? false)
                  )
                }}
                isItemEqualToValue={(a, b) => a.id === b.id}
              >
                <div ref={compUserAnchor} className='h-8 w-56 min-w-0'>
                  <ComboboxInput
                    disabled={!compTenant}
                    onFocus={() => {
                      if (compTenant) setCompUserOpen(true)
                    }}
                    aria-label={t('User')}
                    triggerAriaLabel={t('User')}
                    placeholder={
                      compTenant
                        ? t('Search user by username or ID')
                        : t('Select a tenant first')
                    }
                    className='h-8 w-full'
                  />
                </div>
                <ComboboxContent anchor={compUserAnchor}>
                  <ComboboxEmpty>
                    {compUsersQuery.isLoading
                      ? t('Loading...')
                      : t('No matching users')}
                  </ComboboxEmpty>
                  <ComboboxList>
                    {(user: RootUserRow) => (
                      <ComboboxItem key={user.id} value={user}>
                        <span className='min-w-0 break-words'>
                          {`${user.username} (#${user.id})`}
                          {user.email ? (
                            <span className='text-muted-foreground block text-xs break-all'>
                              {user.email}
                            </span>
                          ) : null}
                        </span>
                      </ComboboxItem>
                    )}
                  </ComboboxList>
                </ComboboxContent>
              </Combobox>
            </div>
            <div className='flex flex-col gap-1.5'>
              <Label className='text-xs leading-4'>{t('Amount (CNY)')}</Label>
              <Input
                className='h-8 w-32'
                inputMode='decimal'
                placeholder='10.00'
                value={compAmountCny}
                onChange={(event) => setCompAmountCny(event.target.value)}
              />
            </div>
            <div className='flex flex-col gap-1.5'>
              <Label className='text-xs leading-4'>{t('Reason')}</Label>
              <Input
                className='h-8 w-52'
                value={compReason}
                onChange={(event) => setCompReason(event.target.value)}
              />
            </div>
            <Button
              className='h-8'
              disabled={compensateMutation.isPending}
              onClick={() => {
                if (!compTenant || !compUser) {
                  toast.error(t('Please select a tenant and user'))
                  return
                }
                const minor = parsePositiveCnyToMinor(compAmountCny)
                if (minor === null) {
                  toast.error(
                    t(
                      'Enter a positive CNY amount with at most 2 decimal places'
                    )
                  )
                  return
                }
                compensateMutation.mutate({
                  tenant_id: Number(compTenant),
                  user_id: Number(compUser),
                  quota: minor * QUOTA_PER_MINOR,
                  reason: compReason,
                  idempotency_key: `manual-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`,
                })
              }}
            >
              {t('Issue compensation')}
            </Button>
          </div>
          {compensations.length > 0 ? (
            <div className='space-y-2 pt-1'>
              <div className='overflow-x-auto rounded-md border'>
                <table className='w-full text-xs'>
                  <thead>
                    <tr className='bg-muted/40 text-muted-foreground border-b text-left'>
                      <th className='px-3 py-2 font-medium'>{t('Time')}</th>
                      <th className='px-3 py-2 font-medium'>{t('Tenant')}</th>
                      <th className='px-3 py-2 font-medium'>{t('User')}</th>
                      <th className='px-3 py-2 text-right font-medium'>
                        {t('Amount')}
                      </th>
                      <th className='px-3 py-2 font-medium'>{t('Reason')}</th>
                      <th className='px-3 py-2 font-medium'>
                        {t('Operator')}
                      </th>
                    </tr>
                  </thead>
                  <tbody className='divide-y'>
                    {compensations.map((item) => {
                      const fallbackTenant = tenants.find(
                        (tenant) => tenant.id === item.tenant_id
                      )
                      const tenantName =
                        item.tenant_name || fallbackTenant?.name || ''
                      const tenantCode =
                        item.tenant_code || fallbackTenant?.code || ''
                      return (
                        <tr key={item.id}>
                          <td className='text-muted-foreground whitespace-nowrap px-3 py-2'>
                            {item.created_at
                              ? formatTimestampToDate(item.created_at)
                              : '—'}
                          </td>
                          <td className='px-3 py-2'>
                            {tenantName ? (
                              <>
                                <div className='font-medium'>{tenantName}</div>
                                <div className='text-muted-foreground'>
                                  {tenantCode
                                    ? `${tenantCode} (#${item.tenant_id})`
                                    : `#${item.tenant_id}`}
                                </div>
                              </>
                            ) : (
                              <span className='font-mono'>
                                #{item.tenant_id}
                              </span>
                            )}
                          </td>
                          <td className='px-3 py-2'>
                            {item.username ? (
                              <>
                                <div className='font-medium'>
                                  {item.username}
                                </div>
                                <div className='text-muted-foreground font-mono'>
                                  #{item.user_id}
                                </div>
                              </>
                            ) : (
                              <span className='font-mono'>#{item.user_id}</span>
                            )}
                          </td>
                          <td className='whitespace-nowrap px-3 py-2 text-right font-mono font-medium tabular-nums'>
                            {formatQuotaAsCny(item.quota)}
                          </td>
                          <td className='text-muted-foreground max-w-xs break-words px-3 py-2'>
                            {item.reason || '—'}
                          </td>
                          <td className='px-3 py-2'>
                            {item.operator_username ? (
                              <>
                                <div>{item.operator_username}</div>
                                <div className='text-muted-foreground font-mono'>
                                  #{item.operator_user_id}
                                </div>
                              </>
                            ) : (
                              <span className='font-mono'>
                                #{item.operator_user_id}
                              </span>
                            )}
                          </td>
                        </tr>
                      )
                    })}
                  </tbody>
                </table>
              </div>

              {compensationsTotalPages > 1 ? (
                <div className='flex items-center justify-between gap-2'>
                  <span className='text-muted-foreground text-xs'>
                    {t('Total')}: {compensationsTotal}
                  </span>
                  <div className='flex items-center gap-2'>
                    <Button
                      size='sm'
                      variant='outline'
                      disabled={compPage <= 1 || compensationsQuery.isFetching}
                      onClick={() =>
                        setCompPage((prev) => Math.max(1, prev - 1))
                      }
                    >
                      {t('Previous')}
                    </Button>
                    <span className='text-muted-foreground text-xs'>
                      {compPage} / {compensationsTotalPages}
                    </span>
                    <Button
                      size='sm'
                      variant='outline'
                      disabled={
                        compPage >= compensationsTotalPages ||
                        compensationsQuery.isFetching
                      }
                      onClick={() =>
                        setCompPage((prev) =>
                          Math.min(compensationsTotalPages, prev + 1)
                        )
                      }
                    >
                      {t('Next')}
                    </Button>
                  </div>
                </div>
              ) : null}
            </div>
          ) : null}
        </section>

        <section className='space-y-2'>
          <div className='text-sm font-medium'>
            {t('Reconcile wallet projection')}
          </div>
          <div className='flex flex-wrap items-end gap-2'>
            <div className='space-y-1'>
              <Label>{t('Tenant ID')}</Label>
              <Input
                className='w-28'
                inputMode='numeric'
                value={reconcileTenant}
                onChange={(event) => setReconcileTenant(event.target.value)}
              />
            </div>
            <div className='space-y-1'>
              <Label>{t('User ID')}</Label>
              <Input
                className='w-28'
                inputMode='numeric'
                value={reconcileUser}
                onChange={(event) => setReconcileUser(event.target.value)}
              />
            </div>
            <Button
              size='sm'
              variant='outline'
              disabled={reconcileMutation.isPending}
              onClick={() =>
                reconcileMutation.mutate({
                  tenant_id: reconcileTenant ? Number(reconcileTenant) : undefined,
                  user_id: reconcileUser ? Number(reconcileUser) : undefined,
                })
              }
            >
              {t('Reconcile')}
            </Button>
            {reconcileResult ? (
              <span className='text-xs'>{reconcileResult}</span>
            ) : null}
          </div>
        </section>

        <section className='space-y-2'>
          <div className='text-sm font-medium'>{t('Wallet holds')}</div>
          {holds.length === 0 ? (
            <p className='text-muted-foreground text-xs'>{t('No holds')}</p>
          ) : (
            <div className='space-y-2'>
              {holds.map((hold) => (
                <div
                  key={hold.id}
                  className='space-y-1 rounded-md border p-2 text-xs'
                >
                  <div className='flex flex-wrap items-center gap-2'>
                    <span>
                      #{hold.id} · {t('Tenant ID')}: {hold.tenant_id} ·{' '}
                      {t('User ID')}: {hold.user_id}
                    </span>
                    <Badge variant='outline'>{hold.status}</Badge>
                    <span>
                      {t('Discrepancy')}: {hold.discrepancy_quota}
                    </span>
                    <span className='text-muted-foreground'>{hold.reason}</span>
                    {hold.status === 'pending' || hold.status === 'frozen' ? (
                      <Button
                        size='sm'
                        variant='outline'
                        className='h-6 px-2 text-xs'
                        onClick={() => setResolveTarget(hold.id)}
                      >
                        {t('Resolve')}
                      </Button>
                    ) : null}
                  </div>
                  {resolveTarget === hold.id ? (
                    <div className='flex flex-wrap items-end gap-2 pt-1'>
                      <div className='space-y-1'>
                        <Label className='text-xs'>{t('Reason')}</Label>
                        <Input
                          className='h-7 w-48'
                          value={resolveReason}
                          onChange={(event) =>
                            setResolveReason(event.target.value)
                          }
                        />
                      </div>
                      <div className='space-y-1'>
                        <Label className='text-xs'>
                          {t('Adjustment note')}
                        </Label>
                        <Input
                          className='h-7 w-56'
                          value={resolveNote}
                          onChange={(event) =>
                            setResolveNote(event.target.value)
                          }
                        />
                      </div>
                      <Button
                        size='sm'
                        className='h-7 px-2 text-xs'
                        disabled={resolveMutation.isPending}
                        onClick={() =>
                          resolveMutation.mutate({
                            id: hold.id,
                            reason: resolveReason,
                            note: resolveNote,
                          })
                        }
                      >
                        {t('Confirm')}
                      </Button>
                    </div>
                  ) : null}
                </div>
              ))}
            </div>
          )}
        </section>
      </CardContent>
    </Card>
  )
}
