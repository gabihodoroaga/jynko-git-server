package store

import "testing"

func TestRootCollectionNamePrefixes(t *testing.T) {
	cases := []struct {
		projectPrefix string
		envPrefix     string
		base          string
		want          string
	}{
		{"jg", "dev", "repositories", "jg-dev-repositories"},
		{"jg", "stg", "repositories", "jg-stg-repositories"},
		{"jg", "staging", "repositories", "jg-stg-repositories"},
		{"jg", "prd", "repositories", "jg-prd-repositories"},
		{"jg", "production", "repositories", "jg-prd-repositories"},
		{"", "", "repositories", "jg-dev-repositories"},
	}

	for _, tc := range cases {
		got := RootCollectionName(tc.projectPrefix, tc.envPrefix, tc.base)
		if got != tc.want {
			t.Fatalf("RootCollectionName(%q, %q, %q) = %q, want %q", tc.projectPrefix, tc.envPrefix, tc.base, got, tc.want)
		}
	}
}
