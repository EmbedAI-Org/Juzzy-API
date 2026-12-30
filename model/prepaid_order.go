package model

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	PrepaidOrderStatusPending         = "pending"
	PrepaidOrderStatusPaid            = "paid"
	PrepaidOrderStatusFailed          = "failed"
	PrepaidOrderStatusRefunded        = "refunded"
	PrepaidOrderStatusPartialRefunded = "partial_refunded"
	PrepaidOrderStatusExpired         = "expired"

	maxPrepaidOrderCodes = 1000
)

var (
	ErrPrepaidOrderInvalid       = common.NewMessage("invalid prepaid order request")
	ErrPrepaidOrderNotFound      = common.NewMessage("prepaid order not found")
	ErrPrepaidOrderNotPaid       = common.NewMessage("prepaid order is not paid")
	ErrPrepaidOrderStatusInvalid = common.NewMessage("prepaid order status does not allow this operation")
	ErrPrepaidOrderNotRefundable = common.NewMessage("prepaid order has no un-redeemed codes to refund")
)

// MerchantPrepaidOrder is a tenant owner's paid purchase of redemption codes.
// Codes only become usable after payment activation for the actual net amount.
type MerchantPrepaidOrder struct {
	Id                int64  `json:"id" gorm:"primaryKey"`
	TenantId          int64  `json:"tenant_id" gorm:"not null;index"`
	OwnerUserId       int    `json:"owner_user_id" gorm:"not null;default:0"`
	TradeNo           string `json:"trade_no" gorm:"type:varchar(128);not null;uniqueIndex:ux_prepaid_order_type_trade,priority:2"`
	OrderType         string `json:"order_type" gorm:"type:varchar(32);not null;default:'merchant_prepaid';uniqueIndex:ux_prepaid_order_type_trade,priority:1"`
	Name              string `json:"name" gorm:"type:varchar(128)"`
	Count             int    `json:"count" gorm:"not null;default:0"`
	UnitAmountMinor   int64  `json:"unit_amount_minor" gorm:"type:bigint;not null;default:0"`
	NetCollectedMinor int64  `json:"net_collected_minor" gorm:"type:bigint;not null;default:0"`
	RefundedMinor     int64  `json:"refunded_minor" gorm:"type:bigint;not null;default:0"`
	TotalQuota        int64  `json:"total_quota" gorm:"type:bigint;not null;default:0"`
	IssuedQuota       int64  `json:"issued_quota" gorm:"type:bigint;not null;default:0"`
	RedeemedCount     int    `json:"redeemed_count" gorm:"not null;default:0"`
	ExpiredTime       int64  `json:"expired_time" gorm:"type:bigint;not null;default:0"`
	PaymentMethod     string `json:"payment_method" gorm:"type:varchar(50)"`
	PaymentProvider   string `json:"payment_provider" gorm:"type:varchar(50)"`
	Status            string `json:"status" gorm:"type:varchar(32);not null;index"`
	PaidAt            int64  `json:"paid_at" gorm:"type:bigint;not null;default:0"`
	CreatedAt         int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	UpdatedAt         int64  `json:"updated_at" gorm:"autoUpdateTime:column:updated_at"`
}

func (MerchantPrepaidOrder) TableName() string {
	return "merchant_prepaid_orders"
}

type PrepaidOrderRequest struct {
	TenantId        int64
	OwnerUserId     int
	Name            string
	Count           int
	UnitAmountMinor int64
	ExpiredTime     int64
	PaymentMethod   string
	PaymentProvider string
}

func CreatePrepaidOrder(req PrepaidOrderRequest) (*MerchantPrepaidOrder, error) {
	if req.TenantId <= 0 || req.Count <= 0 || req.Count > maxPrepaidOrderCodes || req.UnitAmountMinor <= 0 {
		return nil, ErrPrepaidOrderInvalid
	}
	if req.ExpiredTime != 0 && req.ExpiredTime < common.GetTimestamp() {
		return nil, common.NewMessage("Expiration time cannot be earlier than current time")
	}
	if req.PaymentProvider == "" {
		req.PaymentProvider = PaymentProviderEpay
	}
	if req.PaymentMethod == "" {
		return nil, ErrPrepaidOrderInvalid
	}
	unitQuota, err := MinorToQuotaStrict(req.UnitAmountMinor)
	if err != nil {
		return nil, err
	}
	totalMinor := req.UnitAmountMinor * int64(req.Count)
	if totalMinor/req.UnitAmountMinor != int64(req.Count) {
		return nil, ErrPrepaidOrderInvalid
	}
	totalQuota, err := MinorToQuotaStrict(totalMinor)
	if err != nil {
		return nil, err
	}
	if totalQuota < unitQuota {
		return nil, ErrPrepaidOrderInvalid
	}
	order := &MerchantPrepaidOrder{
		TenantId:        req.TenantId,
		OwnerUserId:     req.OwnerUserId,
		TradeNo:         fmt.Sprintf("MP%dNO%d%s", req.TenantId, time.Now().UnixNano(), common.GetRandomString(6)),
		OrderType:       PaymentOrderTypeMerchantPrepaid,
		Name:            strings.TrimSpace(req.Name),
		Count:           req.Count,
		UnitAmountMinor: req.UnitAmountMinor,
		TotalQuota:      totalQuota,
		ExpiredTime:     req.ExpiredTime,
		PaymentMethod:   req.PaymentMethod,
		PaymentProvider: req.PaymentProvider,
		Status:          PrepaidOrderStatusPending,
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(order).Error; err != nil {
			if isUniqueConstraintError(err) {
				return ErrPaymentOrderKeyExists
			}
			return err
		}
		return CreatePaymentOrderKeyTx(tx, &PaymentOrderKey{
			TenantId:   order.TenantId,
			OrderType:  PaymentOrderTypeMerchantPrepaid,
			TradeNo:    order.TradeNo,
			OrderTable: PaymentOrderTableMerchantPrepaid,
			OrderId:    order.Id,
		})
	})
	if err != nil {
		return nil, err
	}
	return order, nil
}

// CompleteMerchantPrepaidOrder activates a paid prepaid order using the verified
// net collected amount. Only floor(net / unit_amount) codes become usable; the
// rest stay disabled. Activation is idempotent under the order row lock.
func CompleteMerchantPrepaidOrder(orderType, tradeNo, expectedProvider string, verifiedMinor int64, actualPaymentMethod string) (*MerchantPrepaidOrder, error) {
	if verifiedMinor <= 0 {
		return nil, ErrInvalidTopUpQuota
	}
	order := &MerchantPrepaidOrder{}
	err := DB.Transaction(func(tx *gorm.DB) error {
		key, err := FindPaymentOrderKeyTx(tx, orderType, tradeNo)
		if err != nil {
			return err
		}
		if key.OrderType != PaymentOrderTypeMerchantPrepaid || key.OrderTable != PaymentOrderTableMerchantPrepaid {
			return ErrPaymentOrderTypeUnsupported
		}
		if err := lockForUpdate(tx).Where("id = ?", key.OrderId).First(order).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPrepaidOrderNotFound
			}
			return err
		}
		if order.TenantId != key.TenantId {
			return ErrPaymentOrderTenantMismatch
		}
		if expectedProvider != "" && order.PaymentProvider != expectedProvider {
			return ErrPaymentMethodMismatch
		}
		if order.Status == PrepaidOrderStatusPaid || order.Status == PrepaidOrderStatusPartialRefunded {
			return nil
		}
		if order.Status != PrepaidOrderStatusPending {
			return ErrPrepaidOrderStatusInvalid
		}
		if actualPaymentMethod != "" {
			order.PaymentMethod = actualPaymentMethod
		}
		activatable := int(verifiedMinor / order.UnitAmountMinor)
		if activatable > order.Count {
			activatable = order.Count
		}
		now := common.GetTimestamp()
		for i := 0; i < order.Count; i++ {
			status := common.RedemptionCodeStatusDisabled
			if i < activatable {
				status = common.RedemptionCodeStatusEnabled
			}
			code := &Redemption{
				TenantId:          order.TenantId,
				Key:               common.GetRandomString(32),
				Status:            status,
				Name:              order.Name,
				Quota:             order.TotalQuota / int64(order.Count),
				SourceType:        WalletLotSourceMerchantPrepaid,
				SourceOrderId:     order.Id,
				NetCollectedMinor: order.UnitAmountMinor,
				UnitAmountMinor:   order.UnitAmountMinor,
				CreatedTime:       now,
				ExpiredTime:       order.ExpiredTime,
			}
			if err := tx.Create(code).Error; err != nil {
				return err
			}
		}
		order.NetCollectedMinor = verifiedMinor
		order.IssuedQuota = int64(activatable) * (order.TotalQuota / int64(order.Count))
		order.PaidAt = now
		order.Status = PrepaidOrderStatusPaid
		return tx.Save(order).Error
	})
	if err != nil {
		return nil, err
	}
	return order, nil
}

func FindMerchantPrepaidOrderById(id int64) (*MerchantPrepaidOrder, error) {
	if id <= 0 {
		return nil, ErrPrepaidOrderNotFound
	}
	var order MerchantPrepaidOrder
	if err := DB.First(&order, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPrepaidOrderNotFound
		}
		return nil, err
	}
	return &order, nil
}

func ListMerchantPrepaidOrders(tenantID int64, startIdx, num int) ([]*MerchantPrepaidOrder, int64, error) {
	if tenantID <= 0 {
		return nil, 0, ErrPrepaidOrderInvalid
	}
	if startIdx < 0 {
		startIdx = 0
	}
	if num <= 0 || num > 200 {
		num = 20
	}
	var total int64
	query := DB.Model(&MerchantPrepaidOrder{}).Where("tenant_id = ?", tenantID)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []*MerchantPrepaidOrder
	if err := query.Order("id desc").Limit(num).Offset(startIdx).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// RefundPrepaidOrder refunds only un-redeemed codes of a paid order. Redeemed
// codes cannot be refunded or invalidated into a refund, and repeated calls
// cannot refund the same code twice.
func RefundPrepaidOrder(tenantID int64, id int64, reason string) (*MerchantPrepaidOrder, int64, error) {
	if tenantID <= 0 || id <= 0 {
		return nil, 0, ErrPrepaidOrderNotFound
	}
	order := &MerchantPrepaidOrder{}
	var refundMinor int64
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("id = ? AND tenant_id = ?", id, tenantID).First(order).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPrepaidOrderNotFound
			}
			return err
		}
		if order.Status != PrepaidOrderStatusPaid && order.Status != PrepaidOrderStatusPartialRefunded {
			return ErrPrepaidOrderNotPaid
		}
		var unused []Redemption
		if err := lockForUpdate(tx).
			Where("tenant_id = ? AND source_order_id = ? AND status = ? AND redeemed_time = 0 AND used_user_id = 0",
				order.TenantId, order.Id, common.RedemptionCodeStatusEnabled).
			Find(&unused).Error; err != nil {
			return err
		}
		if len(unused) == 0 {
			return ErrPrepaidOrderNotRefundable
		}
		refundMinor = int64(len(unused)) * order.UnitAmountMinor
		for _, code := range unused {
			if err := tx.Model(&Redemption{}).
				Where("id = ? AND status = ?", code.Id, common.RedemptionCodeStatusEnabled).
				Updates(map[string]any{"status": common.RedemptionCodeStatusDisabled}).Error; err != nil {
				return err
			}
		}
		order.RefundedMinor += refundMinor
		if order.NetCollectedMinor >= refundMinor {
			order.NetCollectedMinor -= refundMinor
		} else {
			order.NetCollectedMinor = 0
		}
		if order.IssuedQuota >= int64(len(unused))*codeUnitQuota(order) {
			order.IssuedQuota -= int64(len(unused)) * codeUnitQuota(order)
		} else {
			order.IssuedQuota = 0
		}
		if order.RedeemedCount <= 0 {
			order.Status = PrepaidOrderStatusRefunded
		} else {
			order.Status = PrepaidOrderStatusPartialRefunded
		}
		if strings.TrimSpace(reason) != "" {
			order.Name = order.Name
		}
		return tx.Save(order).Error
	})
	if err != nil {
		return nil, 0, err
	}
	return order, refundMinor, nil
}

func codeUnitQuota(order *MerchantPrepaidOrder) int64 {
	if order == nil || order.Count <= 0 {
		return 0
	}
	return order.TotalQuota / int64(order.Count)
}
