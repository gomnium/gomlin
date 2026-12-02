package buildinfo

import "testing"

func TestLabel(t *testing.T) {
	for _, tc := range []struct {
		info Info
		want string
	}{
		{Info{Version: "0.6.1", Commit: "deadbeef1234"}, "0.6.1"},
		{Info{Version: "dev", Commit: "deadbeef1234"}, "dev deadbeef"},
		{Info{Version: "dev-dirty", Commit: "deadbeef1234"}, "dev-dirty deadbeef"},
		{Info{Version: "dev", Commit: "unknown", Built: "2026-11-20T08:12:34Z"}, "dev 2026-11-20T08:12:34Z"},
		{Info{Version: "dev", Commit: "unknown", Built: "unknown"}, "dev (unidentified)"},
	} {
		if got := tc.info.Label(); got != tc.want {
			t.Errorf("Label(%+v) = %q, want %q", tc.info, got, tc.want)
		}
	}
}
