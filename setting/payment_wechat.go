package setting

import (
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-pay/crypto/xpem"
)

// 微信支付 Native 直连（普通商户 APIv3）配置。
// 商户 API 私钥、APIv3 密钥为敏感项，仅保存于服务端且不回显。
var (
	WechatPayEnabled            = false
	WechatPayMchID              = ""
	WechatPayAppID              = ""
	WechatPaySerialNo           = "" // 商户 API 证书序列号
	WechatPayPrivateKey         = "" // 商户 API 证书私钥 PEM
	WechatPayAPIv3Key           = "" // APIv3 密钥，固定 32 字节
	WechatPayPublicKeyPEM       = "" // 微信支付公钥 PEM
	WechatPayPublicKeyID        = "" // 微信支付公钥 ID，保留 PUB_KEY_ID_ 前缀
	WechatNotifyURL             = "" // 可选；留空时使用 <CallbackAddress>/api/wechat/notify
	WechatRefundNotifyURL       = "" // 可选；留空时使用 <CallbackAddress>/api/wechat/refund-notify
	WechatMinTopUp              = 1
	WechatLatePaymentGraceHours = 24
)

// ResolveWechatNotifyURL 返回配置的微信支付回调地址，留空时从回调基础地址推导。
func ResolveWechatNotifyURL(notifyURL, callbackBase string) string {
	if u := strings.TrimSpace(notifyURL); u != "" {
		return u
	}
	base := strings.TrimRight(strings.TrimSpace(callbackBase), "/")
	if base == "" {
		return ""
	}
	return base + "/api/wechat/notify"
}

// ResolveWechatRefundNotifyURL 返回配置的微信支付退款回调地址，留空时从回调基础地址推导。
func ResolveWechatRefundNotifyURL(notifyURL, callbackBase string) string {
	if u := strings.TrimSpace(notifyURL); u != "" {
		return u
	}
	base := strings.TrimRight(strings.TrimSpace(callbackBase), "/")
	if base == "" {
		return ""
	}
	return base + "/api/wechat/refund-notify"
}

// ValidateWechatNotifyURL 校验微信支付回调地址必须是公网可访问的 HTTPS 地址，
// 且不能携带查询参数或 fragment。微信支付不接受内网/本地地址作为回调地址。
func ValidateWechatNotifyURL(rawURL string) error {
	invalid := common.NewMessage("WeChat Pay Notify URL must be a public HTTPS URL without query parameters or fragment")
	v := strings.TrimSpace(rawURL)
	if v == "" {
		return invalid
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "https" || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return invalid
	}
	host := u.Hostname()
	if host == "" {
		return invalid
	}
	if strings.Contains(host, " ") {
		return invalid
	}
	lowerHost := strings.ToLower(strings.TrimSuffix(host, "."))
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") ||
		strings.HasSuffix(lowerHost, ".local") {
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

func isWechatPublicKeyIDValid(value string) bool {
	if value == "" || len(value) > 64 || !strings.HasPrefix(value, "PUB_KEY_ID_") {
		return false
	}
	for _, r := range value {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' {
			continue
		}
		return false
	}
	return len(value) > len("PUB_KEY_ID_")
}

func isWechatMerchantSerialValid(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for _, r := range value {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

// ValidateWechatOption 在保存配置前校验微信支付相关选项。
func ValidateWechatOption(key, value string) error {
	switch key {
	case "WechatPayEnabled":
		if value != "true" && value != "false" {
			return common.NewMessage("WeChat Pay boolean options must be true or false")
		}
	case "WechatMinTopUp":
		v, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || v < 1 {
			return common.NewMessage("WeChat Pay minimum top-up must be a positive integer")
		}
	case "WechatLatePaymentGraceHours":
		v, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || v < 0 || v > 24*30 {
			return common.NewMessage("WeChat Pay late payment grace hours must be an integer between 0 and 720")
		}
	case "WechatNotifyURL", "WechatRefundNotifyURL":
		v := strings.TrimSpace(value)
		if v == "" {
			return nil
		}
		if err := ValidateWechatNotifyURL(v); err != nil {
			return err
		}
	case "WechatPayMchID", "WechatPayAppID":
		v := strings.TrimSpace(value)
		if v != "" && (len(v) > 32 || strings.ContainsAny(v, " \t\r\n")) {
			return common.NewMessage("WeChat Pay merchant configuration format is invalid")
		}
	case "WechatPaySerialNo":
		v := strings.TrimSpace(value)
		if v != "" && !isWechatMerchantSerialValid(v) {
			return common.NewMessage("The WeChat Pay merchant certificate serial number is invalid")
		}
	case "WechatPayPrivateKey":
		v := strings.TrimSpace(value)
		if v == "" {
			return nil
		}
		if _, err := xpem.DecodePrivateKey([]byte(NormalizeWechatPrivateKeyPEM(v))); err != nil {
			return common.NewMessage("The WeChat Pay merchant private key is invalid")
		}
	case "WechatPayAPIv3Key":
		v := strings.TrimSpace(value)
		if v != "" && len([]byte(v)) != 32 {
			return common.NewMessage("The WeChat Pay APIv3 key must be 32 bytes")
		}
	case "WechatPayPublicKeyPEM":
		v := strings.TrimSpace(value)
		if v == "" {
			return nil
		}
		if _, err := xpem.DecodePublicKey([]byte(v)); err != nil {
			return common.NewMessage("The WeChat Pay public key is invalid")
		}
	case "WechatPayPublicKeyID":
		v := strings.TrimSpace(value)
		if v != "" && !isWechatPublicKeyIDValid(v) {
			return common.NewMessage("The WeChat Pay public key ID must start with PUB_KEY_ID_ and contain only letters, digits, or underscores")
		}
	}
	return nil
}

// NormalizeWechatPrivateKeyPEM 兼容浏览器单行输入框粘贴 PEM 时丢失换行的情况，
// 去掉头尾空白后重新按 64 字符换行；无法解析时原样返回交由校验报错。
func NormalizeWechatPrivateKeyPEM(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return v
	}
	if _, err := xpem.DecodePrivateKey([]byte(v)); err == nil {
		return v
	}
	compact := strings.ReplaceAll(v, "\r", "")
	beginIdx := strings.Index(compact, "-----BEGIN ")
	if beginIdx < 0 {
		return v
	}
	headerRest := compact[beginIdx+len("-----"):]
	headerDelim := strings.Index(headerRest, "-----")
	if headerDelim < 0 {
		return v
	}
	headerEnd := beginIdx + len("-----") + headerDelim + len("-----")
	header := compact[beginIdx:headerEnd]
	rest := compact[headerEnd:]
	endIdx := strings.Index(rest, "-----END ")
	if endIdx < 0 {
		return v
	}
	footer := rest[endIdx:]
	footerRest := footer[len("-----"):]
	footerDelim := strings.Index(footerRest, "-----")
	if footerDelim < 0 {
		return v
	}
	footerEnd := len("-----") + footerDelim + len("-----")
	footer = footer[:footerEnd]
	body := rest[:endIdx]
	body = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, body)
	if body == "" {
		return v
	}
	var builder strings.Builder
	builder.WriteString(header)
	builder.WriteByte('\n')
	for len(body) > 64 {
		builder.WriteString(body[:64])
		builder.WriteByte('\n')
		body = body[64:]
	}
	builder.WriteString(body)
	builder.WriteByte('\n')
	builder.WriteString(footer)
	builder.WriteByte('\n')
	candidate := builder.String()
	if _, err := xpem.DecodePrivateKey([]byte(candidate)); err != nil {
		return v
	}
	return candidate
}
