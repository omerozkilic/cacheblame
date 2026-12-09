package report_test

import (
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

func TestFormatDuration(t *testing.T) {
	tests := []struct {
		ms   int64
		want string
	}{
		{0, "PT0S"},
		{499, "PT0S"},
		{500, "PT1S"},
		{41870, "PT42S"},
		{60000, "PT1M0S"},
		{65000, "PT1M5S"},
		{81904, "PT1M22S"},
		{3600000, "PT1H0S"},
		{3602000, "PT1H2S"},
		{3725000, "PT1H2M5S"},
		{-5, "PT0S"},
	}
	for _, tt := range tests {
		if got := report.FormatDuration(tt.ms); got != tt.want {
			t.Errorf("FormatDuration(%d) = %q, want %q", tt.ms, got, tt.want)
		}
	}
}
