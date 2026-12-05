package resolver

import "testing"

func TestSplitChartRef(t *testing.T) {
	tests := []struct {
		ref, wantRef, wantVersion string
	}{
		{"repo/chart:1.2.3", "repo/chart", "1.2.3"},
		{"registry:5000/repo/chart", "registry:5000/repo/chart", ""},
		{"oci://registry:5000/repo/chart:1.2.3", "oci://registry:5000/repo/chart:1.2.3", ""},
	}
	for _, tt := range tests {
		gotRef, gotVersion := splitChartRef(tt.ref)
		if gotRef != tt.wantRef || gotVersion != tt.wantVersion {
			t.Errorf("splitChartRef(%q) = (%q, %q), want (%q, %q)", tt.ref, gotRef, gotVersion, tt.wantRef, tt.wantVersion)
		}
	}
}
