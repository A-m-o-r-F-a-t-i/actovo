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
