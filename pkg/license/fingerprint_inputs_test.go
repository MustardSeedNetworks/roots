// SPDX-License-Identifier: BUSL-1.1

package license

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// osMachineID reads the machine identity with the system's own tools.
func osMachineID(t *testing.T) string {
	t.Helper()
	var out []byte
	var err error
	switch runtime.GOOS {
	case "linux":
		out, err = os.ReadFile("/etc/machine-id")
	case "darwin":
		out, err = exec.CommandContext(t.Context(), "/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
		if match := regexp.MustCompile(`"IOPlatformUUID" = "([^"]+)"`).FindSubmatch(out); match != nil {
			return string(match[1])
		}
	case "windows":
		out, err = exec.CommandContext(t.Context(), "reg", "query", `HKLM\SOFTWARE\Microsoft\Cryptography`,
			"/v", "MachineGuid", "/reg:64").Output()
		if fields := strings.Fields(string(out)); len(fields) != 0 {
			return strings.ToUpper(fields[len(fields)-1])
		}
	}
	if err != nil || len(out) == 0 {
		t.Fatalf("this host's machine identity: %q, %v", out, err)
	}
	return strings.TrimSpace(string(out))
}

// TestNothingButTheMachineIDCounts computes the hash from the machine identity
// alone. An address, an interface or a host name in it would change the result
// (#843); on Linux, TestTheHostMayChange changes them.
func TestNothingButTheMachineIDCounts(t *testing.T) {
	t.Parallel()
	fp, err := generateFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte(osMachineID(t)))
	mac.Write([]byte("mustardseed-license-v1|" + runtime.GOOS))
	if want := fmt.Sprintf("%X", mac.Sum(nil)[:hashLength/2]); fp.Hash() != want {
		t.Errorf("Hash() = %s, want %s", fp.Hash(), want)
	}
}
