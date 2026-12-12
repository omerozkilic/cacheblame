package report_test

import (
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

func TestLossPriced(t *testing.T) {
	l := &report.Loss{DurationMs: 90_000, Method: "rerun-step-durations"}
	l.Price(0.008, "USD")
	if l.Cost == nil || l.Cost.Currency != "USD" || l.Cost.PricePerMinute != 0.008 || l.Cost.Amount != 0.012 {
		t.Fatalf("cost = %+v, want 0.012 USD at 0.008 per minute", l.Cost)
	}
	small := &report.Loss{DurationMs: 1, Method: "rerun-step-durations"}
	small.Price(0.008, "USD")
	if small.Cost.Amount != 0 {
		t.Errorf("amount = %v, want 0 (rounded to 6 decimals)", small.Cost.Amount)
	}
}
