package development

import (
	"testing"
	"time"
)

func TestMonthlyBoundaryAfterRetry(t *testing.T) {
	var b ledger
	day := func(m time.Month, d int) int64 { return time.Date(2028, m, d, 15, 0, 0, 0, time.UTC).Unix() }
	end := b.nextPeriod("sub", 0, day(1, 31))
	if end != day(2, 29) || b.nextPeriod("sub", end, day(3, 2)) != day(3, 31) {
		t.Fatal("monthly anchor drift")
	}
}
