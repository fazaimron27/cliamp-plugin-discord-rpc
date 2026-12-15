package release

// This file tests the platform-to-installer mapping. It is an internal test
// because the mapping is not part of the package's public surface: a caller asks
// for a release's installer, not for a file name.

import "testing"

// Each platform fetches the installer it can run: the PowerShell script on
// Windows, the shell script everywhere else. macOS shares the shell script until
// its own service work lands.
func TestInstallerNamePerPlatform(t *testing.T) {
	tests := map[string]string{
		"windows": "install.ps1",
		"linux":   "install.sh",
		"darwin":  "install.sh",
	}
	for goos, want := range tests {
		if got := InstallerName(goos); got != want {
			t.Errorf("InstallerName(%q) = %q, want %q", goos, got, want)
		}
	}
}
