package setting

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
)

// 公对公转账充值配置。收款信息会在用户选择对公转账时展示，均非密钥项。
var (
	BankTransferEnabled       = false
	BankTransferAccountName   = ""
	BankTransferBankName      = ""
	BankTransferAccountNumber = ""
	BankTransferBankCode      = ""
	BankTransferInstructions  = ""
	BankTransferMinTopUp      = 1
)

// IsBankTransferAccountNumberValid 校验对公收款账号格式（6-32 位数字）。
func IsBankTransferAccountNumberValid(value string) bool {
	v := strings.TrimSpace(value)
	if len(v) < 6 || len(v) > 32 {
		return false
	}
	for _, r := range v {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// IsBankTransferBankCodeValid 校验可选联行号格式（6-20 位数字）。
func IsBankTransferBankCodeValid(value string) bool {
	v := strings.TrimSpace(value)
	if v == "" {
		return true
	}
	if len(v) < 6 || len(v) > 20 {
		return false
	}
	for _, r := range v {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// IsBankTransferConfigComplete 判断启用公对公转账所需的必填收款信息是否完整有效。
func IsBankTransferConfigComplete(accountName, bankName, accountNumber string) bool {
	return strings.TrimSpace(accountName) != "" &&
		strings.TrimSpace(bankName) != "" &&
		IsBankTransferAccountNumberValid(accountNumber)
}

// ValidateBankTransferOption 在保存配置前校验公对公转账相关选项。
func ValidateBankTransferOption(key, value string) error {
	switch key {
	case "BankTransferEnabled":
		if value != "true" && value != "false" {
			return common.NewMessage("Bank transfer boolean options must be true or false")
		}
	case "BankTransferAccountName", "BankTransferBankName":
		v := strings.TrimSpace(value)
		if v != "" && (utf8.RuneCountInString(v) > 128 || strings.ContainsAny(v, "\r\n\t")) {
			return common.NewMessage("Bank transfer account configuration format is invalid")
		}
	case "BankTransferAccountNumber":
		v := strings.TrimSpace(value)
		if v != "" && !IsBankTransferAccountNumberValid(v) {
			return common.NewMessage("The bank transfer receiving account number is invalid")
		}
	case "BankTransferBankCode":
		v := strings.TrimSpace(value)
		if !IsBankTransferBankCodeValid(v) {
			return common.NewMessage("The bank transfer bank code is invalid")
		}
	case "BankTransferInstructions":
		v := strings.TrimSpace(value)
		if utf8.RuneCountInString(v) > 2000 {
			return common.NewMessage("Bank transfer instructions cannot exceed 2000 characters")
		}
	case "BankTransferMinTopUp":
		v, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || v < 1 {
			return common.NewMessage("Bank transfer minimum top-up must be a positive integer")
		}
	}
	return nil
}
