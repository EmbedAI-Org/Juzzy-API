package model

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"maps"
	"testing"

	"github.com/QuantumNous/new-api/common"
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

func TestWechatPayEnabledTransitionUsesEffectiveBulkConfig(t *testing.T) {
	orig := struct {
		enabled      bool
		mchID        string
		appID        string
		serialNo     string
		privateKey   string
		apiV3Key     string
		publicKeyPEM string
		publicKeyID  string
		notifyURL    string
		refundURL    string
		customBase   string
		serverAddr   string
		optionMap    map[string]string
	}{
		setting.WechatPayEnabled,
		setting.WechatPayMchID,
		setting.WechatPayAppID,
		setting.WechatPaySerialNo,
		setting.WechatPayPrivateKey,
		setting.WechatPayAPIv3Key,
		setting.WechatPayPublicKeyPEM,
		setting.WechatPayPublicKeyID,
		setting.WechatNotifyURL,
		setting.WechatRefundNotifyURL,
		operation_setting.CustomCallbackAddress,
		system_setting.ServerAddress,
		maps.Clone(common.OptionMap),
	}
	cleanupKeys := []string{
		"WechatPayEnabled", "WechatPayMchID", "WechatPayAppID", "WechatPaySerialNo", "WechatPayPrivateKey",
		"WechatPayAPIv3Key", "WechatPayPublicKeyPEM", "WechatPayPublicKeyID",
		"WechatNotifyURL", "WechatRefundNotifyURL", "ServerAddress", "CustomCallbackAddress",
		"passkey.rp_id", "passkey.legacy_rp_ids", "passkey.origins",
	}
	t.Cleanup(func() {
		setting.WechatPayEnabled = orig.enabled
		setting.WechatPayMchID = orig.mchID
		setting.WechatPayAppID = orig.appID
		setting.WechatPaySerialNo = orig.serialNo
		setting.WechatPayPrivateKey = orig.privateKey
		setting.WechatPayAPIv3Key = orig.apiV3Key
		setting.WechatPayPublicKeyPEM = orig.publicKeyPEM
		setting.WechatPayPublicKeyID = orig.publicKeyID
		setting.WechatNotifyURL = orig.notifyURL
		setting.WechatRefundNotifyURL = orig.refundURL
		operation_setting.CustomCallbackAddress = orig.customBase
		system_setting.ServerAddress = orig.serverAddr
		common.OptionMapRWMutex.Lock()
		common.OptionMap = maps.Clone(orig.optionMap)
		common.OptionMapRWMutex.Unlock()
		require.NoError(t, DB.AutoMigrate(&Option{}))
		for _, key := range cleanupKeys {
			require.NoError(t, DB.Where(&Option{Key: key}).Delete(&Option{}).Error)
		}
	})

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privatePEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privateKey),
	})
	publicDER, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	require.NoError(t, err)
	publicPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER})

	credentials := map[string]string{
		"WechatPayMchID":        "1900000109",
		"WechatPayAppID":        "wx1234567890abcdef",
		"WechatPaySerialNo":     "1234567890ABCDEF",
		"WechatPayPrivateKey":   string(privatePEM),
		"WechatPayAPIv3Key":     "0123456789abcdef0123456789abcdef",
		"WechatPayPublicKeyPEM": string(publicPEM),
		"WechatPayPublicKeyID":  "PUB_KEY_ID_0123456789",
	}
	withCredentials := func(extra map[string]string) map[string]string {
		values := maps.Clone(credentials)
		for key, value := range extra {
			values[key] = value
		}
		return values
	}
	reset := func() {
		setting.WechatPayEnabled = false
		setting.WechatPayMchID = ""
		setting.WechatPayAppID = ""
		setting.WechatPaySerialNo = ""
		setting.WechatPayPrivateKey = ""
		setting.WechatPayAPIv3Key = ""
		setting.WechatPayPublicKeyPEM = ""
		setting.WechatPayPublicKeyID = ""
		setting.WechatNotifyURL = ""
		setting.WechatRefundNotifyURL = ""
		operation_setting.CustomCallbackAddress = ""
		system_setting.ServerAddress = "http://localhost:3000"
		common.OptionMapRWMutex.Lock()
		common.OptionMap = map[string]string{}
		common.OptionMapRWMutex.Unlock()
		require.NoError(t, DB.AutoMigrate(&Option{}))
		for _, key := range cleanupKeys {
			require.NoError(t, DB.Where(&Option{Key: key}).Delete(&Option{}).Error)
		}
	}

	t.Run("enabling incomplete configuration lists missing fields", func(t *testing.T) {
		reset()
		err := UpdateOptionsBulk(map[string]string{"WechatPayEnabled": "true"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "WeChat Pay cannot be enabled")
		for _, key := range []string{
			"WechatPayMchID", "WechatPayAppID", "WechatPaySerialNo", "WechatPayPrivateKey",
			"WechatPayAPIv3Key", "WechatPayPublicKeyPEM", "WechatPayPublicKeyID", "WechatNotifyURL",
		} {
			assert.Contains(t, err.Error(), key)
		}
		assert.False(t, setting.WechatPayEnabled)
	})

	t.Run("single update rejects enabling with incomplete configuration", func(t *testing.T) {
		reset()
		err := UpdateOption("WechatPayEnabled", "true")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "WechatPayMchID")
		assert.False(t, setting.WechatPayEnabled)
		require.NoError(t, UpdateOption("WechatPayEnabled", "false"))
		assert.False(t, setting.WechatPayEnabled)
	})

	t.Run("first bulk save rejects non-public callback address", func(t *testing.T) {
		reset()
		values := withCredentials(map[string]string{
			"WechatPayEnabled": "true",
			"ServerAddress":    "http://192.168.1.10:3000",
		})
		err := UpdateOptionsBulk(values)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "WechatNotifyURL")
		assert.False(t, setting.WechatPayEnabled)
		assert.Empty(t, setting.WechatPayMchID)
		var count int64
		require.NoError(t, DB.Model(&Option{}).Where(&Option{Key: "WechatPayMchID"}).Count(&count).Error)
		assert.Zero(t, count)

		// 显式通知地址非公网 HTTPS 时同样拒绝启用。
		err = validateWechatConfigTransition(withCredentials(map[string]string{
			"WechatPayEnabled": "true",
			"WechatNotifyURL":  "http://pay.example.com/api/wechat/notify",
		}))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "WechatNotifyURL")
		err = UpdateOptionsBulk(withCredentials(map[string]string{
			"WechatPayEnabled": "true",
			"WechatNotifyURL":  "https://localhost/api/wechat/notify",
		}))
		require.Error(t, err)
	})

	t.Run("first bulk save accepts public HTTPS callback base", func(t *testing.T) {
		reset()
		values := withCredentials(map[string]string{
			"WechatPayEnabled": "true",
			"ServerAddress":    "https://api.example.com",
		})
		require.NoError(t, UpdateOptionsBulk(values))
		assert.True(t, setting.WechatPayEnabled)
		assert.Equal(t, "1900000109", setting.WechatPayMchID)
	})

	t.Run("first bulk save accepts explicit public notify URLs", func(t *testing.T) {
		reset()
		values := withCredentials(map[string]string{
			"WechatPayEnabled":      "true",
			"ServerAddress":         "http://localhost:3000",
			"WechatNotifyURL":       "https://pay.example.com/api/wechat/notify",
			"WechatRefundNotifyURL": "https://pay.example.com/api/wechat/refund-notify",
		})
		require.NoError(t, UpdateOptionsBulk(values))
		assert.True(t, setting.WechatPayEnabled)
	})

	t.Run("enabled configuration rejects later missing field or invalid callback", func(t *testing.T) {
		reset()
		require.NoError(t, UpdateOptionsBulk(withCredentials(map[string]string{
			"WechatPayEnabled": "true",
			"ServerAddress":    "https://api.example.com",
		})))

		err := UpdateOptionsBulk(map[string]string{"WechatPayMchID": ""})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "WechatPayMchID")
		assert.Equal(t, "1900000109", setting.WechatPayMchID)

		err = UpdateOptionsBulk(map[string]string{"ServerAddress": "http://localhost:3000"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "WechatNotifyURL")
		assert.Equal(t, "https://api.example.com", system_setting.ServerAddress)

		err = UpdateOption("ServerAddress", "http://localhost:3000")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "WechatNotifyURL")

		err = UpdateOptionsBulk(map[string]string{"WechatNotifyURL": "https://localhost/api/wechat/notify"})
		require.Error(t, err)
		assert.True(t, setting.WechatPayEnabled)
	})

	t.Run("disabled allows clearing configuration and callback base", func(t *testing.T) {
		reset()
		require.NoError(t, UpdateOptionsBulk(withCredentials(map[string]string{
			"WechatPayEnabled": "true",
			"ServerAddress":    "https://api.example.com",
		})))
		values := map[string]string{
			"WechatPayEnabled":      "false",
			"WechatPayMchID":        "",
			"WechatPayAppID":        "",
			"WechatPaySerialNo":     "",
			"WechatPayPrivateKey":   "",
			"WechatPayAPIv3Key":     "",
			"WechatPayPublicKeyPEM": "",
			"WechatPayPublicKeyID":  "",
			"WechatNotifyURL":       "",
			"ServerAddress":         "http://localhost:3000",
		}
		require.NoError(t, UpdateOptionsBulk(values))
		assert.False(t, setting.WechatPayEnabled)
		assert.Empty(t, setting.WechatPayMchID)
		assert.Empty(t, setting.WechatPayAppID)
		assert.Empty(t, setting.WechatPaySerialNo)
		assert.Empty(t, setting.WechatPayPrivateKey)
		assert.Empty(t, setting.WechatPayAPIv3Key)
		assert.Empty(t, setting.WechatPayPublicKeyPEM)
		assert.Empty(t, setting.WechatPayPublicKeyID)
		assert.Empty(t, setting.WechatNotifyURL)
	})
}

func TestBankTransferEnabledTransitionUsesEffectiveBulkConfig(t *testing.T) {
	orig := struct {
		enabled       bool
		accountName   string
		bankName      string
		accountNumber string
		bankCode      string
		instructions  string
		minTopUp      int
		optionMap     map[string]string
	}{
		setting.BankTransferEnabled,
		setting.BankTransferAccountName,
		setting.BankTransferBankName,
		setting.BankTransferAccountNumber,
		setting.BankTransferBankCode,
		setting.BankTransferInstructions,
		setting.BankTransferMinTopUp,
		maps.Clone(common.OptionMap),
	}
	cleanupKeys := []string{
		"BankTransferEnabled", "BankTransferAccountName", "BankTransferBankName",
		"BankTransferAccountNumber", "BankTransferBankCode", "BankTransferInstructions",
		"BankTransferMinTopUp",
	}
	t.Cleanup(func() {
		setting.BankTransferEnabled = orig.enabled
		setting.BankTransferAccountName = orig.accountName
		setting.BankTransferBankName = orig.bankName
		setting.BankTransferAccountNumber = orig.accountNumber
		setting.BankTransferBankCode = orig.bankCode
		setting.BankTransferInstructions = orig.instructions
		setting.BankTransferMinTopUp = orig.minTopUp
		common.OptionMapRWMutex.Lock()
		common.OptionMap = maps.Clone(orig.optionMap)
		common.OptionMapRWMutex.Unlock()
		require.NoError(t, DB.AutoMigrate(&Option{}))
		for _, key := range cleanupKeys {
			require.NoError(t, DB.Where(&Option{Key: key}).Delete(&Option{}).Error)
		}
	})
	reset := func() {
		setting.BankTransferEnabled = false
		setting.BankTransferAccountName = ""
		setting.BankTransferBankName = ""
		setting.BankTransferAccountNumber = ""
		setting.BankTransferBankCode = ""
		setting.BankTransferInstructions = ""
		setting.BankTransferMinTopUp = 1
		common.OptionMapRWMutex.Lock()
		common.OptionMap = map[string]string{}
		common.OptionMapRWMutex.Unlock()
		require.NoError(t, DB.AutoMigrate(&Option{}))
		for _, key := range cleanupKeys {
			require.NoError(t, DB.Where(&Option{Key: key}).Delete(&Option{}).Error)
		}
	}
	validConfig := map[string]string{
		"BankTransferEnabled":       "true",
		"BankTransferAccountName":   "Example Co., Ltd.",
		"BankTransferBankName":      "Example Bank",
		"BankTransferAccountNumber": "6222021234567890123",
		"BankTransferMinTopUp":      "2",
	}

	t.Run("enabling incomplete configuration lists missing fields", func(t *testing.T) {
		reset()
		err := UpdateOptionsBulk(map[string]string{"BankTransferEnabled": "true"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "Bank transfer top-up cannot be enabled")
		assert.Contains(t, err.Error(), "BankTransferAccountName")
		assert.Contains(t, err.Error(), "BankTransferBankName")
		assert.Contains(t, err.Error(), "BankTransferAccountNumber")
		assert.False(t, setting.BankTransferEnabled)

		err = UpdateOption("BankTransferEnabled", "true")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BankTransferAccountName")
		assert.False(t, setting.BankTransferEnabled)
	})

	t.Run("enabling rejects invalid account number", func(t *testing.T) {
		reset()
		values := maps.Clone(validConfig)
		values["BankTransferAccountNumber"] = "not-a-number"
		require.Error(t, UpdateOptionsBulk(values))
		assert.False(t, setting.BankTransferEnabled)
	})

	t.Run("first bulk save with complete public configuration succeeds", func(t *testing.T) {
		reset()
		require.NoError(t, UpdateOptionsBulk(validConfig))
		assert.True(t, setting.BankTransferEnabled)
		assert.Equal(t, "Example Co., Ltd.", setting.BankTransferAccountName)
		assert.Equal(t, "Example Bank", setting.BankTransferBankName)
		assert.Equal(t, "6222021234567890123", setting.BankTransferAccountNumber)
		assert.Equal(t, 2, setting.BankTransferMinTopUp)
	})

	t.Run("enabled configuration rejects clearing required fields", func(t *testing.T) {
		reset()
		require.NoError(t, UpdateOptionsBulk(validConfig))
		err := UpdateOptionsBulk(map[string]string{"BankTransferAccountName": ""})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BankTransferAccountName")
		assert.Equal(t, "Example Co., Ltd.", setting.BankTransferAccountName)
		err = UpdateOption("BankTransferAccountNumber", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BankTransferAccountNumber")
	})

	t.Run("disabled allows clearing configuration", func(t *testing.T) {
		reset()
		require.NoError(t, UpdateOptionsBulk(validConfig))
		require.NoError(t, UpdateOptionsBulk(map[string]string{
			"BankTransferEnabled":       "false",
			"BankTransferAccountName":   "",
			"BankTransferBankName":      "",
			"BankTransferAccountNumber": "",
		}))
		assert.False(t, setting.BankTransferEnabled)
		assert.Empty(t, setting.BankTransferAccountName)
		assert.Empty(t, setting.BankTransferBankName)
		assert.Empty(t, setting.BankTransferAccountNumber)
	})
}
