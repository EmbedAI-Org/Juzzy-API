package model

import (
	"testing"

	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReservedTenantCodesRejectCreation(t *testing.T) {
	f := setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())

	reserved := ReservedTenantCodes()
	require.NotEmpty(t, reserved)
	copyOfReserved := append([]string(nil), reserved...)
	copyOfReserved[0] = "mutated"
	assert.Equal(t, reserved[0], ReservedTenantCodes()[0], "ReservedTenantCodes must return a copy")
	for _, code := range reserved {
		assert.True(t, IsReservedTenantCode(code), code)
	}
	for _, code := range []string{"api", "v1beta", "setup", "assets", "docs", "fast", "relax", "turbo", "tenants"} {
		_, _, err := CreateTenant(CreateTenantInput{Code: code, Type: TenantTypeDistributor, Name: code})
		assert.ErrorIs(t, err, ErrTenantCodeReserved, code)
	}
	tenant, domains, err := CreateTenant(CreateTenantInput{Code: "acme", Type: TenantTypeDistributor, Name: "Acme"})
	require.NoError(t, err)
	assert.Empty(t, domains)
	assert.Nil(t, tenant.ActiveDomainId)
	assert.Nil(t, tenant.ActiveApiDomainId)

	found, err := GetTenantByCode("  ACME ")
	require.NoError(t, err)
	assert.EqualValues(t, tenant.Id, found.Id)

	require.NoError(t, f.db.Delete(&Tenant{}, tenant.Id).Error)
	_, err = GetTenantByCode("acme")
	assert.ErrorIs(t, err, ErrTenantNotFound)
}

func TestEnableTenantInPathModeWithoutDomains(t *testing.T) {
	f := setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())

	tenant, domains, err := CreateTenant(CreateTenantInput{Code: "pathmode", Type: TenantTypeDistributor, Name: "Path Mode"})
	require.NoError(t, err)
	assert.Empty(t, domains)

	_, err = EnableTenant(tenant.Id)
	assert.ErrorIs(t, err, ErrTenantOwnerRequired)

	_, err = CreateTenantOwnerAccount(tenant.Id, "owner1", "Str0ngPass!2026", 1)
	require.NoError(t, err)
	_, err = EnableTenant(tenant.Id)
	assert.ErrorIs(t, err, ErrTenantDefaultRuleRequired)

	_, err = UpsertDefaultSettlementRule(tenant.Id, UpsertSettlementRuleInput{Items: []SettlementRuleItemInput{
		{Type: TenantTypeDistributor, Code: "partner", RatioBps: 6000},
		{Type: TenantTypePlatform, Code: "platform", RatioBps: 4000},
	}})
	require.NoError(t, err)

	enabled, err := EnableTenant(tenant.Id)
	require.NoError(t, err)
	assert.Equal(t, TenantStatusEnabled, enabled.Status)
	assert.Nil(t, enabled.ActiveDomainId)
	assert.Nil(t, enabled.ActiveApiDomainId)

	var count int64
	require.NoError(t, f.db.Model(&TenantDomain{}).Where("tenant_id = ?", tenant.Id).Count(&count).Error)
	assert.Zero(t, count)

	// A single dangling pointer is still rejected, even without domain rows.
	require.NoError(t, f.db.Model(&Tenant{}).Where("id = ?", tenant.Id).Updates(map[string]any{
		"status":           TenantStatusDisabled,
		"active_domain_id": int64(99999),
	}).Error)
	_, err = EnableTenant(tenant.Id)
	assert.ErrorIs(t, err, ErrDomainPointerMismatch)
}

func TestOwnerInvitationUsesPathModeOriginWithoutDomains(t *testing.T) {
	setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())

	oldAddress := system_setting.ServerAddress
	system_setting.ServerAddress = "http://panel.test:3000/"
	t.Cleanup(func() { system_setting.ServerAddress = oldAddress })

	tenant, _, err := CreateTenant(CreateTenantInput{Code: "invite", Type: TenantTypeDistributor, Name: "Invite"})
	require.NoError(t, err)

	result, err := CreateOwnerInvitation(tenant.Id, "owner@invite.test", 1)
	require.NoError(t, err)
	assert.Empty(t, result.SiteHost)
	assert.Equal(t, "http://panel.test:3000/invite", result.SiteOrigin)
	assert.Equal(t, "/owner-invitation?token="+result.Token, result.ActivationPath)

	verified, _, err := VerifyOwnerInvitation(tenant.Id, result.Token, "any.host")
	require.NoError(t, err)
	assert.Equal(t, "owner@invite.test", verified.NormalizedEmail)

	user, err := ActivateOwnerInvitation(tenant.Id, result.Token, "Str0ngPass!2026", "any.host")
	require.NoError(t, err)
	assert.EqualValues(t, tenant.Id, user.TenantId)
	assert.Equal(t, "owner@invite.test", user.Email)
}

func TestTenantContentMarkdownValidation(t *testing.T) {
	f := setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())

	tenant, _, err := CreateTenant(CreateTenantInput{Code: "content", Type: TenantTypeDistributor, Name: "Content"})
	require.NoError(t, err)

	unsafeValues := []string{
		`"<script>alert(1)</script>"`,
		`"<iframe src=\"https://evil.example\"></iframe>"`,
		`"<div style=\"position:fixed\">overlay</div>"`,
		`"<style>body{display:none}</style>"`,
		`"<img/src=x onerror=alert(1)>"`,
		`"<svg/onload=alert(1)>"`,
		`"[click](javascript:alert(1))"`,
	}
	for _, key := range []string{
		"brand.home_page_content",
		"brand.footer_html",
		"brand.about",
		"brand.user_agreement",
		"brand.privacy_policy",
	} {
		for _, value := range unsafeValues {
			err := SetTenantSetting(tenant.Id, key, value)
			assert.ErrorIs(t, err, ErrTenantSettingUnsafeContent, "%s %s", key, value)
		}
		safe := "\"# Heading\\n\\n- item\\n\\n<https://example.com>\\n\\n[link](https://example.com)\\n\\n```go\\nfmt.Println(\\\"hi\\\")\\n```\""
		require.NoError(t, SetTenantSetting(tenant.Id, key, safe), key)
	}

	// External URL pages are only disallowed for the tenant home page.
	err = SetTenantSetting(tenant.Id, "brand.home_page_content", `"https://evil.example/page"`)
	assert.ErrorIs(t, err, ErrTenantSettingUnsafeContent)
	require.NoError(t, SetTenantSetting(tenant.Id, "brand.footer_html", `"https://example.com/status"`))

	require.NoError(t, SetTenantSetting(tenant.Id, "console.announcements", `[{"content":"**hello**","type":"default"}]`))
	err = SetTenantSetting(tenant.Id, "console.announcements", `[{"content":"<script>alert(1)</script>","type":"default"}]`)
	assert.ErrorIs(t, err, ErrTenantSettingUnsafeContent)
	err = SetTenantSetting(tenant.Id, "console.announcements", `[{"extra":"<iframe src=\"https://evil.example\"></iframe>"}]`)
	assert.ErrorIs(t, err, ErrTenantSettingUnsafeContent)

	_ = f
}
