package httpapi

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestStatsLocalTimeRange(t *testing.T) {
	r := httptest.NewRequest("GET", "/?from=2026-12-11T00:00:00&to=2026-12-17T23:59:59", nil)
	from, to, err := parseTimeRange(r, 7)
	if err != nil {
		t.Fatal(err)
	}
	if from != time.Date(2026, 12, 11, 0, 0, 0, 0, time.Local) || to != time.Date(2026, 12, 17, 23, 59, 59, 0, time.Local) {
		t.Fatalf("unexpected range %v - %v", from, to)
	}
	if _, err := parseFlexTime("2026-12-11T25:00:00"); err == nil {
		t.Fatal("invalid hour accepted")
	}
}
