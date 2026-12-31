package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseRevenueReportFilterOperationTimeRange(t *testing.T) {
	gin.SetMode(gin.TestMode)

	newContext := func(query string) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/api/admin/revenue/reports?"+query, nil)
		return c
	}

	filter, err := parseRevenueReportFilter(newContext("start_timestamp=100&end_timestamp=200"), model.RevenueReportViewEvents)
	require.NoError(t, err)
	assert.Equal(t, int64(100), filter.StartTimestamp)
	assert.Equal(t, int64(200), filter.EndTimestamp)

	_, err = parseRevenueReportFilter(newContext("start_timestamp=300&end_timestamp=200"), model.RevenueReportViewEvents)
	require.ErrorIs(t, err, model.ErrRevenueReportInvalid)

	_, err = parseRevenueReportFilter(newContext("start_timestamp=-1"), model.RevenueReportViewEvents)
	require.ErrorIs(t, err, model.ErrRevenueReportInvalid)

	_, err = parseRevenueReportFilter(newContext("end_timestamp=abc"), model.RevenueReportViewEvents)
	require.ErrorIs(t, err, model.ErrRevenueReportInvalid)
}
