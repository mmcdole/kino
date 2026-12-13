package media

import (
	"testing"
	"time"
)

func TestResumePosition(t *testing.T) {
	for _, tt := range []struct {
		item Item
		want time.Duration
	}{
		{Item{}, 0},
		{Item{ViewOffset: -time.Second}, 0},
		{Item{ViewOffset: time.Minute}, time.Minute},
		{Item{ViewOffset: time.Minute, IsPlayed: true}, 0},
	} {
		if got := tt.item.ResumePosition(); got != tt.want {
			t.Errorf("offset %v, played %t: got %v, want %v", tt.item.ViewOffset, tt.item.IsPlayed, got, tt.want)
		}
	}
}
