package setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveAlipayNotifyURL(t *testing.T) {
	assert.Equal(t, "https://pay.example.com/api/alipay/notify", ResolveAlipayNotifyURL(" https://pay.example.com/api/alipay/notify ", "http://localhost:3000"))
	assert.Equal(t, "https://api.example.com/api/alipay/notify", ResolveAlipayNotifyURL("", "https://api.example.com/"))
	assert.Equal(t, "", ResolveAlipayNotifyURL("", "  /  "))
}

func TestValidateAlipayProductionNotifyURL(t *testing.T) {
	valid := []string{
		"https://pay.example.com/api/alipay/notify",
		"http://pay.example.com/api/alipay/notify",
		"https://8.8.8.8/api/alipay/notify",
	}
	for _, value := range valid {
		require.NoError(t, ValidateAlipayProductionNotifyURL(value), value)
	}

	invalid := []string{
		"",
		"not-a-url",
		"ftp://pay.example.com/api/alipay/notify",
		"https://localhost/api/alipay/notify",
		"https://foo.localhost/api/alipay/notify",
		"http://127.0.0.1/api/alipay/notify",
		"http://10.0.0.8/api/alipay/notify",
		"http://192.168.1.10/api/alipay/notify",
		"http://172.16.0.1/api/alipay/notify",
		"http://169.254.169.254/api/alipay/notify",
		"http://[::1]/api/alipay/notify",
		"https://pay.example.com/api/alipay/notify?channel=alipay",
		"https://pay.example.com/api/alipay/notify#fragment",
		"https://user:pass@pay.example.com/api/alipay/notify",
	}
	for _, value := range invalid {
		require.Error(t, ValidateAlipayProductionNotifyURL(value), value)
	}
}

func TestValidateAlipayOption(t *testing.T) {
	valid := []struct {
		key   string
		value string
	}{
		{"AlipayEnabled", "true"},
		{"AlipayEnabled", "false"},
		{"AlipaySandbox", "true"},
		{"AlipayMinTopUp", "1"},
		{"AlipayLatePaymentGraceHours", "0"},
		{"AlipayLatePaymentGraceHours", "24"},
		{"AlipayLatePaymentGraceHours", "720"},
		{"AlipayRefundBalanceThresholdPercent", "1"},
		{"AlipayRefundBalanceThresholdPercent", "98"},
		{"AlipayRefundBalanceThresholdPercent", "100"},
		{"AlipayNotifyURL", ""},
		{"AlipayNotifyURL", "https://example.com/api/alipay/notify"},
		{"AlipayPrivateKey", ""},
		{"AlipayAppCert", ""},
		{"AlipayRootCert", ""},
		{"AlipayPublicCert", ""},
		{"UnrelatedOption", "anything"},
	}
	for _, tc := range valid {
		if err := ValidateAlipayOption(tc.key, tc.value); err != nil {
			t.Errorf("ValidateAlipayOption(%q, %q) unexpected error: %v", tc.key, tc.value, err)
		}
	}

	invalid := []struct {
		key   string
		value string
	}{
		{"AlipayEnabled", "yes"},
		{"AlipaySandbox", "1"},
		{"AlipayMinTopUp", "0"},
		{"AlipayMinTopUp", "-1"},
		{"AlipayMinTopUp", "abc"},
		{"AlipayLatePaymentGraceHours", "-1"},
		{"AlipayLatePaymentGraceHours", "721"},
		{"AlipayLatePaymentGraceHours", "abc"},
		{"AlipayRefundBalanceThresholdPercent", "0"},
		{"AlipayRefundBalanceThresholdPercent", "101"},
		{"AlipayRefundBalanceThresholdPercent", "98.5"},
		{"AlipayRefundBalanceThresholdPercent", "abc"},
		{"AlipayNotifyURL", "ftp://example.com/notify"},
		{"AlipayNotifyURL", "not-a-url"},
		{"AlipayPrivateKey", "not-a-private-key"},
		{"AlipayAppCert", "not-a-certificate"},
		{"AlipayRootCert", "not-a-certificate"},
		{"AlipayPublicCert", "not-a-certificate"},
	}
	for _, tc := range invalid {
		if err := ValidateAlipayOption(tc.key, tc.value); err == nil {
			t.Errorf("ValidateAlipayOption(%q, %q) expected error", tc.key, tc.value)
		}
	}
}
