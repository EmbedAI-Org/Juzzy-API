package model

const (
	BillingMovementPreConsume   = "pre_consume"
	BillingMovementRePreConsume = "re_pre_consume"
	BillingMovementSettle       = "settle"
	BillingMovementFailRefund   = "fail_refund"
	BillingMovementAdjustment   = "adjustment"
	BillingMovementOverflow     = "overflow"
)

type BillingFundingMovement struct {
	Id               int64  `json:"id" gorm:"primaryKey"`
	OperationId      string `json:"operation_id" gorm:"type:varchar(64);not null;uniqueIndex:ux_op_funding_seq,priority:1"`
	ActionSequence   int    `json:"action_sequence" gorm:"not null;uniqueIndex:ux_op_funding_seq,priority:2"`
	ActionType       string `json:"action_type" gorm:"type:varchar(32);not null"`
	FundingSource    string `json:"funding_source" gorm:"type:varchar(32);not null"`
	FundingReference string `json:"funding_reference" gorm:"type:varchar(64)"`
	RequestDelta     int64  `json:"request_delta" gorm:"type:bigint;not null"`
	AppliedDelta     int64  `json:"applied_delta" gorm:"type:bigint;not null"`
	Commissionable   int64  `json:"commissionable" gorm:"type:bigint;not null"`
	CreatedAt        int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

func (BillingFundingMovement) TableName() string { return "billing_funding_movements" }

const (
	BillingObservationStatusPending  = "pending"
	BillingObservationStatusApplied  = "applied"
	BillingObservationStatusRejected = "rejected"
	BillingObservationStatusReversed = "reversed"
)

type BillingUsageObservation struct {
	Id                  int64   `json:"id" gorm:"primaryKey"`
	OperationId         string  `json:"operation_id" gorm:"type:varchar(64);not null;uniqueIndex:ux_op_obs_seq,priority:1;uniqueIndex:ux_op_src_event,priority:1"`
	ObservationSequence int     `json:"observation_sequence" gorm:"not null;uniqueIndex:ux_op_obs_seq,priority:2"`
	Source              string  `json:"source" gorm:"type:varchar(32);not null;uniqueIndex:ux_op_src_event,priority:2"`
	SourceEventId       *string `json:"source_event_id" gorm:"type:varchar(128);uniqueIndex:ux_op_src_event,priority:3"`
	SourceRevision      *int64  `json:"source_revision"`
	CumulativeUsage     string  `json:"cumulative_usage" gorm:"type:text"`
	PayloadSummary      string  `json:"payload_summary" gorm:"type:text"`
	ReversalReason      string  `json:"reversal_reason" gorm:"type:text"`
	AppliedStatus       string  `json:"applied_status" gorm:"type:varchar(16);not null"`
	CreatedAt           int64   `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

func (BillingUsageObservation) TableName() string { return "billing_usage_observations" }
