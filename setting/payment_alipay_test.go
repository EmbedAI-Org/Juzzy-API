package setting

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"strings"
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

func generateWechatSettingTestKeys(t *testing.T) (string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privateDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	publicDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	privatePEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER})
	publicPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER})
	require.NotNil(t, privatePEM)
	require.NotNil(t, publicPEM)
	return string(privatePEM), string(publicPEM)
}

func TestResolveWechatNotifyURLs(t *testing.T) {
	assert.Equal(t, "https://pay.example.com/api/wechat/notify", ResolveWechatNotifyURL(" https://pay.example.com/api/wechat/notify ", "http://localhost:3000"))
	assert.Equal(t, "https://api.example.com/api/wechat/notify", ResolveWechatNotifyURL("", "https://api.example.com/"))
	assert.Equal(t, "https://pay.example.com/custom", ResolveWechatRefundNotifyURL(" https://pay.example.com/custom ", "https://api.example.com"))
	assert.Equal(t, "https://api.example.com/api/wechat/refund-notify", ResolveWechatRefundNotifyURL("", "https://api.example.com/"))
	assert.Equal(t, "", ResolveWechatNotifyURL("", "  /  "))
}

func TestValidateWechatNotifyURL(t *testing.T) {
	for _, value := range []string{
		"https://pay.example.com/api/wechat/notify",
		"https://8.8.8.8/api/wechat/refund-notify",
	} {
		require.NoError(t, ValidateWechatNotifyURL(value), value)
	}
	for _, value := range []string{
		"",
		"not-a-url",
		"http://pay.example.com/api/wechat/notify",
		"ftp://pay.example.com/api/wechat/notify",
		"https://localhost/api/wechat/notify",
		"https://foo.localhost/api/wechat/notify",
		"https://127.0.0.1/api/wechat/notify",
		"https://10.0.0.8/api/wechat/notify",
		"https://192.168.1.10/api/wechat/notify",
		"https://[::1]/api/wechat/notify",
		"https://pay.example.com/api/wechat/notify?x=1",
		"https://pay.example.com/api/wechat/notify#frag",
		"https://user:pass@pay.example.com/api/wechat/notify",
	} {
		require.Error(t, ValidateWechatNotifyURL(value), value)
	}
}

func TestValidateWechatOption(t *testing.T) {
	privateKeyPEM, publicKeyPEM := generateWechatSettingTestKeys(t)
	validAPIv3Key := strings.Repeat("k", 32)
	valid := []struct{ key, value string }{
		{"WechatPayEnabled", "true"},
		{"WechatPayEnabled", "false"},
		{"WechatMinTopUp", "1"},
		{"WechatLatePaymentGraceHours", "0"},
		{"WechatLatePaymentGraceHours", "24"},
		{"WechatLatePaymentGraceHours", "720"},
		{"WechatNotifyURL", ""},
		{"WechatNotifyURL", "https://pay.example.com/api/wechat/notify"},
		{"WechatRefundNotifyURL", "https://pay.example.com/api/wechat/refund-notify"},
		{"WechatPayMchID", "1900000109"},
		{"WechatPayAppID", "wx0000000000000000"},
		{"WechatPaySerialNo", "MCH_SERIAL_123"},
		{"WechatPaySerialNo", "0123456789ABCDEF0123456789ABCDEF01234567"},
		{"WechatPayPrivateKey", privateKeyPEM},
		{"WechatPayPrivateKey", strings.Join(strings.Fields(privateKeyPEM), " ")},
		{"WechatPayAPIv3Key", validAPIv3Key},
		{"WechatPayPublicKeyPEM", publicKeyPEM},
		{"WechatPayPublicKeyID", "PUB_KEY_ID_3000000001"},
		{"WechatPayPublicKeyID", "PUB_KEY_ID_TEST"},
		{"UnrelatedOption", "anything"},
	}
	for _, tc := range valid {
		if err := ValidateWechatOption(tc.key, tc.value); err != nil {
			t.Errorf("ValidateWechatOption(%q) unexpected error: %v", tc.key, err)
		}
	}
	invalid := []struct{ key, value string }{
		{"WechatPayEnabled", "1"},
		{"WechatPayEnabled", "TRUE"},
		{"WechatMinTopUp", "0"},
		{"WechatMinTopUp", "-1"},
		{"WechatMinTopUp", "abc"},
		{"WechatLatePaymentGraceHours", "-1"},
		{"WechatLatePaymentGraceHours", "721"},
		{"WechatLatePaymentGraceHours", "1.5"},
		{"WechatNotifyURL", "http://pay.example.com/api/wechat/notify"},
		{"WechatNotifyURL", "https://pay.example.com/api/wechat/notify?x=1"},
		{"WechatRefundNotifyURL", "https://localhost/api/wechat/refund-notify"},
		{"WechatPaySerialNo", "bad serial!"},
		{"WechatPaySerialNo", strings.Repeat("a", 65)},
		{"WechatPayPrivateKey", "not-a-private-key"},
		{"WechatPayAPIv3Key", "too-short"},
		{"WechatPayPublicKeyPEM", "not-a-public-key"},
		{"WechatPayPublicKeyID", "3000000001"},
		{"WechatPayPublicKeyID", "PUB_KEY_ID_bad!"},
		{"WechatPayMchID", strings.Repeat("1", 33)},
	}
	for _, tc := range invalid {
		if err := ValidateWechatOption(tc.key, tc.value); err == nil {
			t.Errorf("ValidateWechatOption(%q, %q) expected error", tc.key, tc.value)
		}
	}
}

func TestValidateBankTransferOption(t *testing.T) {
	valid := []struct{ key, value string }{
		{"BankTransferEnabled", "true"},
		{"BankTransferEnabled", "false"},
		{"BankTransferAccountName", "Example Co., Ltd."},
		{"BankTransferBankName", "Example Bank"},
		{"BankTransferAccountNumber", "6222021234567890123"},
		{"BankTransferAccountNumber", ""},
		{"BankTransferBankCode", "102100099996"},
		{"BankTransferBankCode", ""},
		{"BankTransferInstructions", "Please include the order number in the transfer remarks."},
		{"BankTransferMinTopUp", "1"},
		{"UnrelatedOption", "anything"},
	}
	for _, tc := range valid {
		if err := ValidateBankTransferOption(tc.key, tc.value); err != nil {
			t.Errorf("ValidateBankTransferOption(%q) unexpected error: %v", tc.key, err)
		}
	}
	invalid := []struct{ key, value string }{
		{"BankTransferEnabled", "1"},
		{"BankTransferEnabled", "TRUE"},
		{"BankTransferAccountName", strings.Repeat("a", 129)},
		{"BankTransferBankName", "Bank\nName"},
		{"BankTransferAccountNumber", "abc123"},
		{"BankTransferAccountNumber", "12345"},
		{"BankTransferAccountNumber", strings.Repeat("1", 33)},
		{"BankTransferBankCode", "12"},
		{"BankTransferBankCode", "ABC1234567"},
		{"BankTransferInstructions", strings.Repeat("a", 2001)},
		{"BankTransferMinTopUp", "0"},
		{"BankTransferMinTopUp", "-1"},
		{"BankTransferMinTopUp", "abc"},
	}
	for _, tc := range invalid {
		if err := ValidateBankTransferOption(tc.key, tc.value); err == nil {
			t.Errorf("ValidateBankTransferOption(%q, %q) expected error", tc.key, tc.value)
		}
	}
	assert.True(t, IsBankTransferConfigComplete("Example Co., Ltd.", "Example Bank", "6222021234567890123"))
	assert.False(t, IsBankTransferConfigComplete("", "Example Bank", "6222021234567890123"))
	assert.False(t, IsBankTransferConfigComplete("Example Co., Ltd.", "Example Bank", "bad"))
}
