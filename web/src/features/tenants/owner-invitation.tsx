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
import { useMutation, useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { activateOwnerInvitation, verifyOwnerInvitation } from './api'
import {
  ownerActivationPasswordSchema,
  translateTenantValidationIssue,
} from './validation'

type OwnerInvitationProps = {
  token: string
}

export function OwnerInvitation({ token }: OwnerInvitationProps) {
  const { t } = useTranslation()
  const [password, setPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [error, setError] = useState('')
  const [activated, setActivated] = useState<{
    username: string
    email: string
  } | null>(null)

  const verifyQuery = useQuery({
    queryKey: ['owner-invitation', 'verify', token],
    queryFn: () => verifyOwnerInvitation(token),
    enabled: token.trim() !== '',
    retry: false,
  })

  const activateMutation = useMutation({
    mutationFn: (value: string) => activateOwnerInvitation(token, value),
    onSuccess: (result) => {
      setActivated(result)
      setError('')
    },
    onError: (err) => {
      setError(getServerErrorMessage(err, t('Failed to activate owner account')))
    },
  })

  const handleSubmit = (event: React.FormEvent) => {
    event.preventDefault()
    const parsed = ownerActivationPasswordSchema.safeParse(password)
    if (!parsed.success) {
      setError(translateTenantValidationIssue(parsed.error.issues[0], t))
      return
    }
    if (password !== confirmPassword) {
      setError(t('Passwords do not match'))
      return
    }
    setError('')
    activateMutation.mutate(password)
  }

  if (!token.trim()) {
    return (
      <div className='flex min-h-screen items-center justify-center p-4'>
        <Card className='w-full max-w-md'>
          <CardHeader>
            <CardTitle>{t('Owner Invitation')}</CardTitle>
          </CardHeader>
          <CardContent className='text-muted-foreground text-sm'>
            {t('The invitation link is missing its token.')}
          </CardContent>
        </Card>
      </div>
    )
  }

  if (activated) {
    return (
      <div className='flex min-h-screen items-center justify-center p-4'>
        <Card className='w-full max-w-md'>
          <CardHeader>
            <CardTitle>{t('Account activated')}</CardTitle>
          </CardHeader>
          <CardContent className='space-y-4'>
            <p className='text-sm'>
              {t('Your owner account is ready. Sign in with your email.')}
            </p>
            <p className='text-muted-foreground text-sm'>
              {activated.username} · {activated.email}
            </p>
            <Button render={<Link to='/sign-in' />}>{t('Sign in')}</Button>
          </CardContent>
        </Card>
      </div>
    )
  }

  let body
  if (verifyQuery.isLoading) {
    body = <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
  } else if (verifyQuery.isError) {
    body = (
      <p className='text-destructive text-sm' role='alert'>
        {getServerErrorMessage(
          verifyQuery.error,
          t('The invitation is invalid or has expired.')
        )}
      </p>
    )
  } else {
    body = (
      <>
        <p className='text-muted-foreground text-sm'>
          {t('Set a password for your owner account.')}
        </p>
        <p className='text-sm'>
          {t('Email')}:{' '}
          <span className='font-medium'>{verifyQuery.data?.email ?? ''}</span>
        </p>
        <form className='space-y-3' onSubmit={handleSubmit}>
          <div className='space-y-1'>
            <Label htmlFor='owner-password'>{t('Password')}</Label>
            <Input
              id='owner-password'
              type='password'
              autoComplete='new-password'
              value={password}
              onChange={(event) => setPassword(event.target.value)}
            />
          </div>
          <div className='space-y-1'>
            <Label htmlFor='owner-password-confirm'>
              {t('Confirm Password')}
            </Label>
            <Input
              id='owner-password-confirm'
              type='password'
              autoComplete='new-password'
              value={confirmPassword}
              onChange={(event) => setConfirmPassword(event.target.value)}
            />
          </div>
          {error && (
            <p className='text-destructive text-sm' role='alert'>
              {error}
            </p>
          )}
          <Button
            type='submit'
            className='w-full'
            disabled={activateMutation.isPending}
          >
            {activateMutation.isPending
              ? t('Activating...')
              : t('Activate Account')}
          </Button>
        </form>
      </>
    )
  }

  return (
    <div className='flex min-h-screen items-center justify-center p-4'>
      <Card className='w-full max-w-md'>
        <CardHeader>
          <CardTitle>{t('Owner Invitation')}</CardTitle>
        </CardHeader>
        <CardContent className='space-y-4'>{body}</CardContent>
      </Card>
    </div>
  )
}
