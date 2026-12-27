package deploy

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The updater's pin rules must match deploy/docker-compose.yml's exact three
// version pins and nothing else. If a release changes how a pin is written,
// this fails before an operator's update would refuse mid-way.
func TestUpdateScriptPinsMatchCompose(t *testing.T) {
	compose, err := os.ReadFile("docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile("selfpost-update.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(script)

	for _, marker := range []string{
		`image:[[:space:]]+ghcr\.io/mixeme/selfpost:[0-9]+\.[0-9]+\.[0-9]+`,
		`https://github\.com/mixeme/selfpost\.git#v[0-9]+\.[0-9]+\.[0-9]+`,
		`VERSION:[[:space:]]+[0-9]+\.[0-9]+\.[0-9]+`,
		"com.docker.compose.project.config_files",
		"selfpost-backup",
		"panel -version",
		"selfpost-update.sh",
	} {
		if !strings.Contains(s, marker) {
			t.Errorf("selfpost-update.sh does not mention %q", marker)
		}
	}

	// Exactly one image line and one VERSION line in the stock compose file.
	imgRe := regexp.MustCompile(`(?m)^\s+image:\s+ghcr\.io/mixeme/selfpost:[0-9]+\.[0-9]+\.[0-9]+`)
	verRe := regexp.MustCompile(`(?m)^\s+VERSION:\s+[0-9]+\.[0-9]+\.[0-9]+\s*$`)
	ctxRe := regexp.MustCompile(`https://github\.com/mixeme/selfpost\.git#v[0-9]+\.[0-9]+\.[0-9]+`)
	if n := len(imgRe.FindAll(compose, -1)); n != 1 {
		t.Errorf("compose has %d selfpost image pins, want 1", n)
	}
	if n := len(verRe.FindAll(compose, -1)); n != 1 {
		t.Errorf("compose has %d VERSION pins, want 1", n)
	}
	if n := len(ctxRe.FindAll(compose, -1)); n != 1 {
		t.Errorf("compose has %d build-context tag pins, want 1", n)
	}

	// The worker must never resolve release files from a moving branch, and
	// the launcher must pin explicit versions to their tag (main only for
	// `latest` or a tag that predates the worker).
	for _, forbidden := range []string{"/releases/latest", `"$TARBALL_BASE/main"`} {
		if strings.Contains(s, forbidden) {
			t.Errorf("selfpost-update.sh uses %q; release files must come from the target tag", forbidden)
		}
	}

	launcher, err := os.ReadFile("update.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"$RAW_BASE/$ref"`, `"$1/deploy/selfpost-update.sh"`} {
		if !bytes.Contains(launcher, []byte(want)) {
			t.Errorf("update.sh does not contain %q: it must fetch the worker for the target ref", want)
		}
	}
}

// Run the bash self-test suite (mocked docker and curl, real bash/sed/awk/tar)
// and, when installed, shellcheck. CI also runs shellcheck explicitly.
func TestUpdateScriptsBashSuiteAndShellcheck(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not in PATH")
	}
	// Windows can find WSL's bash first under System32; prefer Git Bash's
	// sibling when running there. In CI on Linux this is plain bash.
	if strings.Contains(strings.ToLower(bash), "system32"+string(filepath.Separator)+"bash.exe") {
		t.Skip("WSL bash in System32 is not the test shell")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bash, "selfpost-update-test.sh")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("selfpost-update-test.sh failed: %v\n%s", err, out)
	}
	t.Logf("bash suite:\n%s", out)

	sc, err := exec.LookPath("shellcheck")
	if err != nil {
		return
	}
	for _, f := range []string{"update.sh", "selfpost-update.sh", "selfpost-update-test.sh"} {
		args := []string{"-x"}
		if f == "selfpost-update-test.sh" {
			// The test sources $ROOT/selfpost-update.sh dynamically.
			args = []string{"-e", "SC1091"}
		}
		args = append(args, f)
		scCmd := exec.CommandContext(ctx, sc, args...)
		scOut, scErr := scCmd.CombinedOutput()
		if scErr != nil {
			t.Errorf("shellcheck %s failed: %v\n%s", f, scErr, scOut)
		}
	}
}
