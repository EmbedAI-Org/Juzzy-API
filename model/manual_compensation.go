package model

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const compensationLimitConfigSingletonID int64 = 1

var (
	ErrCompensationDisabled              = common.NewMessage("manual compensation is disabled until both single and monthly limits are configured")
	ErrCompensationLimitInvalid          = common.NewMessage("single compensation limit must not exceed monthly limit and both must be non-negative")
	ErrCompensationSingleLimitExceeded   = common.NewMessage("manual compensation exceeds single transaction limit")
	ErrCompensationMonthlyLimitExceeded  = common.NewMessage("manual compensation exceeds monthly platform limit")
	ErrCompensationReasonRequired        = common.NewMessage("compensation reason is required")
	ErrCompensationIdempotencyRequired   = common.NewMessage("idempotency key is required")
	ErrCompensationIdempotencyConflict   = common.NewMessage("idempotency key already used with different parameters")
	ErrCompensationTenantMismatch        = common.NewMessage("target user does not belong to target tenant")
	ErrCompensationInvalidQuota          = common.NewMessage("compensation quota must be a positive integer")
	ErrCompensationTargetInvalid         = common.NewMessage("target tenant and user are required")
)

// CompensationNowFunc returns the current time for monthly usage bucketing.
// Tests may override it to verify Asia/Shanghai midnight month boundaries.
var CompensationNowFunc = time.Now

var shanghaiLocation = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("Asia/Shanghai", 8*3600)
	}
	return loc
}()

func CurrentCompensationMonth() string {
	return CompensationMonthForTime(CompensationNowFunc())
}

func CompensationMonthForTime(t time.Time) string {
	return t.In(shanghaiLocation).Format("2006-01")
}

type ManualCompensation struct {
	Id                 int64  `json:"id" gorm:"primaryKey"`
	TenantId           int64  `json:"tenant_id" gorm:"not null;index"`
	UserId             int    `json:"user_id" gorm:"not null;index"`
	Quota              int64  `json:"quota" gorm:"type:bigint;not null"`
	Reason             string `json:"reason" gorm:"type:text;not null"`
	IdempotencyKey     string `json:"idempotency_key" gorm:"type:varchar(128);not null;uniqueIndex"`
	OperatorUserId     int    `json:"operator_user_id" gorm:"not null"`
	LimitConfigVersion int64  `json:"limit_config_version" gorm:"not null"`
	UsageMonth         string `json:"usage_month" gorm:"type:varchar(7);not null;index"`
	FundingLotId       int64  `json:"funding_lot_id" gorm:"not null"`
	AuditRef           string `json:"audit_ref" gorm:"type:varchar(128)"`
	CreatedAt          int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	TenantName         string `json:"tenant_name" gorm:"-"`
	TenantCode         string `json:"tenant_code" gorm:"-"`
	Username           string `json:"username" gorm:"-"`
	OperatorUsername   string `json:"operator_username" gorm:"-"`
}

func (ManualCompensation) TableName() string {
	return "manual_compensations"
}

type CompensationMonthlyUsage struct {
	Id         int64  `json:"id" gorm:"primaryKey"`
	UsageMonth string `json:"usage_month" gorm:"type:varchar(7);not null;uniqueIndex"`
	UsedQuota  int64  `json:"used_quota" gorm:"type:bigint;not null;default:0"`
	Version    int64  `json:"version" gorm:"not null;default:1"`
	UpdatedAt  int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}

func (CompensationMonthlyUsage) TableName() string {
	return "compensation_monthly_usage"
}

type CompensationLimitConfig struct {
	Id                int64 `json:"id" gorm:"primaryKey"`
	SingleLimitMinor  int64 `json:"single_limit_minor" gorm:"type:bigint;not null;default:0"`
	MonthlyLimitMinor int64 `json:"monthly_limit_minor" gorm:"type:bigint;not null;default:0"`
	Version           int64 `json:"version" gorm:"not null;default:1"`
	UpdatedBy         int   `json:"updated_by"`
	UpdatedAt         int64 `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}

func (CompensationLimitConfig) TableName() string {
	return "compensation_limit_configs"
}

type ManualCompensationRequest struct {
	TenantId       int64
	UserId         int
	Quota          int64
	Reason         string
	IdempotencyKey string
	OperatorUserId int
	AuditRef       string
}

type CompensationLimitsStatus struct {
	SingleLimitMinor  int64  `json:"single_limit_minor"`
	MonthlyLimitMinor int64  `json:"monthly_limit_minor"`
	SingleLimitQuota  int64  `json:"single_limit_quota"`
	MonthlyLimitQuota int64  `json:"monthly_limit_quota"`
	Enabled           bool   `json:"enabled"`
	Month             string `json:"month"`
	UsedQuota         int64  `json:"used_quota"`
	UsedMinor         int64  `json:"used_minor"`
	RemainingQuota    int64  `json:"remaining_quota"`
	ConfigVersion     int64  `json:"config_version"`
}

func GetCompensationLimitsStatus() (*CompensationLimitsStatus, error) {
	if DB == nil {
		return nil, errors.New("database not initialized")
	}
	cfg, err := readCompensationLimitConfigTx(DB)
	if err != nil {
		return nil, err
	}
	month := CurrentCompensationMonth()
	var usage CompensationMonthlyUsage
	err = DB.Where("usage_month = ?", month).First(&usage).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	singleQuota, err := MinorToQuotaStrict(cfg.SingleLimitMinor)
	if err != nil {
		return nil, err
	}
	monthlyQuota, err := MinorToQuotaStrict(cfg.MonthlyLimitMinor)
	if err != nil {
		return nil, err
	}
	enabled := cfg.SingleLimitMinor > 0 && cfg.MonthlyLimitMinor > 0
	rem := int64(0)
	if enabled && monthlyQuota > usage.UsedQuota {
		rem = monthlyQuota - usage.UsedQuota
	}
	return &CompensationLimitsStatus{
		SingleLimitMinor:  cfg.SingleLimitMinor,
		MonthlyLimitMinor: cfg.MonthlyLimitMinor,
		SingleLimitQuota:  singleQuota,
		MonthlyLimitQuota: monthlyQuota,
		Enabled:           enabled,
		Month:             month,
		UsedQuota:         usage.UsedQuota,
		UsedMinor:         usage.UsedQuota / QuotaPerMinorUnit,
		RemainingQuota:    rem,
		ConfigVersion:     cfg.Version,
	}, nil
}

func readCompensationLimitConfigTx(tx *gorm.DB) (*CompensationLimitConfig, error) {
	var cfg CompensationLimitConfig
	err := tx.Where("id = ?", compensationLimitConfigSingletonID).First(&cfg).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &CompensationLimitConfig{
			Id:                compensationLimitConfigSingletonID,
			SingleLimitMinor:  0,
			MonthlyLimitMinor: 0,
			Version:           0,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	return &cfg, nil
}

func UpdateCompensationLimitConfig(singleLimitMinor, monthlyLimitMinor int64, operatorUserID int) (*CompensationLimitConfig, error) {
	if DB == nil {
		return nil, errors.New("database not initialized")
	}
	if singleLimitMinor < 0 || monthlyLimitMinor < 0 {
		return nil, ErrCompensationLimitInvalid
	}
	if singleLimitMinor > monthlyLimitMinor {
		return nil, ErrCompensationLimitInvalid
	}
	if _, err := MinorToQuotaStrict(singleLimitMinor); err != nil {
		return nil, ErrCompensationLimitInvalid
	}
	if _, err := MinorToQuotaStrict(monthlyLimitMinor); err != nil {
		return nil, ErrCompensationLimitInvalid
	}

	var saved CompensationLimitConfig
	err := DB.Transaction(func(tx *gorm.DB) error {
		var existing CompensationLimitConfig
		err := lockForUpdate(tx).Where("id = ?", compensationLimitConfigSingletonID).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			saved = CompensationLimitConfig{
				Id:                compensationLimitConfigSingletonID,
				SingleLimitMinor:  singleLimitMinor,
				MonthlyLimitMinor: monthlyLimitMinor,
				Version:           1,
				UpdatedBy:         operatorUserID,
			}
			return tx.Create(&saved).Error
		}
		if err != nil {
			return err
		}
		existing.SingleLimitMinor = singleLimitMinor
		existing.MonthlyLimitMinor = monthlyLimitMinor
		existing.Version++
		existing.UpdatedBy = operatorUserID
		if err := tx.Save(&existing).Error; err != nil {
			return err
		}
		saved = existing
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &saved, nil
}

func compensationMatchesRequest(existing *ManualCompensation, req ManualCompensationRequest) bool {
	return existing.TenantId == req.TenantId &&
		existing.UserId == req.UserId &&
		existing.Quota == req.Quota &&
		strings.TrimSpace(existing.Reason) == strings.TrimSpace(req.Reason)
}

// IssueManualCompensation atomically enforces Root-only dual limits (single & monthly
// platform-wide in Asia/Shanghai), idempotency, manual_compensation lot creation,
// P0 wallet projection invariant, and audit logging.
func IssueManualCompensation(req ManualCompensationRequest) (*ManualCompensation, *WalletFundingLot, bool, error) {
	if DB == nil {
		return nil, nil, false, errors.New("database not initialized")
	}
	req.Reason = strings.TrimSpace(req.Reason)
	req.IdempotencyKey = strings.TrimSpace(req.IdempotencyKey)
	if req.TenantId <= 0 || req.UserId <= 0 {
		return nil, nil, false, ErrCompensationTargetInvalid
	}
	if req.Quota <= 0 || common.ValidateWalletQuota(req.Quota) != nil {
		return nil, nil, false, ErrCompensationInvalidQuota
	}
	if req.Reason == "" {
		return nil, nil, false, ErrCompensationReasonRequired
	}
	if req.IdempotencyKey == "" {
		return nil, nil, false, ErrCompensationIdempotencyRequired
	}

	var comp ManualCompensation
	var lot WalletFundingLot
	var replay bool

	err := DB.Transaction(func(tx *gorm.DB) error {
		// 1. Check idempotency FIRST (cross-month retries return original record without charging new month).
		var existing ManualCompensation
		if err := tx.Where("idempotency_key = ?", req.IdempotencyKey).First(&existing).Error; err == nil {
			if !compensationMatchesRequest(&existing, req) {
				return ErrCompensationIdempotencyConflict
			}
			comp = existing
			replay = true
			if existing.FundingLotId > 0 {
				_ = tx.First(&lot, existing.FundingLotId).Error
			}
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// 2. Validate target tenant exists.
		var tenant Tenant
		if err := tx.First(&tenant, req.TenantId).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}

		// 3. Validate dual limits (both must be configured > 0; single <= monthly).
		cfg, err := readCompensationLimitConfigTx(tx)
		if err != nil {
			return err
		}
		if cfg.SingleLimitMinor <= 0 || cfg.MonthlyLimitMinor <= 0 {
			return ErrCompensationDisabled
		}
		if cfg.SingleLimitMinor > cfg.MonthlyLimitMinor {
			return ErrCompensationLimitInvalid
		}
		singleLimitQuota, err := MinorToQuotaStrict(cfg.SingleLimitMinor)
		if err != nil {
			return err
		}
		monthlyLimitQuota, err := MinorToQuotaStrict(cfg.MonthlyLimitMinor)
		if err != nil {
			return err
		}
		if req.Quota > singleLimitQuota {
			return ErrCompensationSingleLimitExceeded
		}

		// 4. Atomically reserve platform-wide Asia/Shanghai monthly compensation budget.
		month := CurrentCompensationMonth()
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "usage_month"}},
			DoNothing: true,
		}).Create(&CompensationMonthlyUsage{
			UsageMonth: month,
			UsedQuota:  0,
			Version:    1,
		}).Error; err != nil {
			return err
		}

		maxBefore := monthlyLimitQuota - req.Quota
		if maxBefore < 0 {
			return ErrCompensationMonthlyLimitExceeded
		}
		res := tx.Model(&CompensationMonthlyUsage{}).
			Where("usage_month = ? AND used_quota >= 0 AND used_quota <= ?", month, maxBefore).
			Updates(map[string]any{
				"used_quota": gorm.Expr("used_quota + ?", req.Quota),
				"version":    gorm.Expr("version + 1"),
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrCompensationMonthlyLimitExceeded
		}

		// 5. Lock user row and validate tenant ownership.
		user, err := lockUserForWalletTx(tx, req.TenantId, req.UserId)
		if err != nil {
			if errors.Is(err, ErrWalletTenantMismatch) {
				return ErrCompensationTenantMismatch
			}
			return err
		}

		// 6. Create compensation record first (unique idempotency_key acts as final concurrency fence).
		auditRef := strings.TrimSpace(req.AuditRef)
		if auditRef == "" {
			auditRef = fmt.Sprintf("comp:%s", req.IdempotencyKey)
		}
		record := ManualCompensation{
			TenantId:           user.TenantId,
			UserId:             user.Id,
			Quota:              req.Quota,
			Reason:             req.Reason,
			IdempotencyKey:     req.IdempotencyKey,
			OperatorUserId:     req.OperatorUserId,
			LimitConfigVersion: cfg.Version,
			UsageMonth:         month,
			FundingLotId:       0,
			AuditRef:           auditRef,
		}
		if err := tx.Create(&record).Error; err != nil {
			return err
		}

		// 7. Credit manual_compensation lot (net_collected_minor=0, commissionable=0, no debt repayment).
		creditRes, err := CreditWalletWithLotTx(tx, CreditWalletLotRequest{
			TenantId:          user.TenantId,
			UserId:            user.Id,
			SourceType:        WalletLotSourceManualCompensation,
			SourceKey:         fmt.Sprintf("compensation:%d", record.Id),
			RefType:           "compensation",
			RefId:             record.Id,
			NetCollectedMinor: 0,
			IssuedQuota:       req.Quota,
			RepayDebt:         false,
			ActionType:        WalletActionCompensation,
			Note:              req.Reason,
		})
		if err != nil {
			return err
		}
		if creditRes.Lot == nil {
			return ErrWalletProjectionMismatch
		}
		if err := tx.Model(&ManualCompensation{}).Where("id = ?", record.Id).Update("funding_lot_id", creditRes.Lot.Id).Error; err != nil {
			return err
		}
		record.FundingLotId = creditRes.Lot.Id
		comp = record
		lot = *creditRes.Lot
		return nil
	})
	if err != nil {
		// Handle concurrent duplicate idempotency_key collision cleanly.
		var existing ManualCompensation
		if qerr := DB.Where("idempotency_key = ?", req.IdempotencyKey).First(&existing).Error; qerr == nil {
			if !compensationMatchesRequest(&existing, req) {
				return nil, nil, false, ErrCompensationIdempotencyConflict
			}
			var existingLot WalletFundingLot
			if existing.FundingLotId > 0 {
				_ = DB.First(&existingLot, existing.FundingLotId).Error
			}
			return &existing, &existingLot, true, nil
		}
		return nil, nil, false, err
	}
	if !replay {
		syncCreditUserQuotaCache(comp.UserId, comp.Quota, "manual compensation")
	}
	return &comp, &lot, replay, nil
}

func ListManualCompensations(tenantID int64, userID int, month string, page, pageSize int) ([]ManualCompensation, int64, error) {
	if DB == nil {
		return nil, 0, errors.New("database not initialized")
	}
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	q := DB.Model(&ManualCompensation{})
	if tenantID > 0 {
		q = q.Where("tenant_id = ?", tenantID)
	}
	if userID > 0 {
		q = q.Where("user_id = ?", userID)
	}
	if strings.TrimSpace(month) != "" {
		q = q.Where("usage_month = ?", strings.TrimSpace(month))
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []ManualCompensation
	if err := q.Order("id desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	if err := enrichManualCompensations(items); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func enrichManualCompensations(items []ManualCompensation) error {
	if len(items) == 0 || DB == nil {
		return nil
	}
	tenantIDSet := make(map[int64]struct{}, len(items))
	userIDSet := make(map[int]struct{}, len(items)*2)
	for _, item := range items {
		if item.TenantId > 0 {
			tenantIDSet[item.TenantId] = struct{}{}
		}
		if item.UserId > 0 {
			userIDSet[item.UserId] = struct{}{}
		}
		if item.OperatorUserId > 0 {
			userIDSet[item.OperatorUserId] = struct{}{}
		}
	}

	tenantMap := make(map[int64]Tenant, len(tenantIDSet))
	if len(tenantIDSet) > 0 {
		tenantIDs := make([]int64, 0, len(tenantIDSet))
		for id := range tenantIDSet {
			tenantIDs = append(tenantIDs, id)
		}
		var tenants []Tenant
		if err := DB.Unscoped().Select("id", "name", "code").Where("id IN ?", tenantIDs).Find(&tenants).Error; err != nil {
			return err
		}
		for _, t := range tenants {
			tenantMap[t.Id] = t
		}
	}

	userMap := make(map[int]string, len(userIDSet))
	if len(userIDSet) > 0 {
		userIDs := make([]int, 0, len(userIDSet))
		for id := range userIDSet {
			userIDs = append(userIDs, id)
		}
		var users []User
		if err := DB.Unscoped().Select("id", "username").Where("id IN ?", userIDs).Find(&users).Error; err != nil {
			return err
		}
		for _, u := range users {
			userMap[u.Id] = u.Username
		}
	}

	for i := range items {
		if t, ok := tenantMap[items[i].TenantId]; ok {
			items[i].TenantName = t.Name
			items[i].TenantCode = t.Code
		}
		if uname, ok := userMap[items[i].UserId]; ok {
			items[i].Username = uname
		}
		if opName, ok := userMap[items[i].OperatorUserId]; ok {
			items[i].OperatorUsername = opName
		}
	}
	return nil
}
