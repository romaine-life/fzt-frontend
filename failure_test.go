package frontend

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	authclient "forgejo.romaine.life/romaine-life/auth-client"
	"github.com/romaine-life/fzt/core"
)

// leaked is text that is never the person's: Go and transport error chains, the
// sign-in's internals, version numbers.
var leaked = regexp.MustCompile(`dial tcp|Get "|https?://|OpenBao|machine sign-in:|HTTP \d|API (error|returned)|@ ?v\d|\bv\d+\b|json: `)

// failSignIn makes the machine sign-in fail as auth-client reports it.
func failSignIn(t *testing.T, kind string) {
	t.Helper()
	t.Setenv("PROFILE_NUM", "")
	old := readHomeToken
	readHomeToken = func() (string, error) {
		return "", &authclient.AuthError{Kind: kind, Detail: "cannot reach OpenBao at https://bao.home.romaine.life: dial tcp 10.0.0.9:8200: i/o timeout"}
	}
	t.Cleanup(func() { readHomeToken = old })
}

// recordFailures stands in for the host app's log.
func recordFailures(t *testing.T) *[]string {
	t.Helper()
	var logged []string
	old := OnFailure
	OnFailure = func(what string, err error) { logged = append(logged, what+": "+err.Error()) }
	t.Cleanup(func() { OnFailure = old })
	return &logged
}

func TestSyncCommandSaysWhatFailedAndLogsTheRest(t *testing.T) {
	failSignIn(t, "unreachable")
	logged := recordFailures(t)
	s := &core.State{ConfigDir: t.TempDir()}
	if got := HandleCommandAction(s, core.Item{Fields: []string{"sync"}}); got != "" {
		t.Fatalf("a failed sync returned %q", got)
	}
	want := "the menu didn't sync: this PC couldn't sign in to the menu service: the sign-in service didn't answer"
	if s.TitleOverride != want {
		t.Fatalf("title %q, want %q", s.TitleOverride, want)
	}
	if m := leaked.FindString(s.TitleOverride); m != "" {
		t.Fatalf("title shows %q", m)
	}
	if len(*logged) != 1 || !strings.Contains((*logged)[0], "dial tcp 10.0.0.9:8200") {
		t.Fatalf("the log didn't get the cause: %q", *logged)
	}
}

func TestValidateSaysWhatFailed(t *testing.T) {
	failSignIn(t, "key")
	recordFailures(t)
	s := &core.State{}
	HandleValidate(s)
	if s.TitleOverride != "this PC couldn't sign in to the menu service: this PC's key is locked or missing" {
		t.Fatalf("title %q", s.TitleOverride)
	}
}

// The background check fzt-terminal draws shows Said(err).
func TestStaleCheckFailureIsSaidForThePerson(t *testing.T) {
	failSignIn(t, "refused")
	_, err := CheckMenuStale(t.TempDir())
	got := Said(err, "")
	if got != "couldn't check for a newer menu: this PC couldn't sign in to the menu service: the sign-in service turned this PC down" {
		t.Fatalf("said %q", got)
	}
	if m := leaked.FindString(got); m != "" {
		t.Fatalf("shows %q", m)
	}
	var ae *authclient.AuthError
	if !errors.As(err, &ae) || !strings.Contains(err.Error(), "cannot reach OpenBao") {
		t.Fatalf("the cause is gone: %v", err)
	}
}

func TestMenuServiceAnswersAreSaid(t *testing.T) {
	for status, want := range map[int]string{
		401: "the menu service refused this PC's sign-in",
		409: "the menu changed elsewhere; sync first",
		503: "the menu service is down or restarting; try again in a minute",
		400: "the menu service turned the request down",
	} {
		err := fail("the menu didn't sync", answered(status))
		if got := Said(err, ""); got != "the menu didn't sync: "+want {
			t.Errorf("%d: %q", status, got)
		}
		if !strings.Contains(err.Error(), "HTTP ") {
			t.Errorf("%d: the log lost the status: %q", status, err.Error())
		}
	}
	if got := Said(errors.New(`Get "https://x": dial tcp`), "menu sync failed"); got != "menu sync failed" {
		t.Errorf("an unsaid error showed %q", got)
	}
}
