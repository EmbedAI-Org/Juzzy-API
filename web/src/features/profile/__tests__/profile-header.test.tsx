import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { ROLE } from '@/lib/roles'

import { ProfileHeader } from '../components/profile-header'
import type { UserProfile } from '../types'

const baseProfile: UserProfile = {
  id: 9,
  username: 'owner',
  display_name: 'Owner',
  role: ROLE.USER,
  group: 'default',
  quota: 0,
  used_quota: 0,
  request_count: 0,
  status: 1,
  aff_count: 0,
  aff_quota: 0,
  aff_history_quota: 0,
  created_time: 0,
}

describe('profile header role badge', () => {
  it('shows Tenant Owner for tenant owner accounts', () => {
    render(
      <ProfileHeader
        profile={{ ...baseProfile, is_management_account: true }}
        loading={false}
      />
    )
    expect(screen.getByText('Tenant Owner')).toBeInTheDocument()
  })

  it('shows User for ordinary accounts', () => {
    render(<ProfileHeader profile={baseProfile} loading={false} />)
    expect(screen.getByText('User')).toBeInTheDocument()
  })
})
