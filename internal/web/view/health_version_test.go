package view

import (
	"strings"
	"testing"
)

// Health › Version in the update-available state renders the three lines of
// the accepted round-3 mockup: lead + CHANGELOG link, command in <code>, and
// the help line with the guide fetch link, with the mockup's exact classes.
func TestHealthVersionUpdateHintMatchesMockup(t *testing.T) {
	out := renderSignedIn(t, "health", healthFixture(false))
	for _, want := range []string{
		`<p class="mt-4 mb-2 sp-muted">What changed is in the <a href="https://github.com/mixeme/selfpost/blob/main/CHANGELOG.md">CHANGELOG</a>. On the host, in the project folder, run:</p>`,
		`<p class="mb-2"><code>./update.sh 2.16.12</code></p>`,
		`<p class="help">Backs up first, keeps your compose edits and updates <code>antispam/</code>. No <code>update.sh</code> in the folder yet? <a href="https://github.com/mixeme/selfpost/blob/main/docs/guide.md#upgrading">One-line fetch in the guide</a>.</p>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("health update hint misses %s", want)
		}
	}

	// Another state (up to date / check off) keeps the single plain note and
	// shows no update command.
	p := healthFixture(false)
	p.WithVersion(Tag{Status: "ok"}, p.VersionFacts, Plain("Up to date."))
	plain := renderSignedIn(t, "health", p)
	if !strings.Contains(plain, `<p class="mt-4 sp-muted">Up to date.</p>`) {
		t.Error("non-update state lost its single VersionNote paragraph")
	}
	if strings.Contains(plain, "./update.sh") {
		t.Error("non-update state must not show the update command")
	}
}
