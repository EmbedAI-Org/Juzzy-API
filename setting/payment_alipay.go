package setting

import (
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-pay/crypto/xpem"
	"github.com/go-pay/crypto/xrsa"
	"github.com/go-pay/gopay/alipay"
)

// 支付宝直连（openapi.alipay.com / 沙箱）配置。
// AlipaySandbox=true 时使用支付宝沙箱网关，正式上线时关闭。
var (
	AlipayEnabled    = false
	AlipaySandbox    = true
	AlipayAppID      = ""
	AlipayPrivateKey = "" // 应用私钥（RSA2），敏感项，不回显
	AlipayAppCert    = "" // 应用公钥证书 appCertPublicKey_xxx.crt 内容
	AlipayRootCert   = "" // 支付宝根证书 alipayRootCert.crt 内容
	AlipayPublicCert = "" // 支付宝公钥证书 alipayCertPublicKey_RSA2.crt 内容
	AlipayNotifyURL  = "" // 可选；留空时使用 <CallbackAddress>/api/alipay/notify
	AlipayMinTopUp   = 1
	// AlipayLatePaymentGraceHours 订单创建后多少小时内允许本地 expired 订单按支付宝
	// 成功结果自动补入账；0 表示关闭迟到支付自动入账。
	AlipayLatePaymentGraceHours = 24
	// AlipayRefundBalanceThresholdPercent 普通同意退款所需的余额判定百分比（1-100）。
	AlipayRefundBalanceThresholdPercent = 98
)

// ResolveAlipayNotifyURL returns the configured notify URL, or derives it
// from the callback base address when it is left blank.
func ResolveAlipayNotifyURL(notifyURL, callbackBase string) string {
	if u := strings.TrimSpace(notifyURL); u != "" {
		return u
	}
	base := strings.TrimRight(strings.TrimSpace(callbackBase), "/")
	if base == "" {
		return ""
	}
	return base + "/api/alipay/notify"
}

// ValidateAlipayProductionNotifyURL requires a public http(s) notify URL for
// production payments so settlement does not depend on browser polling alone.
func ValidateAlipayProductionNotifyURL(rawURL string) error {
	invalid := common.NewMessage("Alipay production mode requires a public http(s) Notify URL")
	v := strings.TrimSpace(rawURL)
	if v == "" {
		return invalid
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return invalid
	}
	host := u.Hostname()
	if host == "" {
		return invalid
	}
	lowerHost := strings.ToLower(strings.TrimSuffix(host, "."))
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") {
		return invalid
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() ||
			ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			return invalid
		}
	}
	return nil
}

// ValidateAlipayOption 在保存配置前校验支付宝相关选项，提前拦住格式错误的密钥/证书。
func ValidateAlipayOption(key, value string) error {
	switch key {
	case "AlipayEnabled", "AlipaySandbox":
		if value != "true" && value != "false" {
			return common.NewMessage("Alipay boolean options must be true or false")
		}
	case "AlipayMinTopUp":
		v, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || v < 1 {
			return common.NewMessage("Alipay minimum top-up must be a positive integer")
		}
	case "AlipayLatePaymentGraceHours":
		v, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || v < 0 || v > 24*30 {
			return common.NewMessage("Alipay late payment grace hours must be an integer between 0 and 720")
		}
	case "AlipayRefundBalanceThresholdPercent":
		v, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || v < 1 || v > 100 {
			return common.NewMessage("Alipay refund balance threshold percent must be an integer between 1 and 100")
		}
	case "AlipayNotifyURL":
		v := strings.TrimSpace(value)
		if v != "" {
			u, err := url.Parse(v)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return common.NewMessage("Alipay notify URL must be a valid http(s) URL")
			}
		}
	case "AlipayPrivateKey":
		v := strings.TrimSpace(value)
		if v == "" {
			return nil
		}
		pemKey := xrsa.FormatAlipayPrivateKey(v)
		if _, err := xpem.DecodePrivateKey([]byte(pemKey)); err != nil {
			return common.NewMessage("The Alipay private key is invalid")
		}
	case "AlipayAppCert":
		v := strings.TrimSpace(value)
		if v == "" {
			return nil
		}
		if _, err := alipay.GetCertSN([]byte(v)); err != nil {
			return common.NewMessage("The Alipay app public certificate is invalid")
		}
	case "AlipayRootCert":
		v := strings.TrimSpace(value)
		if v == "" {
			return nil
		}
		if _, err := alipay.GetRootCertSN([]byte(v)); err != nil {
			return common.NewMessage("The Alipay root certificate is invalid")
		}
	case "AlipayPublicCert":
		v := strings.TrimSpace(value)
		if v == "" {
			return nil
		}
		if _, err := alipay.GetCertSN([]byte(v)); err != nil {
			return common.NewMessage("The Alipay public certificate is invalid")
		}
	}
	return nil
}
