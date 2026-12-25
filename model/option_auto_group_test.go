package model

import (
	"testing"

	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateAlipayNotifyTransitionRequiresPublicURL(t *testing.T) {
	orig := struct {
		enabled       bool
		sandbox       bool
		notifyURL     string
		customBase    string
		serverAddress string
	}{
		setting.AlipayEnabled,
		setting.AlipaySandbox,
		setting.AlipayNotifyURL,
		operation_setting.CustomCallbackAddress,
		system_setting.ServerAddress,
	}
	t.Cleanup(func() {
		setting.AlipayEnabled = orig.enabled
		setting.AlipaySandbox = orig.sandbox
		setting.AlipayNotifyURL = orig.notifyURL
		operation_setting.CustomCallbackAddress = orig.customBase
		system_setting.ServerAddress = orig.serverAddress
	})

	setting.AlipayEnabled = true
	setting.AlipaySandbox = false
	setting.AlipayNotifyURL = ""
	operation_setting.CustomCallbackAddress = ""
	system_setting.ServerAddress = "http://localhost:3000"

	require.Error(t, validateAlipayNotifyTransition(map[string]string{"AlipayEnabled": "true"}))
	require.Error(t, validateAlipayNotifyTransition(map[string]string{"AlipayNotifyURL": "http://127.0.0.1/api/alipay/notify"}))
	require.NoError(t, validateAlipayNotifyTransition(map[string]string{"AlipayNotifyURL": "https://pay.example.com/api/alipay/notify"}))
	require.NoError(t, validateAlipayNotifyTransition(map[string]string{"ServerAddress": "https://api.example.com"}))
	require.NoError(t, validateAlipayNotifyTransition(map[string]string{"CustomCallbackAddress": "https://cb.example.com"}))

	require.NoError(t, validateAlipayNotifyTransition(map[string]string{"AlipaySandbox": "true"}))
	require.NoError(t, validateAlipayNotifyTransition(map[string]string{"AlipayEnabled": "false"}))

	// Bulk overrides are evaluated as one resulting configuration.
	require.NoError(t, validateAlipayNotifyTransition(map[string]string{
		"AlipayEnabled":   "true",
		"AlipaySandbox":   "false",
		"AlipayNotifyURL": "https://pay.example.com/api/alipay/notify",
		"ServerAddress":   "http://localhost:3000",
	}))
}

func TestValidateOptionValueRejectsInvalidMaxTokenAutoGroups(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "1.5", "invalid"} {
		t.Run(value, func(t *testing.T) {
			assert.Error(t, validateOptionValue("MaxTokenAutoGroups", value))
		})
	}
	require.NoError(t, validateOptionValue("MaxTokenAutoGroups", "999999"))
}

func TestValidateOptionValueRejectsSystemTaskRetentionBelowOneDay(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "1.5", "invalid"} {
		t.Run(value, func(t *testing.T) {
			assert.Error(t, validateOptionValue("system_task_setting.retention_days", value))
		})
	}
	require.NoError(t, validateOptionValue("system_task_setting.retention_days", "1"))
	require.NoError(t, validateOptionValue("system_task_setting.retention_days", "30"))
}
