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
import { listTenants } from '@/features/tenants/api'
import { tenantTypeLabel } from '@/features/tenants/labels'
import type { Tenant } from '@/features/tenants/types'
import { formatQuotaWithCurrency, getCurrencyDisplay } from '@/lib/currency'
import { handleServerError } from '@/lib/handle-server-error'
import { useSystemConfigStore } from '@/stores/system-config-store'

import {
  listRootUsers,
  resetRootUserPassword,
  setRootUserStatus,
  type RootUserRow,
} from './root-api'

function identityLabel(t: (key: string) => string, user: RootUserRow) {
  if (user.is_root) return t('Super administrator')
  if (user.tenant_identity === 'owner') return t('Tenant Owner')
  return t('Member')
}

function statusLabel(t: (key: string) => string, status: number) {
  return status === 1 ? t('Enabled') : t('Disabled')
}

export function RootUsers() {
  const { t } = useTranslation()
  useSystemConfigStore((state) => state.config.currency)
  const { meta: currency } = getCurrencyDisplay()
  const quotaUnit = currency.kind === 'tokens' ? t('Tokens') : currency.symbol
  const queryClient = useQueryClient()
  const [keyword, setKeyword] = useState('')
  const [tenantId, setTenantId] = useState<string>('all')
  const [statusFilter, setStatusFilter] = useState<string>('all')
  const [page, setPage] = useState(1)
  const [resetTarget, setResetTarget] = useState<RootUserRow | null>(null)
  const [newPassword, setNewPassword] = useState('')

  const tenantsQuery = useQuery({
    queryKey: ['admin', 'tenants'],
    queryFn: listTenants,
  })
  const tenants: Tenant[] = tenantsQuery.data ?? []

  const listQuery = useQuery({
    queryKey: [
      'admin',
      'root-users',
      { keyword, tenantId, statusFilter, page },
    ],
    queryFn: () =>
      listRootUsers({
        keyword: keyword.trim() || undefined,
        tenant_id: tenantId === 'all' ? undefined : Number(tenantId),
        status: statusFilter === 'all' ? undefined : Number(statusFilter),
        p: page,
        page_size: 20,
      }),
  })

  const refresh = () =>
    queryClient.invalidateQueries({ queryKey: ['admin', 'root-users'] })

  const statusMutation = useMutation({
    mutationFn: (input: { id: number; status: number }) =>
      setRootUserStatus(input.id, input.status),
    onSuccess: async () => {
      toast.success(t('Saved'))
      await refresh()
    },
    onError: (error) => handleServerError(error, t('Operation failed')),
  })

  const resetMutation = useMutation({
    mutationFn: (input: { id: number; password: string }) =>
      resetRootUserPassword(input.id, input.password),
    onSuccess: async () => {
      toast.success(t('Password reset'))
      setResetTarget(null)
      setNewPassword('')
      await refresh()
    },
    onError: (error) => handleServerError(error, t('Reset password failed')),
  })

  const items = listQuery.data?.items ?? []
  const total = listQuery.data?.total ?? 0
  const pageSize = 20
  const pageCount = Math.max(1, Math.ceil(total / pageSize))

  const renderUserList = () => {
    if (listQuery.isLoading) {
      return <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
    }
    if (listQuery.isError) {
      return (
        <p className='text-destructive text-sm'>{t('Failed to load users')}</p>
      )
    }
    if (items.length === 0) {
      return <p className='text-muted-foreground text-sm'>{t('No users')}</p>
    }
    return (
      <div className='overflow-x-auto'>
        <table className='w-full text-sm'>
          <thead>
            <tr className='text-muted-foreground border-b text-left'>
              <th className='py-2 pr-3'>{t('ID')}</th>
              <th className='py-2 pr-3'>{t('User')}</th>
              <th className='py-2 pr-3'>{t('Tenant')}</th>
              <th className='py-2 pr-3'>{t('Identity')}</th>
              <th className='py-2 pr-3'>{t('Status')}</th>
              <th className='py-2 pr-3'>
                {t('Balance')} ({quotaUnit})
              </th>
              <th className='py-2'>{t('Actions')}</th>
            </tr>
          </thead>
          <tbody>
            {items.map((user) => (
              <tr key={user.id} className='border-b last:border-0'>
                <td className='py-2 pr-3 font-mono tabular-nums'>{user.id}</td>
                <td className='py-2 pr-3'>
                  <div className='font-medium'>{user.username}</div>
                  {user.email ? (
                    <div className='text-muted-foreground text-xs'>
                      {user.email}
                    </div>
                  ) : null}
                </td>
                <td className='py-2 pr-3'>
                  <div>{user.tenant_name || '-'}</div>
                  <div className='text-muted-foreground text-xs'>
                    #{user.tenant_id}
                    {user.tenant_code ? ` · ${user.tenant_code}` : ''}
                    {user.tenant_type
                      ? ` · ${tenantTypeLabel(t, user.tenant_type)}`
                      : ''}
                  </div>
                </td>
                <td className='py-2 pr-3'>
                  <Badge variant='outline'>{identityLabel(t, user)}</Badge>
                </td>
                <td className='py-2 pr-3'>
                  <Badge variant={user.status === 1 ? 'secondary' : 'outline'}>
                    {statusLabel(t, user.status)}
                  </Badge>
                </td>
                <td className='py-2 pr-3'>{formatQuotaWithCurrency(user.quota)}</td>
                <td className='py-2'>
                  <div className='flex flex-wrap gap-1'>
                    <Button
                      size='sm'
                      variant='outline'
                      disabled={statusMutation.isPending}
                      onClick={() =>
                        statusMutation.mutate({
                          id: user.id,
                          status: user.status === 1 ? 2 : 1,
                        })
                      }
                    >
                      {user.status === 1 ? t('Disable') : t('Enable')}
                    </Button>
                    <Button
                      size='sm'
                      variant='outline'
                      onClick={() => {
                        setResetTarget(user)
                        setNewPassword('')
                      }}
                    >
                      {t('Reset password')}
                    </Button>
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    )
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Users across all tenants')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-4'>
        <div className='flex flex-wrap items-end gap-3'>
          <div className='space-y-1'>
            <Label>{t('Search')}</Label>
            <Input
              className='w-56'
              value={keyword}
              placeholder={t('Username, email or display name')}
              onChange={(event) => {
                setKeyword(event.target.value)
                setPage(1)
              }}
            />
          </div>
          <div className='space-y-1'>
            <Label>{t('Tenant')}</Label>
            <Select
              value={tenantId}
              onValueChange={(value) => {
                if (value) setTenantId(value)
                setPage(1)
              }}
            >
              <SelectTrigger className='w-64' aria-label={t('Tenant')}>
                <SelectValue>
                  {tenantId === 'all'
                    ? t('All tenants')
                    : (() => {
                        const tenant = tenants.find(
                          (item) => String(item.id) === tenantId
                        )
                        return tenant
                          ? `${tenant.name} (${tenant.code}) · ${tenantTypeLabel(t, tenant.type)}`
                          : tenantId
                      })()}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value='all'>{t('All tenants')}</SelectItem>
                {tenants.map((tenant) => (
                  <SelectItem key={tenant.id} value={String(tenant.id)}>
                    {`${tenant.name} (${tenant.code}) · ${tenantTypeLabel(t, tenant.type)}`}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className='space-y-1'>
            <Label>{t('Status')}</Label>
            <Select
              value={statusFilter}
              onValueChange={(value) => {
                if (value) setStatusFilter(value)
                setPage(1)
              }}
            >
              <SelectTrigger className='w-40' aria-label={t('Status')}>
                <SelectValue>
                  {statusFilter === 'all'
                    ? t('All statuses')
                    : statusLabel(t, Number(statusFilter))}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value='all'>{t('All statuses')}</SelectItem>
                <SelectItem value='1'>{t('Enabled')}</SelectItem>
                <SelectItem value='2'>{t('Disabled')}</SelectItem>
              </SelectContent>
            </Select>
          </div>
        </div>

        {resetTarget ? (
          <div className='space-y-2 rounded-md border p-3'>
            <div className='text-sm font-medium'>
              {t('Reset password for')}: {resetTarget.username}
            </div>
            <div className='flex flex-wrap items-end gap-2'>
              <div className='space-y-1'>
                <Label>{t('New password')}</Label>
                <Input
                  type='password'
                  value={newPassword}
                  onChange={(event) => setNewPassword(event.target.value)}
                />
              </div>
              <Button
                size='sm'
                disabled={
                  resetMutation.isPending || newPassword.trim().length === 0
                }
                onClick={() =>
                  resetMutation.mutate({
                    id: resetTarget.id,
                    password: newPassword,
                  })
                }
              >
                {t('Confirm reset')}
              </Button>
              <Button
                size='sm'
                variant='outline'
                onClick={() => {
                  setResetTarget(null)
                  setNewPassword('')
                }}
              >
                {t('Cancel')}
              </Button>
            </div>
          </div>
        ) : null}

        {renderUserList()}

        {pageCount > 1 ? (
          <div className='flex items-center gap-2'>
            <Button
              size='sm'
              variant='outline'
              disabled={page <= 1}
              onClick={() => setPage((prev) => Math.max(1, prev - 1))}
            >
              {t('Previous')}
            </Button>
            <span className='text-muted-foreground text-xs'>
              {page} / {pageCount}
            </span>
            <Button
              size='sm'
              variant='outline'
              disabled={page >= pageCount}
              onClick={() => setPage((prev) => Math.min(pageCount, prev + 1))}
            >
              {t('Next')}
            </Button>
          </div>
        ) : null}
      </CardContent>
    </Card>
  )
}
