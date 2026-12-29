package service

import (
	"strings"

	"github.com/QuantumNous/new-api/setting/system_setting"
)

func PaymentReturnURL(suffix string) string {
	base := strings.TrimRight(system_setting.ServerAddress, "/")
	return base + suffix
}

// PaymentReturnURLForTenant builds a user-facing link on the tenant's current
// verified public origin instead of the deployment-wide ServerAddress.
func PaymentReturnURLForTenant(tenantID int64, suffix string) string {
	return TenantPublicOrigin(tenantID) + suffix
}

// PaymentReturnURLForUser resolves the tenant from the user's account.
func PaymentReturnURLForUser(userID int, suffix string) string {
	return TenantPublicOriginForUser(userID) + suffix
}
