package deploy

import (
	"bytes"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// The compose file names the version three times: in the image tag, in the
// VERSION its build: section stamps an image with when it builds one, and in
// the tag of the GitHub URL the build context defaults to. A release that
// bumps one and not the others would build an image whose version is not its
// tag, or build the previous version's code under the new version's stamp,
// and the backup check compares the two.
func TestComposeBuildVersionIsTheImageTag(t *testing.T) {
	b, err := os.ReadFile("docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	image := regexp.MustCompile(`(?m)^\s+image: ghcr\.io/mixeme/selfpost:(\S+)$`).FindSubmatch(b)
	version := regexp.MustCompile(`(?m)^\s+VERSION: (\S+)$`).FindSubmatch(b)
	if image == nil || version == nil {
		t.Fatalf("image tag %q, build VERSION %q: one is missing", image, version)
	}
	if string(image[1]) != string(version[1]) {
		t.Errorf("image tag %s, build VERSION %s: they must be one version", image[1], version[1])
	}
	contextTag := regexp.MustCompile(`selfpost\.git#v(\S+)\}"`).FindSubmatch(b)
	if contextTag == nil {
		t.Fatal("the build context default is not the GitHub URL with a #vX.Y.Z tag")
	}
	if string(contextTag[1]) != string(image[1]) {
		t.Errorf("image tag %s, build context tag v%s: they must be one version", image[1], contextTag[1])
	}
}

// The build context's default is the repository at the pinned tag on GitHub
// (owner, 2026-12-17): when the image is not in the registry, Compose builds
// it without an operator putting a clone anywhere. SELFPOST_SOURCE still
// overrides it with a local clone. The default must not be a directory: the
// guide's installation step 1 puts the compose file in a directory of its
// own, so the parent is the operator's home directory - as a build context
// it would be sent whole to the Docker daemon, SSH keys and mail included.
func TestComposeBuildContextDefaultIsTheGitURL(t *testing.T) {
	b, err := os.ReadFile("docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte("context: \"${SELFPOST_SOURCE:-https://github.com/mixeme/selfpost.git#v")) {
		t.Error("the build context default is not the GitHub URL at the pinned tag, with SELFPOST_SOURCE as override")
	}
}

// The panel's published address and port come from .env (owner, 2026-12-07):
// a deployment whose reverse proxy is on another machine or in another Docker
// network needs the panel published wider than the loopback, and a host that
// already runs something on 8080 needs the host-side port moved. The defaults
// keep the old publish, the loopback at 8080, where the reverse proxy on the
// host reaches it (docs/guide.md § Ports). The container side stays 8080:
// the image's HEALTHCHECK curls 127.0.0.1:8080/healthz, so another number
// there would leave every deployment unhealthy - a failure found only at
// runtime, on the operator's machine.
func TestComposePanelPublishIsParameterised(t *testing.T) {
	b, err := os.ReadFile("docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte("\"${PANEL_BIND:-127.0.0.1}:${PANEL_PORT:-8080}:8080\"")) {
		t.Error(`the panel's ports entry is not "${PANEL_BIND:-127.0.0.1}:${PANEL_PORT:-8080}:8080"` +
			": the host address and port must come from .env, and the container port" +
			" must stay 8080 for the image's healthcheck")
	}
}

// The stop budgets must nest: the panel plans up to 35 s to finish (5 s for
// its requests and 30 s for the links it mails after them, serveHTTP), supervisord
// must wait longer than that before it kills the panel, and Docker longer than
// supervisord before it kills the container. The defaults were 10 s all the way
// down, so a stop killed the panel mid-mail (review 2026-12-22, RV-M13).
func TestComposeStopGraceNestsThePanelAndSupervisorBudgets(t *testing.T) {
	compose, err := os.ReadFile("docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	supervisord, err := os.ReadFile("../build/supervisord.conf")
	if err != nil {
		t.Fatal(err)
	}
	// serveHTTP's plan, as the code states it.
	panelPlan := int64(5 + 30)
	stopWait := seconds(t, regexp.MustCompile(`(?m)^stopwaitsecs=(\d+)$`).FindSubmatch(supervisord), "supervisord's stopwaitsecs")
	grace := seconds(t, regexp.MustCompile(`(?m)^\s+stop_grace_period: (\d+)s$`).FindSubmatch(compose), "compose's stop_grace_period")
	if stopWait <= panelPlan {
		t.Errorf("supervisord waits %d s, the panel plans %d s: it would be killed mid-mail", stopWait, panelPlan)
	}
	if grace <= stopWait {
		t.Errorf("Docker waits %d s, supervisord waits %d s: Docker would kill the container first", grace, stopWait)
	}
}

// seconds reads the one capture of a match, and fails the test when the file
// does not hold it at all.
func seconds(t *testing.T, m [][]byte, what string) int64 {
	t.Helper()
	if m == nil {
		t.Fatalf("%s is not in the file", what)
	}
	n, err := strconv.ParseInt(string(m[1]), 10, 64)
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	return n
}

// The rspamd sidecar signs every message it lets through in
// X-SelfPost-Filter, and the panel's inbound journal reads a verdict only
// next to a signature it can recompute (internal/milter.FilterSignature).
// The two live in different images, so the contract is only this text: the
// header the Lua routine writes, the key file it reads and the algorithm it
// uses must be the ones the Go reader expects (review 2026-12-22: the rspamd
// signature had no test). TestFilterSignatureIsWhatTheFilterWrites pins the
// computed value against a live rspamd; this pins the surrounding text.
func TestRspamdSignatureContractMatchesTheReader(t *testing.T) {
	conf, err := os.ReadFile("antispam/rspamd/milter_headers.conf")
	if err != nil {
		t.Fatal(err)
	}
	// The reader's header name, internal/milter.SignatureHeader.
	if !bytes.Contains(conf, []byte(`['X-SelfPost-Filter'] = sig`)) {
		t.Error("the Lua routine does not write X-SelfPost-Filter as the Go reader expects")
	}
	// The key file FilterKey writes into data/antispam/ (FilterKeyFile =
	// "filter.key"), which the compose fragment mounts read-only into the
	// sidecar.
	if !bytes.Contains(conf, []byte("io.open('/etc/rspamd/selfpost/filter.key'")) {
		t.Error("the Lua routine does not read the key file the panel writes and mounts")
	}
	// The sidecar mounts the key directory and the config itself.
	frag, err := os.ReadFile("antispam/docker-compose.antispam.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, mount := range []string{
		"./antispam/rspamd/milter_headers.conf:/etc/rspamd/local.d/milter_headers.conf",
		"./data/antispam:/etc/rspamd/selfpost",
	} {
		if !bytes.Contains(frag, []byte(mount)) {
			t.Errorf("the antispam fragment does not mount %s", mount)
		}
	}
}
