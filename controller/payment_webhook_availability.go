package controller

import (
	"strings"

	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

func isPaymentComplianceConfirmed() bool {
	return operation_setting.IsPaymentComplianceConfirmed()
}

func isAlipayWebhookConfigured() bool {
	return setting.AlipayEnabled &&
		strings.TrimSpace(setting.AlipayAppID) != "" &&
		strings.TrimSpace(setting.AlipayPrivateKey) != "" &&
		strings.TrimSpace(setting.AlipayAppCert) != "" &&
		strings.TrimSpace(setting.AlipayRootCert) != "" &&
		strings.TrimSpace(setting.AlipayPublicCert) != ""
}

func isAlipayTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	return isAlipayWebhookConfigured()
}

func isAlipayWebhookEnabled() bool {
	return isAlipayTopUpEnabled()
}

func wechatNotifyURLs() (string, string) {
	callbackBase := service.GetCallbackAddress()
	return setting.ResolveWechatNotifyURL(setting.WechatNotifyURL, callbackBase),
		setting.ResolveWechatRefundNotifyURL(setting.WechatRefundNotifyURL, callbackBase)
}

func isWechatWebhookConfigured() bool {
	return strings.TrimSpace(setting.WechatPayMchID) != "" &&
		strings.TrimSpace(setting.WechatPayAppID) != "" &&
		len(strings.TrimSpace(setting.WechatPayAPIv3Key)) == 32 &&
		strings.TrimSpace(setting.WechatPayPublicKeyPEM) != "" &&
		strings.TrimSpace(setting.WechatPayPublicKeyID) != ""
}

func isWechatWebhookEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	return isWechatWebhookConfigured()
}

func isWechatTopUpEnabled() bool {
	if !setting.WechatPayEnabled {
		return false
	}
	if !isPaymentComplianceConfirmed() {
		return false
	}
	if !isWechatWebhookConfigured() ||
		strings.TrimSpace(setting.WechatPaySerialNo) == "" ||
		strings.TrimSpace(setting.WechatPayPrivateKey) == "" {
		return false
	}
	// 支付下单只依赖支付成功回调地址；退款回调地址在退款申请时使用，
	// 未配置时仍可通过主动查询对账收敛，因此不阻止支付方式展示。
	notifyURL, _ := wechatNotifyURLs()
	return setting.ValidateWechatNotifyURL(notifyURL) == nil
}

func isBankTransferTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	if !setting.BankTransferEnabled {
		return false
	}
	return setting.IsBankTransferConfigComplete(
		setting.BankTransferAccountName,
		setting.BankTransferBankName,
		setting.BankTransferAccountNumber,
	)
}

func isStripeTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	return strings.TrimSpace(setting.StripeApiSecret) != "" &&
		strings.TrimSpace(setting.StripeWebhookSecret) != "" &&
		strings.TrimSpace(setting.StripePriceId) != ""
}

func isStripeWebhookConfigured() bool {
	return strings.TrimSpace(setting.StripeWebhookSecret) != ""
}

func isStripeWebhookEnabled() bool {
	return isStripeTopUpEnabled()
}

func isCreemTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	products := strings.TrimSpace(setting.CreemProducts)
	return strings.TrimSpace(setting.CreemApiKey) != "" &&
		products != "" &&
		products != "[]"
}

func isCreemWebhookConfigured() bool {
	return strings.TrimSpace(setting.CreemWebhookSecret) != ""
}

func isCreemWebhookEnabled() bool {
	return isCreemTopUpEnabled() && isCreemWebhookConfigured()
}

func isWaffoTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	if !setting.WaffoEnabled {
		return false
	}

	return isWaffoWebhookConfigured()
}

func isWaffoWebhookConfigured() bool {
	if setting.WaffoSandbox {
		return strings.TrimSpace(setting.WaffoSandboxApiKey) != "" &&
			strings.TrimSpace(setting.WaffoSandboxPrivateKey) != "" &&
			strings.TrimSpace(setting.WaffoSandboxPublicCert) != ""
	}

	return strings.TrimSpace(setting.WaffoApiKey) != "" &&
		strings.TrimSpace(setting.WaffoPrivateKey) != "" &&
		strings.TrimSpace(setting.WaffoPublicCert) != ""
}

func isWaffoWebhookEnabled() bool {
	return isWaffoTopUpEnabled()
}

func isWaffoPancakeTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	// Presence-of-credentials = enabled. Webhook public keys ship inside
	// the SDK; mode (test/prod) is read from each event.
	return strings.TrimSpace(setting.WaffoPancakeMerchantID) != "" &&
		strings.TrimSpace(setting.WaffoPancakePrivateKey) != "" &&
		strings.TrimSpace(setting.WaffoPancakeProductID) != ""
}

func isWaffoPancakeWebhookConfigured() bool {
	return isWaffoPancakeTopUpEnabled()
}

func isWaffoPancakeWebhookEnabled() bool {
	return isWaffoPancakeTopUpEnabled()
}

func isEpayTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	return isEpayWebhookConfigured() && len(operation_setting.PayMethods) > 0
}

func isEpayWebhookConfigured() bool {
	if strings.TrimSpace(operation_setting.PayAddress) == "" || strings.TrimSpace(operation_setting.EpayId) == "" {
		return false
	}
	if paymentSetting := operation_setting.GetPaymentSetting(); paymentSetting.EpaySignType == operation_setting.EpaySignTypeRSA {
		return strings.TrimSpace(paymentSetting.EpayMerchantPrivateKey) != "" &&
			strings.TrimSpace(paymentSetting.EpayPlatformPublicKey) != ""
	}
	return strings.TrimSpace(operation_setting.EpayKey) != ""
}

func isEpayWebhookEnabled() bool {
	return isEpayTopUpEnabled()
}
