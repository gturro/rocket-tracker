package mqtt

import (
	"testing"
	"time"
)

func TestNextRetryDelay(t *testing.T) {
	tests := []struct {
		current time.Duration
		want    time.Duration
	}{
		{time.Second, 2 * time.Second},
		{8 * time.Second, 16 * time.Second},
		{16 * time.Second, maxRetryDelay},
		{maxRetryDelay, maxRetryDelay},
	}

	for _, tt := range tests {
		if got := nextRetryDelay(tt.current); got != tt.want {
			t.Errorf("nextRetryDelay(%s) = %s, want %s", tt.current, got, tt.want)
		}
	}
}
