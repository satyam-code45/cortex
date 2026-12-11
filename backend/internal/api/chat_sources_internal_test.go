package api

import (
	"slices"
	"testing"
)

func TestNormalizeSources(t *testing.T) {
	tests := []struct {
		in      []string
		want    []string
		wantErr bool
	}{
		{in: nil, want: nil},
		{in: []string{"notion", " Jira ", "jira"}, want: []string{"jira", "notion"}},
		{in: []string{}, wantErr: true},
		{in: []string{"slack"}, wantErr: true},
	}
	for _, tc := range tests {
		got, err := normalizeSources(tc.in)
		if (err != nil) != tc.wantErr {
			t.Fatalf("normalizeSources(%q) err = %v, wantErr %v", tc.in, err, tc.wantErr)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("normalizeSources(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
