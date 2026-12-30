package model

const (
	BillingOutboxStatusPending    = "pending"
	BillingOutboxStatusProjecting = "projecting"
	BillingOutboxStatusDone       = "done"
	BillingOutboxStatusFailed     = "failed"
)

type BillingOutbox struct {
	Id                 int64  `json:"id" gorm:"primaryKey"`
	OperationId        string `json:"operation_id" gorm:"type:varchar(64);not null;uniqueIndex:ux_outbox_op_settle_seq,priority:1"`
	SettlementSequence int    `json:"settlement_sequence" gorm:"not null;uniqueIndex:ux_outbox_op_settle_seq,priority:2"`
	Payload            string `json:"payload" gorm:"type:text"`
	Status             string `json:"status" gorm:"type:varchar(16);not null"`
	RetryCount         int    `json:"retry_count" gorm:"not null;default:0"`
	NextRetryAt        int64  `json:"next_retry_at" gorm:"type:bigint;index"`
	ClaimOwner         string `json:"claim_owner" gorm:"type:varchar(128)"`
	LeaseExpiresAt     *int64 `json:"lease_expires_at" gorm:"type:bigint;index"`
	ErrorMessage       string `json:"error_message" gorm:"type:text"`
	CreatedAt          int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	UpdatedAt          int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}

func (BillingOutbox) TableName() string { return "billing_outbox" }

const (
	BillingReceivableActionRepay    = "repay"
	BillingReceivableActionWriteoff = "writeoff"
	BillingReceivableActionReverse  = "reverse"
)

type BillingReceivable struct {
	Id                 int64  `json:"id" gorm:"primaryKey"`
	TenantId           int64  `json:"tenant_id" gorm:"not null;index:idx_billing_receivable_user,priority:1"`
	UserId             int    `json:"user_id" gorm:"not null;index:idx_billing_receivable_user,priority:2"`
	ProviderTenantId   int64  `json:"provider_tenant_id" gorm:"not null"`
	OperationId        string `json:"operation_id" gorm:"type:varchar(64);not null;uniqueIndex:ux_receivable_op_seq,priority:1"`
	SettlementSequence int    `json:"settlement_sequence" gorm:"not null;uniqueIndex:ux_receivable_op_seq,priority:2"`
	RuleSnapshotRef    string `json:"rule_snapshot_ref" gorm:"type:varchar(128)"`
	OriginalQuota      int64  `json:"original_quota" gorm:"type:bigint;not null"`
	RepaidQuota        int64  `json:"repaid_quota" gorm:"type:bigint;not null;default:0"`
	WrittenOffQuota    int64  `json:"written_off_quota" gorm:"type:bigint;not null;default:0"`
	ReversedQuota      int64  `json:"reversed_quota" gorm:"type:bigint;not null;default:0"`
	OutstandingQuota   int64  `json:"outstanding_quota" gorm:"type:bigint;not null;default:0"`
	Version            int64  `json:"version" gorm:"not null;default:1"`
	CreatedAt          int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	UpdatedAt          int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}

func (BillingReceivable) TableName() string { return "billing_receivables" }

type BillingReceivableAction struct {
	Id                    int64  `json:"id" gorm:"primaryKey"`
	TenantId              int64  `json:"tenant_id" gorm:"not null;uniqueIndex:ux_receivable_action_line,priority:1"`
	UserId                int    `json:"user_id" gorm:"not null;uniqueIndex:ux_receivable_action_line,priority:2"`
	ReceivableId          int64  `json:"receivable_id" gorm:"not null;index:idx_receivable_action_recv,priority:1"`
	OperationId           string `json:"operation_id" gorm:"type:varchar(64);not null"`
	ActionType            string `json:"action_type" gorm:"type:varchar(32);not null"`
	SourceType            string `json:"source_type" gorm:"type:varchar(32);not null"`
	RequestKey            string `json:"request_key" gorm:"type:varchar(128);not null;uniqueIndex:ux_receivable_action_line,priority:3"`
	RequestHash           string `json:"request_hash" gorm:"type:varchar(64);not null"`
	LineNo                int    `json:"line_no" gorm:"not null;uniqueIndex:ux_receivable_action_line,priority:4"`
	Quota                 int64  `json:"quota" gorm:"type:bigint;not null"`
	OutstandingAfterQuota int64  `json:"outstanding_after_quota" gorm:"type:bigint;not null"`
	OrderId               int64  `json:"order_id"`
	FundingLotId          int64  `json:"funding_lot_id"`
	OriginalActionId      int64  `json:"original_action_id"`
	AdjustmentSequence    int    `json:"adjustment_sequence"`
	OperatorId            int    `json:"operator_id"`
	Reason                string `json:"reason" gorm:"type:text"`
	CreatedAt             int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

func (BillingReceivableAction) TableName() string { return "billing_receivable_actions" }

type BillingLastOrder struct {
	TenantId    int64  `json:"tenant_id" gorm:"primaryKey"`
	UserId      int    `json:"user_id" gorm:"primaryKey"`
	OperationId string `json:"operation_id" gorm:"type:varchar(64);not null;uniqueIndex"`
	CreatedAt   int64  `json:"created_at" gorm:"not null"`
}

func (BillingLastOrder) TableName() string { return "billing_last_orders" }

const (
	BillingEventTypeFinal      = "final"
	BillingEventTypeAdjustment = "adjustment"
	BillingEventTypeRefund     = "refund"
)
