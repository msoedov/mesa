package models

import (
	"testing"
	"time"
)

func TestParseFrequency(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
	}{
		{"30s", 30 * time.Second},
		{"16m", 16 * time.Minute},
		{"6h", 6 * time.Hour},
		{"3d", 72 * time.Hour},
		{"", 0}, {"d", 0}, {"0m", 0}, {"-1h", 0}, {"-2d", 0}, {"5", 0}, {"hourly", 0}, {"999999999d", 0},
	}
	for _, tt := range tests {
		got, err := ParseFrequency(tt.in)
		if got != tt.want || (err != nil) != (tt.want == 0) {
			t.Errorf("ParseFrequency(%q) = %v, %v; want %v", tt.in, got, err, tt.want)
		}
	}
}

func TestIsValidModelForRunner(t *testing.T) {
	tests := []struct {
		runner, model string
		want          bool
	}{
		{"opencode", "my-provider/custom", true},
		{"opencode", "", true},
		{"opencode", "opus", false},
		{"codex", "gpt-6-luna", true},
		{"codex", "my-provider/custom", false},
		{"nope", "opus", false},
	}
	for _, tt := range tests {
		if got := IsValidModelForRunner(tt.runner, tt.model); got != tt.want {
			t.Errorf("IsValidModelForRunner(%q, %q) = %v, want %v", tt.runner, tt.model, got, tt.want)
		}
	}
}
