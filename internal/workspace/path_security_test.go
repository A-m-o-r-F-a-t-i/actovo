package workspace

import (
	"testing"
)

func TestValidatePathSafetyBlocksWindowsEscapeVectors(t *testing.T) {
	blocked := []string{
		`\\?\C:\Windows\System32`,
		`\\.\PhysicalDrive0`,
		`\\fileserver\share\secret.txt`,
		`C:\work\note.txt:hiddenstream`,
		`note.txt:Zone.Identifier`,
	}
	for _, p := range blocked {
		if err := ValidatePathSafety(p); err == nil {
			t.Fatalf("expected unsafe path %q to be rejected", p)
		}
	}

	allowed := []string{
		`C:\PROJECT\ACTOVO\actovo\go.mod`,
		`internal/httpx/server.go`,
		`./README.md`,
	}
	for _, p := range allowed {
		if err := ValidatePathSafety(p); err != nil {
			t.Fatalf("expected safe path %q to be allowed, got %v", p, err)
		}
	}
}
