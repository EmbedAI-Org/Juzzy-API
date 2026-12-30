package controller

import (
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// tenantDiscoverableModelSet returns the model names displayable to the
// request's entry tenant. ok is false when the request carries no tenant
// resolver context (legacy unit tests), in which case callers must not filter.
func tenantDiscoverableModelSet(c *gin.Context, groups []string) (map[string]struct{}, bool, error) {
	tenantID := middleware.EntryTenantID(c)
	if tenantID <= 0 {
		return nil, false, nil
	}
	names, err := model.ListDiscoverableModelsForTenant(tenantID, groups)
	if err != nil {
		return nil, true, err
	}
	set := make(map[string]struct{}, len(names))
	for _, name := range names {
		set[name] = struct{}{}
	}
	return set, true, nil
}

func filterStringsBySet(items []string, set map[string]struct{}) []string {
	if set == nil {
		return items
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if _, ok := set[item]; ok {
			out = append(out, item)
		}
	}
	return out
}
