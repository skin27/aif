package api

import (
	"strings"
	"testing"
)

func TestValidID(t *testing.T) {
	tests := []struct {
		id   string
		want bool
	}{
		{"orders", true},
		{"a", true},
		{"a1", true},
		{"orders-2", true},
		{"a--b", true},
		{strings.Repeat("a", 40), true},
		{strings.Repeat("a", 41), false},
		{"", false},
		{"1orders", false},
		{"-orders", false},
		{"orders-", false},
		{"Orders", false},
		{"or_ders", false},
		{"or.ders", false},
		{"ordérs", false},
		{"or ders", false},
	}
	for _, tt := range tests {
		if got := ValidID(tt.id); got != tt.want {
			t.Errorf("ValidID(%q) = %v, want %v", tt.id, got, tt.want)
		}
	}
}

func TestDeriveID(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{"orders", "orders"},
		{"Orders Sync!", "orders-sync"},
		{"  Orders   --  Sync  ", "orders-sync"},
		{"orders_v2.final", "orders-v2-final"},
		{"2024 Orders", "orders"},
		{"123", ""},
		{"!!!", ""},
		{"", ""},
		{"Café Crème", "caf-cr-me"},
		{"日本 orders", "orders"},
		{"ORDERS", "orders"},
		{"a1b2", "a1b2"},
		{strings.Repeat("ab", 30), strings.Repeat("ab", 20)},
		{strings.Repeat("a", 39) + " tail", strings.Repeat("a", 39)},
	}
	for _, tt := range tests {
		got := deriveID(tt.name)
		if got != tt.want {
			t.Errorf("deriveID(%q) = %q, want %q", tt.name, got, tt.want)
		}
		if got != "" && !ValidID(got) {
			t.Errorf("deriveID(%q) = %q, which is no valid id", tt.name, got)
		}
	}
}
