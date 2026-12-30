package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlatformTenantBrandSettingsKeepRichContentAndExplicitEmptyOverrides(t *testing.T) {
	setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())

	platform, err := GetTenantById(GetPlatformTenantId())
	require.NoError(t, err)
	tenant, _, err := CreateTenant(CreateTenantInput{Code: "brandsuffix", Type: TenantTypeDistributor, Name: "Brand Suffix"})
	require.NoError(t, err)

	richValues := map[string]string{
		"brand.home_page_content": `"<section style=\"padding:24px\"><h1>Welcome</h1><iframe src=\"https://video.example/embed\"></iframe></section>"`,
		"brand.about":             `"https://about.example/page"`,
		"brand.footer_html":       `"<p>Platform footer</p>"`,
		"brand.user_agreement":    `"<div>Terms</div>"`,
		"brand.privacy_policy":    `"<style>.privacy{color:red}</style><p>Privacy</p>"`,
	}
	unsafeTenantValues := map[string]string{
		"brand.home_page_content": `"<section><iframe src=\"https://video.example/embed\"></iframe></section>"`,
		"brand.about":             `"<p>About</p>"`,
		"brand.footer_html":       `"<p>Footer</p>"`,
		"brand.user_agreement":    `"<div>Terms</div>"`,
		"brand.privacy_policy":    `"<style>.privacy{color:red}</style><p>Privacy</p>"`,
	}
	require.NoError(t, SetTenantSettings(platform.Id, richValues))
	for key, want := range richValues {
		stored, ok, err := GetTenantSetting(platform.Id, key)
		require.NoError(t, err, key)
		require.True(t, ok, key)
		assert.JSONEq(t, want, stored, key)
		assert.ErrorIs(t, SetTenantSetting(tenant.Id, key, unsafeTenantValues[key]), ErrTenantSettingUnsafeContent, key)
	}

	assert.ErrorIs(t, SetTenantSetting(platform.Id, "brand.platform_name", `""`), ErrTenantSettingPlatformNameRequired)
	assert.ErrorIs(t, SetTenantSetting(platform.Id, "brand.platform_name", `"   "`), ErrTenantSettingPlatformNameRequired)

	// A rejected batch must not write any of its values.
	err = SetTenantSettings(platform.Id, map[string]string{
		"brand.footer_html":   `"<p>Changed before failure</p>"`,
		"brand.platform_name": `""`,
	})
	assert.ErrorIs(t, err, ErrTenantSettingPlatformNameRequired)
	stored, ok, err := GetTenantSetting(platform.Id, "brand.footer_html")
	require.NoError(t, err)
	require.True(t, ok)
	assert.JSONEq(t, `"<p>Platform footer</p>"`, stored)

	// An explicit empty override is stored and must not fall back to the legacy global value.
	oldFooter := common.Footer
	t.Cleanup(func() { common.Footer = oldFooter })
	common.Footer = "<p>legacy global footer</p>"
	require.NoError(t, SetTenantSetting(platform.Id, "brand.footer_html", `""`))
	assert.Equal(t, "", TenantBrandValue(platform.Id, "brand.footer_html", common.Footer))
	require.NoError(t, SetTenantSetting(platform.Id, "brand.logo_url", `"   "`))
	assert.Equal(t, "", TenantBrandValue(platform.Id, "brand.logo_url", "https://legacy.example/logo.png"))

	// A tenant without an override still inherits the legacy global fallback.
	assert.Equal(t, "https://legacy.example/logo.png", TenantBrandValue(tenant.Id, "brand.logo_url", "https://legacy.example/logo.png"))
}
