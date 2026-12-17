package task

import "testing"

func TestParseAt(t *testing.T) {
	tests := []struct {
		in      string
		h, m    int
		wantErr bool
	}{
		{"20:10", 20, 10, false},
		{"0:00", 0, 0, false},
		{"8:5", 8, 5, false},
		{"24:00", 0, 0, true},
		{"20:60", 0, 0, true},
		{"20", 0, 0, true},
		{"bad", 0, 0, true},
	}
	for _, tt := range tests {
		h, m, err := ParseAt(tt.in)
		if (err != nil) != tt.wantErr || h != tt.h || m != tt.m {
			t.Errorf("ParseAt(%q) = %d, %d, %v; want %d, %d, err=%v", tt.in, h, m, err, tt.h, tt.m, tt.wantErr)
		}
	}
}
