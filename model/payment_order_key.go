package model

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	PaymentOrderTypeTopUp           = "topup"
	PaymentOrderTypeMerchantPrepaid = "merchant_prepaid"

	PaymentOrderTableTopUp           = "top_ups"
	PaymentOrderTableMerchantPrepaid = "merchant_prepaid_orders"
)

var (
	ErrPaymentOrderKeyExists       = common.NewMessage("payment order key already exists")
	ErrPaymentOrderKeyInvalid      = common.NewMessage("invalid payment order key")
	ErrPaymentOrderKeyNotFound     = common.NewMessage("payment order not found")
	ErrPaymentOrderTenantMismatch  = common.NewMessage("payment order tenant mismatch")
	ErrPaymentOrderTypeUnsupported = common.NewMessage("payment order type is not supported")
	ErrPaymentAmountMismatch       = common.NewMessage("payment amount does not match order snapshot")
)

// PaymentOrderKey is the global cross-table order lookup. (order_type, trade_no)
// is unique across top-up and merchant prepaid orders so a verified webhook event
// always resolves exactly one business order, independent of trade number text.
type PaymentOrderKey struct {
	Id         int64  `json:"id" gorm:"primaryKey"`
	TenantId   int64  `json:"tenant_id" gorm:"not null;index"`
	OrderType  string `json:"order_type" gorm:"type:varchar(32);not null;uniqueIndex:ux_order_type_trade,priority:1"`
	TradeNo    string `json:"trade_no" gorm:"type:varchar(128);not null;uniqueIndex:ux_order_type_trade,priority:2"`
	OrderTable string `json:"order_table" gorm:"type:varchar(64);not null;uniqueIndex:ux_order_table_id,priority:1"`
	OrderId    int64  `json:"order_id" gorm:"not null;uniqueIndex:ux_order_table_id,priority:2"`
	CreatedAt  int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

func (PaymentOrderKey) TableName() string {
	return "payment_order_keys"
}

func NormalizePaymentOrderType(orderType string) (string, error) {
	switch strings.TrimSpace(orderType) {
	case PaymentOrderTypeTopUp:
		return PaymentOrderTypeTopUp, nil
	case PaymentOrderTypeMerchantPrepaid:
		return PaymentOrderTypeMerchantPrepaid, nil
	default:
		return "", ErrPaymentOrderTypeUnsupported
	}
}

func CreatePaymentOrderKeyTx(tx *gorm.DB, key *PaymentOrderKey) error {
	if tx == nil || key == nil {
		return ErrPaymentOrderKeyInvalid
	}
	orderType, err := NormalizePaymentOrderType(key.OrderType)
	if err != nil {
		return err
	}
	key.OrderType = orderType
	key.TradeNo = strings.TrimSpace(key.TradeNo)
	if key.TenantId <= 0 || key.TradeNo == "" || key.OrderId <= 0 || strings.TrimSpace(key.OrderTable) == "" {
		return ErrPaymentOrderKeyInvalid
	}
	if key.OrderType == PaymentOrderTypeTopUp && key.OrderTable != PaymentOrderTableTopUp {
		return ErrPaymentOrderKeyInvalid
	}
	if key.OrderType == PaymentOrderTypeMerchantPrepaid && key.OrderTable != PaymentOrderTableMerchantPrepaid {
		return ErrPaymentOrderKeyInvalid
	}
	if err := tx.Create(key).Error; err != nil {
		if isUniqueConstraintError(err) {
			return ErrPaymentOrderKeyExists
		}
		return err
	}
	return nil
}

// FindPaymentOrderKey resolves an order by its verified order type and trade
// number. Ordinary tenant model methods must not look orders up by trade number
// alone; callers must supply the order type validated from the signed event.
func FindPaymentOrderKey(orderType, tradeNo string) (*PaymentOrderKey, error) {
	normalized, err := NormalizePaymentOrderType(orderType)
	if err != nil {
		return nil, err
	}
	tradeNo = strings.TrimSpace(tradeNo)
	if tradeNo == "" {
		return nil, ErrPaymentOrderKeyInvalid
	}
	var key PaymentOrderKey
	if err := DB.Where("order_type = ? AND trade_no = ?", normalized, tradeNo).First(&key).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrPaymentOrderKeyNotFound
		}
		return nil, err
	}
	return &key, nil
}

// FindPaymentOrderKeyTx is the transaction-scoped form used inside webhook
// settlement so order resolution and status changes share one snapshot.
func FindPaymentOrderKeyTx(tx *gorm.DB, orderType, tradeNo string) (*PaymentOrderKey, error) {
	normalized, err := NormalizePaymentOrderType(orderType)
	if err != nil {
		return nil, err
	}
	var key PaymentOrderKey
	if err := tx.Where("order_type = ? AND trade_no = ?", normalized, strings.TrimSpace(tradeNo)).First(&key).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrPaymentOrderKeyNotFound
		}
		return nil, err
	}
	return &key, nil
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "unique constraint failed") ||
		strings.Contains(msg, "duplicate entry")
}
