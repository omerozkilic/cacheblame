package cli

import "testing"

func TestUseColor(t *testing.T) {
	tests := []struct {
		isCharDevice bool
		noColor      string
		want         bool
	}{
		{true, "", true},
		{true, "1", false},
		{false, "", false},
		{false, "1", false},
	}
	for _, tt := range tests {
		if got := useColor(tt.isCharDevice, tt.noColor); got != tt.want {
			t.Errorf("useColor(%v, %q) = %v, want %v", tt.isCharDevice, tt.noColor, got, tt.want)
		}
	}
}
