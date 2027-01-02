//go:build windows

package bridge

import "testing"

func TestTaskAdminRequiresOriginalWindowsUser(t *testing.T) {
	const original = "S-1-5-21-100-200-300-1001"
	if err := checkTaskAdminUser(original, original); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", "S-1-5-21-100-200-300-1002"} {
		if err := checkTaskAdminUser(original, invalid); err == nil {
			t.Fatalf("意外通过用户验证：%q", invalid)
		}
	}
}

func TestParseFlagWithValueStartupFlags(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		trigger string
		wantVal string
		wantOK  bool
	}{
		{
			name:    "start-core with runtime-root",
			args:    []string{"--start-core", "--runtime-root", `C:\ACTOVO`},
			trigger: "--start-core",
			wantVal: `C:\ACTOVO`,
			wantOK:  true,
		},
		{
			name:    "start-tunnel with runtime-root",
			args:    []string{"--start-tunnel", "--runtime-root", `D:\Program Files\ACTOVO`},
			trigger: "--start-tunnel",
			wantVal: `D:\Program Files\ACTOVO`,
			wantOK:  true,
		},
		{
			name:    "start-core missing runtime-root",
			args:    []string{"--start-core"},
			trigger: "--start-core",
			wantVal: "",
			wantOK:  true,
		},
		{
			name:    "start-core flag absent",
			args:    []string{"--background"},
			trigger: "--start-core",
			wantVal: "",
			wantOK:  false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotVal, gotOK := parseFlagWithValue(tc.args, tc.trigger, "--runtime-root")
			if gotOK != tc.wantOK || gotVal != tc.wantVal {
				t.Fatalf("got (%q, %v), want (%q, %v)", gotVal, gotOK, tc.wantVal, tc.wantOK)
			}
		})
	}
}
